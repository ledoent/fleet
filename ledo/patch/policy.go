package patch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
)

var reValueName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)

// Registry keys the agent script may write, relative to HKLM. The script
// carries the same list and refuses anything outside it.
const (
	KeyWindowsUpdate = `SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate`
	KeyAU            = KeyWindowsUpdate + `\AU`
	KeyEdge          = `SOFTWARE\Policies\Microsoft\Edge`
	KeyChrome        = `SOFTWARE\Policies\Google\Chrome`
)

// keyCodes are the only registry keys apply-policy writes, with the short
// code the agent script receives. The script holds the same table, so it
// cannot be asked to write anywhere else.
var keyCodes = map[string]string{
	KeyWindowsUpdate: "wu",
	KeyAU:            "au",
	KeyEdge:          "edge",
	KeyChrome:        "chrome",
}

const (
	RegDWORD  = "dword"
	RegString = "string"
)

// RegValue is one registry policy value.
type RegValue struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Type string `json:"type"`
	Data string `json:"data"`
}

// DesiredPolicy is the registry state a ring should have. Values are the
// Group Policy registry equivalents of the Windows Update for Business
// settings, which Windows honours on domain-joined, Entra-joined and
// workgroup machines alike.
func DesiredPolicy(cfg *Config, ring Ring) []RegValue {
	var v []RegValue
	dw := func(key, name string, n int) {
		v = append(v, RegValue{Key: key, Name: name, Type: RegDWORD, Data: strconv.Itoa(n)})
	}
	sz := func(key, name, s string) {
		v = append(v, RegValue{Key: key, Name: name, Type: RegString, Data: s})
	}

	// Updates from Microsoft Update for other Microsoft products (WSL, Office
	// MSI, SQL components) on every ring.
	dw(KeyAU, "NoAutoUpdate", 0)
	dw(KeyAU, "AllowMUUpdateService", 1)

	switch ring.Mode {
	case ModeDeadline:
		// "Specify deadlines for automatic updates and restarts".
		dw(KeyWindowsUpdate, "SetComplianceDeadline", 1)
		dw(KeyWindowsUpdate, "ConfigureDeadlineForQualityUpdates", ring.DeadlineDays)
		dw(KeyWindowsUpdate, "ConfigureDeadlineGracePeriod", ring.GraceDays)
		dw(KeyWindowsUpdate, "ConfigureDeadlineForFeatureUpdates", max(ring.DeadlineDays, 7))
		dw(KeyWindowsUpdate, "ConfigureDeadlineGracePeriodForFeatureUpdates", max(ring.GraceDays, 2))
		dw(KeyWindowsUpdate, "ConfigureDeadlineNoAutoReboot", 0)
		// Restart outside working hours until the deadline.
		dw(KeyWindowsUpdate, "SetActiveHours", 1)
		dw(KeyWindowsUpdate, "ActiveHoursStart", cfg.ActiveHours.Start)
		dw(KeyWindowsUpdate, "ActiveHoursEnd", cfg.ActiveHours.End)
		// Users cannot pause updates past the deadline.
		dw(KeyWindowsUpdate, "SetDisablePauseUXAccess", 1)
		if ring.DeferQualityDays > 0 {
			dw(KeyWindowsUpdate, "DeferQualityUpdates", 1)
			dw(KeyWindowsUpdate, "DeferQualityUpdatesPeriodInDays", ring.DeferQualityDays)
		}
		if t := cfg.TargetRelease; t != nil {
			dw(KeyWindowsUpdate, "TargetReleaseVersion", 1)
			sz(KeyWindowsUpdate, "ProductVersion", t.Product)
			sz(KeyWindowsUpdate, "TargetReleaseVersionInfo", t.Version)
		}
	case ModeNotify:
		// Download automatically, install when someone chooses to.
		dw(KeyAU, "AUOptions", 3)
	}

	if b := cfg.Browsers; b.RelaunchPeriodHours > 0 {
		for _, key := range []string{KeyChrome, KeyEdge} {
			dw(key, "RelaunchNotification", 2) // 2 = required
			dw(key, "RelaunchNotificationPeriod", b.RelaunchPeriodHours*3600*1000)
			if b.RelaunchWindowStart != "" {
				sz(key, "RelaunchWindow", relaunchWindowJSON(b.RelaunchWindowStart, b.RelaunchWindowHours))
			}
		}
	}

	sort.Slice(v, func(i, j int) bool {
		if v[i].Key != v[j].Key {
			return v[i].Key < v[j].Key
		}
		return v[i].Name < v[j].Name
	})
	return v
}

func relaunchWindowJSON(start string, hours int) string {
	h, _ := strconv.Atoi(start[:2])
	m, _ := strconv.Atoi(start[3:])
	type hm struct {
		Hour   int `json:"hour"`
		Minute int `json:"minute"`
	}
	type entry struct {
		Start        hm  `json:"start"`
		DurationMins int `json:"duration_mins"`
	}
	b, _ := json.Marshal(struct {
		Entries []entry `json:"entries"`
	}{[]entry{{Start: hm{h, m}, DurationMins: hours * 60}}})
	return string(b)
}

// PolicyHash identifies a desired policy. The agent echoes it back after
// applying it, so a config change or ring move shows up as a mismatch.
func PolicyHash(values []RegValue) string {
	h := sha256.New()
	for _, v := range values {
		fmt.Fprintf(h, "%s\t%s\t%s\t%s\n", v.Key, v.Name, v.Type, v.Data)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// checkRegValues is the server-side twin of the agent's key check.
func checkRegValues(values []RegValue) error {
	for _, v := range values {
		if _, ok := keyCodes[v.Key]; !ok {
			return fmt.Errorf("registry key %q is not one apply-policy may write", v.Key)
		}
		if !reValueName.MatchString(v.Name) {
			return fmt.Errorf("bad registry value name %q", v.Name)
		}
		switch v.Type {
		case RegDWORD:
			n, err := strconv.ParseInt(v.Data, 10, 64)
			if err != nil || n < 0 || n > 2147483647 {
				return fmt.Errorf("%s: dword out of range", v.Name)
			}
		case RegString:
		default:
			return fmt.Errorf("%s: unknown type %q", v.Name, v.Type)
		}
	}
	return nil
}
