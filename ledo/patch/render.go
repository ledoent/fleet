package patch

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/fleetdm/fleet/v4/server/fleet"
)

// Action is one of the fixed actions the module can run on a host.
type Action string

const (
	ActionApplyPolicy   Action = "apply-policy"
	ActionRemovePolicy  Action = "remove-policy"
	ActionWindowsUpdate Action = "windows-update-now"
	ActionWinget        Action = "winget-upgrade"
)

// Actions lists every action, in display order.
var Actions = []Action{ActionWindowsUpdate, ActionWinget, ActionApplyPolicy, ActionRemovePolicy}

func (a Action) Valid() bool {
	for _, x := range Actions {
		if a == x {
			return true
		}
	}
	return false
}

//go:embed scripts/*.ps1
var scriptFS embed.FS

const paramsPlaceholder = "__LEDO_PARAMS__"

// ApplyPolicyParams, RemovePolicyParams, WindowsUpdateParams and
// WingetParams are the only parameter shapes an action script receives.
type ApplyPolicyParams struct {
	Action Action     `json:"action"`
	Hash   string     `json:"hash"`
	Values []RegValue `json:"values"`
}

// MarshalJSON writes the compact form the agent script reads: keys as short
// codes, single-letter types. It keeps apply-policy well inside Fleet's
// 10,000-character limit for ad-hoc scripts.
func (p ApplyPolicyParams) MarshalJSON() ([]byte, error) {
	type wire struct {
		K string `json:"k"`
		N string `json:"n"`
		T string `json:"t"`
		D string `json:"d"`
	}
	vs := make([]wire, 0, len(p.Values))
	for _, v := range p.Values {
		code, ok := keyCodes[v.Key]
		if !ok {
			return nil, fmt.Errorf("registry key %q has no code", v.Key)
		}
		vs = append(vs, wire{K: code, N: v.Name, T: v.Type[:1], D: v.Data})
	}
	return json.Marshal(struct {
		Action Action `json:"action"`
		Hash   string `json:"hash"`
		Values []wire `json:"values"`
	}{p.Action, p.Hash, vs})
}

type RemovePolicyParams struct {
	Action Action `json:"action"`
}

const (
	RebootLater = "later"
	RebootNow   = "now"
)

type WindowsUpdateParams struct {
	Action Action `json:"action"`
	Reboot string `json:"reboot"`
}

type WingetApp struct {
	ID        string   `json:"id"`
	Signer    string   `json:"signer"`
	Processes []string `json:"processes"`
	Force     bool     `json:"force"`
}

type WingetParams struct {
	Action Action      `json:"action"`
	Apps   []WingetApp `json:"apps"`
}

// Render builds the PowerShell for an action: the shared prelude with the
// parameters embedded, then the action body. The result is plain ASCII (the
// agent writes it without a BOM and Windows PowerShell 5.1 reads such files
// as ANSI) and within Fleet's own limit for ad-hoc scripts.
func Render(params any) (script string, sha string, err error) {
	action, err := paramsAction(params)
	if err != nil {
		return "", "", err
	}
	common, err := scriptFS.ReadFile("scripts/common.ps1")
	if err != nil {
		return "", "", err
	}
	body, err := scriptFS.ReadFile("scripts/" + string(action) + ".ps1")
	if err != nil {
		return "", "", err
	}
	if action == ActionApplyPolicy || action == ActionRemovePolicy {
		helpers, err := scriptFS.ReadFile("scripts/policy-common.ps1")
		if err != nil {
			return "", "", err
		}
		body = append(helpers, body...)
	}
	payload, err := asciiJSON(params)
	if err != nil {
		return "", "", err
	}
	if bytes.Count(common, []byte(paramsPlaceholder)) != 1 {
		return "", "", errors.New("prelude must contain the parameter placeholder exactly once")
	}
	s := strings.Replace(string(common), paramsPlaceholder, payload, 1) + string(body)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if err := checkScript(s); err != nil {
		return "", "", fmt.Errorf("%s: %w", action, err)
	}
	sum := sha256.Sum256([]byte(s))
	return s, hex.EncodeToString(sum[:]), nil
}

func paramsAction(params any) (Action, error) {
	switch p := params.(type) {
	case ApplyPolicyParams:
		if p.Action != ActionApplyPolicy {
			return "", errors.New("apply-policy params carry the wrong action")
		}
		if err := checkRegValues(p.Values); err != nil {
			return "", err
		}
		if len(p.Values) == 0 {
			return "", errors.New("apply-policy needs at least one value")
		}
		return p.Action, nil
	case RemovePolicyParams:
		if p.Action != ActionRemovePolicy {
			return "", errors.New("remove-policy params carry the wrong action")
		}
		return p.Action, nil
	case WindowsUpdateParams:
		if p.Action != ActionWindowsUpdate {
			return "", errors.New("windows-update-now params carry the wrong action")
		}
		if p.Reboot != RebootLater && p.Reboot != RebootNow {
			return "", fmt.Errorf("reboot must be %q or %q", RebootLater, RebootNow)
		}
		return p.Action, nil
	case WingetParams:
		if p.Action != ActionWinget {
			return "", errors.New("winget-upgrade params carry the wrong action")
		}
		if len(p.Apps) == 0 {
			return "", errors.New("winget-upgrade needs at least one app")
		}
		for _, a := range p.Apps {
			if !reWingetID.MatchString(a.ID) {
				return "", fmt.Errorf("bad winget id %q", a.ID)
			}
			if a.Signer != SignerNone && !reSigner.MatchString(a.Signer) {
				return "", fmt.Errorf("bad signer for %s", a.ID)
			}
			for _, pr := range a.Processes {
				if !reProcess.MatchString(pr) {
					return "", fmt.Errorf("bad process name for %s", a.ID)
				}
			}
		}
		return p.Action, nil
	}
	return "", fmt.Errorf("unknown parameter type %T", params)
}

// asciiJSON encodes v as single-line JSON with every non-ASCII character
// escaped, so the payload is one line of ASCII. Inside the PowerShell
// here-string that makes a premature terminator ("'@" at the start of a line)
// impossible, whatever the strings contain.
func asciiJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, r := range string(b) {
		switch {
		case r == utf8.RuneError:
			return "", errors.New("invalid UTF-8 in parameters")
		case r < 0x80:
			out.WriteRune(r)
		case r <= 0xFFFF:
			fmt.Fprintf(&out, `\u%04x`, r)
		default:
			r -= 0x10000
			fmt.Fprintf(&out, `\u%04x\u%04x`, 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		}
	}
	s := out.String()
	if strings.ContainsAny(s, "\r\n") {
		return "", errors.New("parameters must encode to a single line")
	}
	return s, nil
}

func checkScript(s string) error {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 || (c < 0x20 && c != '\n' && c != '\t') {
			return fmt.Errorf("non-ASCII or control byte 0x%02x at offset %d", c, i)
		}
	}
	// Hold ourselves to the same rule Fleet applies to ad-hoc scripts run from
	// its UI, rather than relying on the datastore not checking.
	return fleet.ValidateHostScriptContents(s, false)
}
