package patch

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReportSummary(t *testing.T) {
	assert.Nil(t, reportSummary(nil))

	wu := reportSummary(&Report{
		Action: string(ActionWindowsUpdate), OK: true, Found: 2, Installed: 1, Failed: 1, RebootRequired: true,
		Updates: List[UpdateResult]{{Title: "2026-12 Cumulative Update", KB: "KB5070000", Result: "succeeded"}, {Title: "Defender", Result: "failed"}},
		OS:      &OSInfo{Build: 26100, UBR: 7462},
	})
	assert.Equal(t, 1, wu["installed"])
	assert.Equal(t, []string{"KB5070000:succeeded"}, wu["kbs"], "titles are left out; updates without a KB are counted, not listed")
	assert.Equal(t, 7462, wu["ubr"])

	wg := reportSummary(&Report{Action: string(ActionWinget), OK: true, Apps: List[AppResult]{
		{ID: "Google.Chrome", Status: AppUpgraded, Version: "143.0.7499.41", Detail: "long installer output"},
		{ID: "Adobe.Acrobat.Reader.64-bit", Status: AppSkippedRunning},
	}})
	assert.Equal(t, map[string]string{
		"Google.Chrome":               "upgraded 143.0.7499.41",
		"Adobe.Acrobat.Reader.64-bit": "skipped_running",
	}, wg["apps"])

	conflict := reportSummary(&Report{Action: string(ActionApplyPolicy), Conflicts: List[string]{"WUServer is set"}})
	assert.Equal(t, false, conflict["ok"])
	assert.Equal(t, 1, conflict["conflicts"])
}
