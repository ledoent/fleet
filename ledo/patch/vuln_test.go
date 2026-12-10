package patch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeFeeds(t *testing.T) string {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, kevFile), []byte(`{"vulnerabilities":[
		{"cveID":"CVE-2026-111497","vendorProject":"Google","product":"Brotli","dateAdded":"2026-10-27","dueDate":"2026-11-10"}]}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, epssFile), []byte(
		"#model_version:v2025.03.14,score_date:2026-12-10T00:00:00+0000\ncve,epss,percentile\nCVE-2026-0001,0.00042,0.1\nCVE-2026-0002,0.11,0.95\nCVE-2026-0003,0.10000,0.94\n"), 0o600))
	return dir
}

func TestVulnFeeds(t *testing.T) {
	v := newVulnFeeds(writeFeeds(t))
	now := time.Now()

	u, ok := v.urgent("CVE-2026-111497", now)
	require.True(t, ok)
	require.NotNil(t, u.KEV)
	assert.Equal(t, "2026-11-10", u.KEV.DueDate)
	assert.Equal(t, "Google Brotli", u.KEV.Product)

	u, ok = v.urgent("CVE-2026-0002", now)
	require.True(t, ok)
	assert.InDelta(t, 0.11, u.EPSS, 1e-9)

	_, ok = v.urgent("CVE-2026-0003", now)
	assert.True(t, ok, "exactly 10% counts, as in vuln-report.sh")

	_, ok = v.urgent("CVE-2026-0001", now)
	assert.False(t, ok)
	_, ok = v.urgent("CVE-1999-0001", now)
	assert.False(t, ok)
}

func TestVulnFeedsWithoutFiles(t *testing.T) {
	_, ok := newVulnFeeds("").urgent("CVE-2026-111497", time.Now())
	assert.False(t, ok)
	_, ok = newVulnFeeds(t.TempDir()).urgent("CVE-2026-111497", time.Now())
	assert.False(t, ok)
}

func TestCompareVersions(t *testing.T) {
	assert.Equal(t, 1, compareVersions("10.0.26300.10248", "10.0.26300.9974"))
	assert.Equal(t, -1, compareVersions("10.0.17763.9376", "10.0.17763.9623"))
	assert.Equal(t, 0, compareVersions("159.0.8154.58", "159.0.8154.58"))
	assert.Equal(t, 1, compareVersions("1.2", ""))
	assert.Equal(t, -1, compareVersions("1.2", "1.2.1"))
	assert.Equal(t, 1, compareVersions("1.0", "1.0-beta"))
	assert.Equal(t, 1, compareVersions("17.10.6.1", "17.7.1.1"))
}
