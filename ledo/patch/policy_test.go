package patch

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func valuesByName(v []RegValue) map[string]RegValue {
	m := map[string]RegValue{}
	for _, x := range v {
		m[x.Key+`\`+x.Name] = x
	}
	return m
}

func TestDesiredPolicyDeadlineRing(t *testing.T) {
	cfg := exampleConfig(t)
	broad, _ := cfg.Ring("broad")
	v := DesiredPolicy(cfg, broad)
	require.NoError(t, checkRegValues(v))
	m := valuesByName(v)

	want := map[string]string{
		KeyWindowsUpdate + `\SetComplianceDeadline`:                         "1",
		KeyWindowsUpdate + `\ConfigureDeadlineForQualityUpdates`:            "3",
		KeyWindowsUpdate + `\ConfigureDeadlineGracePeriod`:                  "2",
		KeyWindowsUpdate + `\ConfigureDeadlineForFeatureUpdates`:            "7",
		KeyWindowsUpdate + `\ConfigureDeadlineGracePeriodForFeatureUpdates`: "2",
		KeyWindowsUpdate + `\ConfigureDeadlineNoAutoReboot`:                 "0",
		KeyWindowsUpdate + `\SetActiveHours`:                                "1",
		KeyWindowsUpdate + `\ActiveHoursStart`:                              "7",
		KeyWindowsUpdate + `\ActiveHoursEnd`:                                "19",
		KeyWindowsUpdate + `\SetDisablePauseUXAccess`:                       "1",
		KeyWindowsUpdate + `\DeferQualityUpdates`:                           "1",
		KeyWindowsUpdate + `\DeferQualityUpdatesPeriodInDays`:               "3",
		KeyWindowsUpdate + `\TargetReleaseVersion`:                          "1",
		KeyWindowsUpdate + `\ProductVersion`:                                "Windows 11",
		KeyWindowsUpdate + `\TargetReleaseVersionInfo`:                      "25H2",
		KeyAU + `\NoAutoUpdate`:                                             "0",
		KeyAU + `\AllowMUUpdateService`:                                     "1",
		KeyChrome + `\RelaunchNotification`:                                 "2",
		KeyChrome + `\RelaunchNotificationPeriod`:                           "259200000",
		KeyEdge + `\RelaunchNotification`:                                   "2",
		KeyEdge + `\RelaunchNotificationPeriod`:                             "259200000",
	}
	for k, data := range want {
		got, ok := m[k]
		if assert.True(t, ok, "missing %s", k) {
			assert.Equal(t, data, got.Data, k)
		}
	}
	assert.NotContains(t, m, KeyAU+`\AUOptions`, "deadline rings leave install timing to Windows")
	assert.Equal(t, RegString, m[KeyWindowsUpdate+`\ProductVersion`].Type)

	var window struct {
		Entries []struct {
			Start struct{ Hour, Minute int } `json:"start"`
			Dur   int                        `json:"duration_mins"`
		} `json:"entries"`
	}
	require.NoError(t, json.Unmarshal([]byte(m[KeyChrome+`\RelaunchWindow`].Data), &window))
	require.Len(t, window.Entries, 1)
	assert.Equal(t, 20, window.Entries[0].Start.Hour)
	assert.Equal(t, 480, window.Entries[0].Dur)
}

func TestDesiredPolicyPilotHasNoDeferral(t *testing.T) {
	cfg := exampleConfig(t)
	pilot, _ := cfg.Ring("pilot")
	m := valuesByName(DesiredPolicy(cfg, pilot))
	assert.NotContains(t, m, KeyWindowsUpdate+`\DeferQualityUpdates`)
	assert.Equal(t, "2", m[KeyWindowsUpdate+`\ConfigureDeadlineForQualityUpdates`].Data)
}

func TestDesiredPolicyNotifyRing(t *testing.T) {
	cfg := exampleConfig(t)
	server, _ := cfg.Ring("server")
	m := valuesByName(DesiredPolicy(cfg, server))
	assert.Equal(t, "3", m[KeyAU+`\AUOptions`].Data)
	assert.NotContains(t, m, KeyWindowsUpdate+`\SetComplianceDeadline`)
	assert.NotContains(t, m, KeyWindowsUpdate+`\TargetReleaseVersion`, "no feature pin on servers")
}

func TestDesiredPolicyNoBrowserPolicyWhenOff(t *testing.T) {
	cfg := exampleConfig(t)
	cfg.Browsers = Browsers{}
	broad, _ := cfg.Ring("broad")
	for _, v := range DesiredPolicy(cfg, broad) {
		assert.NotEqual(t, KeyChrome, v.Key)
		assert.NotEqual(t, KeyEdge, v.Key)
	}
}

func TestPolicyHash(t *testing.T) {
	cfg := exampleConfig(t)
	pilot, _ := cfg.Ring("pilot")
	broad, _ := cfg.Ring("broad")
	a, b := PolicyHash(DesiredPolicy(cfg, pilot)), PolicyHash(DesiredPolicy(cfg, broad))
	assert.Len(t, a, 16)
	assert.NotEqual(t, a, b)
	assert.Equal(t, a, PolicyHash(DesiredPolicy(cfg, pilot)), "stable")
	cfg.ActiveHours.End = 18
	assert.NotEqual(t, a, PolicyHash(DesiredPolicy(cfg, pilot)), "a config change changes the hash")
}

func TestCheckRegValues(t *testing.T) {
	assert.NoError(t, checkRegValues([]RegValue{{Key: KeyAU, Name: "x", Type: RegDWORD, Data: "1"}}))
	assert.Error(t, checkRegValues([]RegValue{{Key: `SOFTWARE\Microsoft\Windows\CurrentVersion\Run`, Name: "x", Type: RegString, Data: "evil.exe"}}))
	assert.Error(t, checkRegValues([]RegValue{{Key: KeyWindowsUpdate + "Evil", Name: "x", Type: RegDWORD, Data: "1"}}))
	assert.Error(t, checkRegValues([]RegValue{{Key: KeyWindowsUpdate + `\Sub`, Name: "x", Type: RegDWORD, Data: "1"}}), "only the four known keys, not subkeys")
	assert.Error(t, checkRegValues([]RegValue{{Key: KeyAU, Name: "x y", Type: RegDWORD, Data: "1"}}))
	assert.Error(t, checkRegValues([]RegValue{{Key: KeyAU, Name: "x", Type: RegDWORD, Data: "4294967295"}}))
	assert.Error(t, checkRegValues([]RegValue{{Key: KeyAU, Name: "x", Type: "binary", Data: "00"}}))
}
