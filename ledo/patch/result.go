package patch

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// ResultPrefix starts the one line of JSON each action script prints last.
// orbit keeps the tail of the output when it truncates, so the line survives.
const ResultPrefix = "LEDOPATCH:"

// Report is what an action script reports. Fields are filled per action.
type Report struct {
	Action string `json:"action"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`

	// State, reported by every action.
	OS                 *OSInfo `json:"os,omitempty"`
	PendingReboot      *bool   `json:"pending_reboot,omitempty"`
	LastInstallSuccess string  `json:"last_install_success,omitempty"`
	LastSearchSuccess  string  `json:"last_search_success,omitempty"`
	Winget             *bool   `json:"winget,omitempty"`

	// apply-policy / remove-policy
	PolicyHash string       `json:"policy_hash,omitempty"`
	Changed    int          `json:"changed,omitempty"`
	Removed    int          `json:"removed,omitempty"`
	Conflicts  List[string] `json:"conflicts,omitempty"`
	Kept       List[string] `json:"kept,omitempty"`

	// windows-update-now
	Found           int                `json:"found,omitempty"`
	Installed       int                `json:"installed,omitempty"`
	Failed          int                `json:"failed,omitempty"`
	RebootRequired  bool               `json:"reboot_required,omitempty"`
	RebootScheduled bool               `json:"reboot_scheduled,omitempty"`
	Updates         List[UpdateResult] `json:"updates,omitempty"`

	// winget-upgrade
	Apps List[AppResult] `json:"apps,omitempty"`
}

type OSInfo struct {
	Build          int    `json:"build"`
	UBR            int    `json:"ubr"`
	DisplayVersion string `json:"display_version,omitempty"`
}

type UpdateResult struct {
	Title   string `json:"title"`
	KB      string `json:"kb,omitempty"`
	Result  string `json:"result"`
	HResult string `json:"hresult,omitempty"`
}

// App result statuses.
const (
	AppUpgraded       = "upgraded"
	AppCurrent        = "current"
	AppNotInstalled   = "not_installed"
	AppSkippedRunning = "skipped_running"
	AppSkippedScope   = "skipped_scope"
	AppRefusedSigner  = "refused_signer"
	AppFailed         = "failed"
)

type AppResult struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// ErrNoResult means the output carries no result line, for example because
// the script was killed by the timeout or never started.
var ErrNoResult = errors.New("no result line in the script output")

// ParseResult finds the last result line in a script's output.
func ParseResult(output string) (*Report, error) {
	output = strings.ReplaceAll(output, "\r\n", "\n")
	lines := strings.Split(output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, ResultPrefix) {
			continue
		}
		var r Report
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, ResultPrefix)), &r); err != nil {
			return nil, err
		}
		return &r, nil
	}
	return nil, ErrNoResult
}

// List decodes a JSON array, and also the two shapes Windows PowerShell 5.1's
// ConvertTo-Json produces for arrays on some systems: a bare value for a
// one-element array, and {"value":[...],"Count":n} for a wrapped array.
type List[T any] []T

func (l *List[T]) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) == 0 || string(b) == "null":
		*l = nil
	case b[0] == '[':
		var s []T
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*l = s
	case b[0] == '{':
		var w struct {
			Value *[]T `json:"value"`
		}
		if err := json.Unmarshal(b, &w); err == nil && w.Value != nil {
			*l = *w.Value
			return nil
		}
		fallthrough
	default:
		var one T
		if err := json.Unmarshal(b, &one); err != nil {
			return err
		}
		*l = List[T]{one}
	}
	return nil
}
