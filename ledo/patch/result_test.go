package patch

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestParseResultTakesLastLine(t *testing.T) {
	out := "noise\r\nLEDOPATCH:{\"action\":\"x\",\"ok\":false}\r\nmore noise\r\nLEDOPATCH:{\"action\":\"apply-policy\",\"ok\":true,\"policy_hash\":\"abc\",\"os\":{\"build\":26300,\"ubr\":9974},\"pending_reboot\":true}\r\n"
	r, err := ParseResult(out)
	require.NoError(t, err)
	assert.True(t, r.OK)
	assert.Equal(t, "abc", r.PolicyHash)
	assert.Equal(t, 26300, r.OS.Build)
	require.NotNil(t, r.PendingReboot)
	assert.True(t, *r.PendingReboot)
}

func TestParseResultMissing(t *testing.T) {
	_, err := ParseResult("Exception: something broke\n")
	assert.ErrorIs(t, err, ErrNoResult)
	_, err = ParseResult("")
	assert.ErrorIs(t, err, ErrNoResult)
}

func TestParseResultBadJSON(t *testing.T) {
	_, err := ParseResult("LEDOPATCH:{not json")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNoResult)
}

// Windows PowerShell 5.1 shapes for arrays.
func TestParseResultPowerShellArrayShapes(t *testing.T) {
	cases := map[string]string{
		"array":        `{"action":"winget-upgrade","ok":true,"apps":[{"id":"A.B","status":"upgraded"}],"conflicts":["c"]}`,
		"scalar":       `{"action":"winget-upgrade","ok":true,"apps":{"id":"A.B","status":"upgraded"},"conflicts":"c"}`,
		"wrapped":      `{"action":"winget-upgrade","ok":true,"apps":{"value":[{"id":"A.B","status":"upgraded"}],"Count":1},"conflicts":{"value":["c"],"Count":1}}`,
		"wrappedEmpty": `{"action":"winget-upgrade","ok":true,"apps":{"value":[],"Count":0}}`,
	}
	for name, js := range cases {
		t.Run(name, func(t *testing.T) {
			r, err := ParseResult(ResultPrefix + js)
			require.NoError(t, err)
			if name == "wrappedEmpty" {
				assert.Empty(t, r.Apps)
				return
			}
			require.Len(t, r.Apps, 1)
			assert.Equal(t, AppUpgraded, r.Apps[0].Status)
			assert.Equal(t, []string{"c"}, []string(r.Conflicts))
		})
	}
}
