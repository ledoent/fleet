package patch

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is the declarative patch policy. It is read from a file (normally a
// ConfigMap kept in the infrastructure repository), never edited in the UI,
// so every change is a reviewed pull request.
type Config struct {
	// Operators may run patch actions in addition to global admins. Emails,
	// compared case-insensitively with the Fleet user's email.
	Operators []string `yaml:"operators" json:"operators"`
	// ActiveHours is the working day, in each device's local time. Windows
	// does not restart for updates inside it until a deadline has passed.
	ActiveHours ActiveHours `yaml:"active_hours" json:"active_hours"`
	// Browsers sets Chrome and Edge relaunch policy.
	Browsers Browsers `yaml:"browsers" json:"browsers"`
	// TargetRelease optionally pins the Windows feature release.
	TargetRelease *TargetRelease `yaml:"target_release,omitempty" json:"target_release,omitempty"`
	// Rings, in priority order: a host in several ring labels gets the first.
	Rings []Ring `yaml:"rings" json:"rings"`
	// Apps is the winget allowlist.
	Apps []App `yaml:"apps" json:"apps"`
}

type ActiveHours struct {
	Start int `yaml:"start" json:"start"`
	End   int `yaml:"end" json:"end"`
}

type Browsers struct {
	// RelaunchPeriodHours is how long a user may postpone a browser restart
	// after an update. 0 leaves browser policy alone.
	RelaunchPeriodHours int `yaml:"relaunch_period_hours" json:"relaunch_period_hours"`
	// RelaunchWindowStart ("HH:MM", device local time) and RelaunchWindowHours
	// restrict the forced relaunch to that window. Both empty/0 for no window.
	RelaunchWindowStart string `yaml:"relaunch_window_start" json:"relaunch_window_start"`
	RelaunchWindowHours int    `yaml:"relaunch_window_hours" json:"relaunch_window_hours"`
}

type TargetRelease struct {
	Product string `yaml:"product" json:"product"` // "Windows 11" or "Windows 10"
	Version string `yaml:"version" json:"version"` // e.g. "25H2"
}

const (
	ModeDeadline = "deadline" // install automatically, restart by a deadline
	ModeNotify   = "notify"   // download and notify only (servers)
)

type Ring struct {
	Name  string `yaml:"name" json:"name"`
	Label string `yaml:"label" json:"label"` // Fleet label whose hosts are in this ring
	Mode  string `yaml:"mode" json:"mode"`
	// Deadline rings only.
	DeferQualityDays int `yaml:"defer_quality_days" json:"defer_quality_days"`
	DeadlineDays     int `yaml:"deadline_days" json:"deadline_days"`
	GraceDays        int `yaml:"grace_days" json:"grace_days"`
	// Apps runs the daily winget sweep for this ring. Defaults to true for
	// deadline rings and false for notify rings.
	Apps *bool `yaml:"apps,omitempty" json:"apps,omitempty"`
}

// AppsEnabled reports whether the daily winget sweep runs for the ring.
func (r Ring) AppsEnabled() bool {
	if r.Apps != nil {
		return *r.Apps
	}
	return r.Mode == ModeDeadline
}

// SignerNone marks an allowlisted app whose installer is not Authenticode
// signed. It has to be written out explicitly, so it shows up in review.
const SignerNone = "none"

type App struct {
	ID string `yaml:"id" json:"id"` // winget package identifier
	// Name is the program name as Fleet's software inventory shows it, used
	// only to show which hosts run a vulnerable version.
	Name string `yaml:"name" json:"name"`
	// Signer must appear in the installer's Authenticode signer subject.
	Signer string `yaml:"signer" json:"signer"`
	// Processes (without .exe) that mean the app is in use. A scheduled
	// upgrade skips a host while any of them runs.
	Processes []string `yaml:"processes" json:"processes"`
	// ForceAfterDays: after this many days of being skipped because the app
	// was running, the scheduled upgrade goes ahead anyway. 0 never forces.
	ForceAfterDays int `yaml:"force_after_days" json:"force_after_days"`
}

var (
	reEmail     = regexp.MustCompile(`^[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}$`)
	reRingName  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	reLabel     = regexp.MustCompile(`^[\x20-\x7E]{1,255}$`)
	reWingetID  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]{0,127}$`)
	reAppName   = regexp.MustCompile(`^[\x20-\x7E]{0,255}$`)
	reSigner    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 .,&()'/-]{1,127}$`) // no wildcard characters: it is used with -like
	reProcess   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]{0,63}$`)
	reHHMM      = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)
	reRelease   = regexp.MustCompile(`^[0-9]{2}H[12]$`)
	validModes  = map[string]bool{ModeDeadline: true, ModeNotify: true}
	validTarget = map[string]bool{"Windows 10": true, "Windows 11": true}
)

// LoadedConfig is a parsed config and where it came from.
type LoadedConfig struct {
	Config *Config `json:"config,omitempty"`
	Path   string  `json:"path"`
	SHA256 string  `json:"sha256,omitempty"`
	Error  string  `json:"error,omitempty"`
}

// LoadConfig reads, strictly decodes, normalises and validates a config file.
func LoadConfig(path string) (*Config, string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(b)
	cfg, err := ParseConfig(b)
	return cfg, hex.EncodeToString(sum[:]), err
}

// ParseConfig strictly decodes (unknown keys are errors), normalises and
// validates a config document.
func ParseConfig(b []byte) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	cfg.normalise()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) normalise() {
	for i, e := range c.Operators {
		c.Operators[i] = strings.ToLower(strings.TrimSpace(e))
	}
	for i := range c.Apps {
		a := &c.Apps[i]
		a.ID = strings.TrimSpace(a.ID)
		a.Signer = strings.TrimSpace(a.Signer)
		for j, p := range a.Processes {
			p = strings.TrimSpace(p)
			if strings.HasSuffix(strings.ToLower(p), ".exe") {
				p = p[:len(p)-4]
			}
			a.Processes[j] = p
		}
	}
}

// Validate checks every value against the ranges Windows accepts and the
// character sets the agent scripts rely on.
func (c *Config) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	for _, e := range c.Operators {
		if !reEmail.MatchString(e) {
			bad("operators: %q is not an email address", e)
		}
	}

	ah := c.ActiveHours
	if ah.Start < 0 || ah.Start > 23 || ah.End < 0 || ah.End > 23 || ah.Start == ah.End {
		bad("active_hours: start and end must be different hours between 0 and 23")
	} else if span := (ah.End - ah.Start + 24) % 24; span > 18 {
		bad("active_hours: Windows allows at most 18 hours, got %d", span)
	}

	b := c.Browsers
	if b.RelaunchPeriodHours < 0 || b.RelaunchPeriodHours > 168 {
		bad("browsers.relaunch_period_hours: must be 0 (off) to 168")
	}
	switch {
	case b.RelaunchWindowStart == "" && b.RelaunchWindowHours == 0:
	case !reHHMM.MatchString(b.RelaunchWindowStart):
		bad("browsers.relaunch_window_start: must be HH:MM")
	case b.RelaunchWindowHours < 1 || b.RelaunchWindowHours > 23:
		bad("browsers.relaunch_window_hours: must be 1 to 23")
	}
	if b.RelaunchWindowStart != "" && b.RelaunchPeriodHours == 0 {
		bad("browsers: a relaunch window needs relaunch_period_hours")
	}

	if t := c.TargetRelease; t != nil {
		if !validTarget[t.Product] {
			bad(`target_release.product: must be "Windows 10" or "Windows 11"`)
		}
		if !reRelease.MatchString(t.Version) {
			bad("target_release.version: must look like 25H2")
		}
	}

	if len(c.Rings) == 0 {
		bad("rings: at least one ring is required")
	}
	names, labels := map[string]bool{}, map[string]bool{}
	for i, r := range c.Rings {
		where := fmt.Sprintf("rings[%d]", i)
		if !reRingName.MatchString(r.Name) {
			bad("%s.name: must match %s", where, reRingName)
		}
		if names[r.Name] {
			bad("%s.name: %q is used twice", where, r.Name)
		}
		names[r.Name] = true
		if !reLabel.MatchString(r.Label) {
			bad("%s.label: required, printable ASCII", where)
		}
		if labels[r.Label] {
			bad("%s.label: %q is used by two rings", where, r.Label)
		}
		labels[r.Label] = true
		if !validModes[r.Mode] {
			bad("%s.mode: must be %q or %q", where, ModeDeadline, ModeNotify)
		}
		if r.Mode == ModeDeadline {
			if r.DeferQualityDays < 0 || r.DeferQualityDays > 30 {
				bad("%s.defer_quality_days: must be 0 to 30", where)
			}
			if r.DeadlineDays < 0 || r.DeadlineDays > 30 {
				bad("%s.deadline_days: must be 0 to 30", where)
			}
			if r.GraceDays < 0 || r.GraceDays > 7 {
				bad("%s.grace_days: must be 0 to 7", where)
			}
		} else if r.DeferQualityDays != 0 || r.DeadlineDays != 0 || r.GraceDays != 0 {
			bad("%s: deferral, deadline and grace only apply to deadline rings", where)
		}
	}

	ids := map[string]bool{}
	for i, a := range c.Apps {
		where := fmt.Sprintf("apps[%d]", i)
		if !reWingetID.MatchString(a.ID) {
			bad("%s.id: %q is not a winget package identifier", where, a.ID)
		}
		if ids[strings.ToLower(a.ID)] {
			bad("%s.id: %q is listed twice", where, a.ID)
		}
		ids[strings.ToLower(a.ID)] = true
		if !reAppName.MatchString(a.Name) {
			bad("%s.name: printable ASCII only", where)
		}
		if a.Signer != SignerNone && !reSigner.MatchString(a.Signer) {
			bad("%s.signer: required; the signer's name as it appears in the certificate subject, or %q for an unsigned installer", where, SignerNone)
		}
		for _, p := range a.Processes {
			if !reProcess.MatchString(p) {
				bad("%s.processes: %q is not a process name", where, p)
			}
		}
		if a.ForceAfterDays < 0 || a.ForceAfterDays > 30 {
			bad("%s.force_after_days: must be 0 (never) to 30", where)
		}
	}

	return errors.Join(errs...)
}

// Ring returns the ring with the given name.
func (c *Config) Ring(name string) (Ring, bool) {
	for _, r := range c.Rings {
		if r.Name == name {
			return r, true
		}
	}
	return Ring{}, false
}

// App returns the allowlist entry for a winget ID (case-insensitive).
func (c *Config) App(id string) (App, bool) {
	for _, a := range c.Apps {
		if strings.EqualFold(a.ID, id) {
			return a, true
		}
	}
	return App{}, false
}

// IsOperator reports whether email is listed as an operator.
func (c *Config) IsOperator(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	for _, e := range c.Operators {
		if e == email {
			return true
		}
	}
	return false
}
