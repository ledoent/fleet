package patch

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func exampleConfig(t *testing.T) *Config {
	t.Helper()
	cfg, sum, err := LoadConfig("testdata/patch-policy.yaml")
	require.NoError(t, err)
	require.Len(t, sum, 64)
	return cfg
}

func TestExampleConfig(t *testing.T) {
	cfg := exampleConfig(t)
	assert.Equal(t, []string{"it.operator@example.com"}, cfg.Operators)
	require.Len(t, cfg.Rings, 3)
	assert.Equal(t, ModeNotify, cfg.Rings[0].Mode)
	assert.False(t, cfg.Rings[0].AppsEnabled(), "notify rings skip apps by default")
	assert.True(t, cfg.Rings[1].AppsEnabled(), "deadline rings run apps by default")
	a, ok := cfg.App("google.chrome")
	require.True(t, ok, "app lookup is case-insensitive")
	assert.Equal(t, []string{"chrome"}, a.Processes)
	assert.True(t, cfg.IsOperator(" IT.Operator@Example.com "))
	assert.False(t, cfg.IsOperator("someone@example.com"))
}

func TestConfigNormalises(t *testing.T) {
	cfg, err := ParseConfig([]byte(`
operators: [" Ops@Example.COM "]
active_hours: {start: 8, end: 18}
rings: [{name: r, label: L, mode: deadline}]
apps: [{id: X.Y, signer: Vendor Inc., processes: ["App.EXE"]}]
`))
	require.NoError(t, err)
	assert.Equal(t, "ops@example.com", cfg.Operators[0])
	assert.Equal(t, "App", cfg.Apps[0].Processes[0])
}

func TestConfigRejects(t *testing.T) {
	base := "active_hours: {start: 7, end: 19}\nrings: [{name: r, label: L, mode: deadline}]\n"
	cases := map[string]string{
		"unknown key":           base + "surprise: 1\n",
		"bad operator":          base + "operators: [not-an-email]\n",
		"active hours too long": "active_hours: {start: 1, end: 23}\nrings: [{name: r, label: L, mode: deadline}]\n",
		"active hours equal":    "active_hours: {start: 9, end: 9}\nrings: [{name: r, label: L, mode: deadline}]\n",
		"no rings":              "active_hours: {start: 7, end: 19}\n",
		"bad ring name":         "active_hours: {start: 7, end: 19}\nrings: [{name: Pilot, label: L, mode: deadline}]\n",
		"duplicate ring":        "active_hours: {start: 7, end: 19}\nrings: [{name: r, label: A, mode: deadline}, {name: r, label: B, mode: deadline}]\n",
		"duplicate label":       "active_hours: {start: 7, end: 19}\nrings: [{name: a, label: L, mode: deadline}, {name: b, label: L, mode: deadline}]\n",
		"bad mode":              "active_hours: {start: 7, end: 19}\nrings: [{name: r, label: L, mode: often}]\n",
		"deadline too long":     "active_hours: {start: 7, end: 19}\nrings: [{name: r, label: L, mode: deadline, deadline_days: 31}]\n",
		"grace too long":        "active_hours: {start: 7, end: 19}\nrings: [{name: r, label: L, mode: deadline, grace_days: 8}]\n",
		"deadline on notify":    "active_hours: {start: 7, end: 19}\nrings: [{name: r, label: L, mode: notify, deadline_days: 2}]\n",
		"label not ascii":       "active_hours: {start: 7, end: 19}\nrings: [{name: r, label: \"Ring \u00e9\", mode: deadline}]\n",
		"bad winget id":         base + "apps: [{id: \"x y\", signer: V}]\n",
		"duplicate app":         base + "apps: [{id: A.B, signer: V1}, {id: a.b, signer: V2}]\n",
		"missing signer":        base + "apps: [{id: A.B}]\n",
		"wildcard in signer":    base + "apps: [{id: A.B, signer: \"Vendor*\"}]\n",
		"bad process":           base + "apps: [{id: A.B, signer: V1, processes: [\"a;b\"]}]\n",
		"force too long":        base + "apps: [{id: A.B, signer: V1, force_after_days: 99}]\n",
		"relaunch too long":     base + "browsers: {relaunch_period_hours: 200}\n",
		"bad window":            base + "browsers: {relaunch_period_hours: 72, relaunch_window_start: \"25:00\", relaunch_window_hours: 4}\n",
		"window without period": base + "browsers: {relaunch_window_start: \"20:00\", relaunch_window_hours: 4}\n",
		"bad target product":    base + "target_release: {product: \"Windows 12\", version: 25H2}\n",
		"bad target version":    base + "target_release: {product: \"Windows 11\", version: \"2025\"}\n",
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseConfig([]byte(doc))
			assert.Error(t, err)
		})
	}
}

func TestLoadConfigMissingFile(t *testing.T) {
	_, _, err := LoadConfig(t.TempDir() + "/nope.yaml")
	assert.True(t, os.IsNotExist(err))
}

func TestConfigErrorsListEveryProblem(t *testing.T) {
	_, err := ParseConfig([]byte("active_hours: {start: 9, end: 9}\nrings: [{name: Bad, label: \"\", mode: x}]\n"))
	require.Error(t, err)
	msg := err.Error()
	for _, want := range []string{"active_hours", "rings[0].name", "rings[0].label", "rings[0].mode"} {
		assert.True(t, strings.Contains(msg, want), "missing %q in %q", want, msg)
	}
}
