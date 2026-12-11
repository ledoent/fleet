package patch

import (
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func allParams(t *testing.T) []any {
	cfg := exampleConfig(t)
	broad, _ := cfg.Ring("broad")
	values := DesiredPolicy(cfg, broad)
	return []any{
		ApplyPolicyParams{Action: ActionApplyPolicy, Hash: PolicyHash(values), Values: values},
		RemovePolicyParams{Action: ActionRemovePolicy},
		WindowsUpdateParams{Action: ActionWindowsUpdate, Reboot: RebootLater},
		WingetParams{Action: ActionWinget, Apps: []WingetApp{
			{ID: "Google.Chrome", Signer: "Google LLC", Processes: []string{"chrome"}},
			{ID: "7zip.7zip", Signer: SignerNone, Processes: []string{}},
		}},
	}
}

func TestRenderEveryAction(t *testing.T) {
	for _, p := range allParams(t) {
		s, sha, err := Render(p)
		require.NoError(t, err, "%T", p)
		assert.Len(t, sha, 64)
		assert.NotContains(t, s, paramsPlaceholder)
		assert.Contains(t, s, "Out-Result")
		assert.NoError(t, fleet.ValidateHostScriptContents(s, false), "%T must fit Fleet's ad-hoc script limit", p)
		assert.Less(t, utf8.RuneCountInString(s), fleet.UnsavedScriptMaxRuneLen)
		for i := 0; i < len(s); i++ {
			require.Less(t, s[i], byte(0x80), "non-ASCII byte at %d in %T", i, p)
		}
		t.Logf("%T: %d characters", p, len(s))
	}
}

func TestRenderRefusesBadParams(t *testing.T) {
	cases := []any{
		ApplyPolicyParams{Action: ActionApplyPolicy, Values: nil},
		ApplyPolicyParams{Action: ActionApplyPolicy, Values: []RegValue{{Key: `SOFTWARE\Microsoft\Windows\CurrentVersion\Run`, Name: "x", Type: RegString, Data: "y"}}},
		ApplyPolicyParams{Action: ActionWinget, Values: []RegValue{{Key: KeyAU, Name: "x", Type: RegDWORD, Data: "1"}}},
		WindowsUpdateParams{Action: ActionWindowsUpdate, Reboot: "whenever"},
		WingetParams{Action: ActionWinget},
		WingetParams{Action: ActionWinget, Apps: []WingetApp{{ID: "x; Remove-Item C:\\", Signer: "V"}}},
		WingetParams{Action: ActionWinget, Apps: []WingetApp{{ID: "A.B", Signer: "V*"}}},
		WingetParams{Action: ActionWinget, Apps: []WingetApp{{ID: "A.B", Signer: "V", Processes: []string{"a`b"}}}},
		"a string",
	}
	for _, p := range cases {
		_, _, err := Render(p)
		assert.Error(t, err, "%#v", p)
	}
}

func TestRenderSameInputSameScript(t *testing.T) {
	p := WindowsUpdateParams{Action: ActionWindowsUpdate, Reboot: RebootNow}
	_, a, err := Render(p)
	require.NoError(t, err)
	_, b, err := Render(p)
	require.NoError(t, err)
	assert.Equal(t, a, b)
}

// The parameter payload must stay one ASCII line whatever the strings hold,
// so it can never end the PowerShell here-string early.
func FuzzASCIIJSON(f *testing.F) {
	for _, s := range []string{"", "plain", "'@\nRemove-Item C:\\ -Recurse\n@'", "\r\n'@", "caf\u00e9", "\U0001F600", "\x00\x1b", "\"\\"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) {
			_, err := asciiJSON(map[string]string{"data": s})
			_ = err // json.Marshal replaces invalid bytes; either way must not panic
			return
		}
		out, err := asciiJSON(map[string]string{"data": s})
		require.NoError(t, err)
		require.NotContains(t, out, "\n")
		require.NotContains(t, out, "\r")
		for i := 0; i < len(out); i++ {
			require.Less(t, out[i], byte(0x80))
		}
		require.True(t, strings.HasPrefix(out, "{"))
	})
}

// PowerShell variable names are case-insensitive, and the rendered script is one
// scope: the prelude, the helpers and the action body share it. A loop's $r is
// the prelude's $R, and a body's $keys is the helpers' $Keys. Both happened:
// winget-upgrade overwrote its own result, and remove-policy emptied the key
// allowlist, so it removed nothing and then deleted the record of what it had
// written. So every variable has one spelling per rendered script, and no action
// body assigns a name the prelude or the helpers own.
func TestRenderedScriptsHaveNoVariableCollisions(t *testing.T) {
	varRe := regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)`)
	for _, p := range allParams(t) {
		s, _, err := Render(p)
		require.NoError(t, err)
		spellings := map[string]string{}
		for _, m := range varRe.FindAllStringSubmatch(s, -1) {
			low := strings.ToLower(m[1])
			if prev, ok := spellings[low]; ok {
				assert.Equal(t, prev, m[1], "%T: $%s and $%s are the same PowerShell variable", p, prev, m[1])
				continue
			}
			spellings[low] = m[1]
		}
	}

	shared := []string{"p", "r", "keys", "statekey"} // common.ps1 and policy-common.ps1
	for _, action := range []Action{ActionApplyPolicy, ActionRemovePolicy, ActionWindowsUpdate, ActionWinget} {
		body, err := scriptFS.ReadFile("scripts/" + string(action) + ".ps1")
		require.NoError(t, err)
		for _, name := range shared {
			assign := regexp.MustCompile(`(?im)(^|[;{(]\s*)\$` + name + `\s*=[^=]|foreach\s*\(\s*\$` + name + `\s+in\b`)
			assert.False(t, assign.Match(body), "%s.ps1 assigns $%s, which the shared prelude or helpers own", action, name)
		}
	}
}

// With pwsh available (CI's Ubuntu runners ship it), check that every
// rendered script parses, and that hostile strings come back out of the
// here-string exactly as they went in.
func TestRenderedScriptsParseInPowerShell(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not installed")
	}
	for _, p := range allParams(t) {
		s, _, err := Render(p)
		require.NoError(t, err)
		cmd := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-Command",
			`$e = $null; [void][System.Management.Automation.Language.Parser]::ParseInput([Console]::In.ReadToEnd(), [ref]$null, [ref]$e); if ($e) { $e | ForEach-Object { $_.Message }; exit 1 }`)
		cmd.Stdin = strings.NewReader(s)
		out, err := cmd.CombinedOutput()
		assert.NoError(t, err, "%T does not parse: %s", p, out)
	}
}

func TestHereStringRoundTripInPowerShell(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not installed")
	}
	hostile := "'@\nWrite-Output PWNED\n@' $(Write-Output PWNED) `\" caf\u00e9 \U0001F600 \t end"
	payload, err := asciiJSON(map[string]string{"data": hostile})
	require.NoError(t, err)
	script := "$P = ConvertFrom-Json @'\n" + payload + "\n'@\n[Console]::Out.Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($P.data)))\n"
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	require.NoError(t, err, string(out))
	assert.NotContains(t, string(out), "PWNED")
	assert.Equal(t, b64(hostile), strings.TrimSpace(string(out)))
}
