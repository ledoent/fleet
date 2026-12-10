package patch

import (
	"context"
	"log/slog"
)

// Audit lines.
//
// Fleet's own activity log reaches the database only, where an admin can
// expire it, and its stdout audit log is not part of the free build. So every
// patch request and every finished run is also written as one structured log
// line carrying audit=true. With JSON logging on, a log router (for example a
// Cloud Logging sink filtered on jsonPayload.audit=true and
// jsonPayload.component="ledo-patch") can copy exactly these lines to storage
// that Fleet's admins cannot change.
//
// Events: "request" (queued by a person or the schedule), "run" (a run
// finished, failed or was cancelled) and "denied" (a refused attempt to
// queue). The lines carry IDs, hashes and outcomes, never script bodies or
// output.

// auditHost is one host a request was queued on.
type auditHost struct {
	HostID       uint   `json:"host_id"`
	ExecutionID  string `json:"execution_id"`
	ScriptSHA256 string `json:"script_sha256"`
}

func (s *Service) audit(ctx context.Context, event string, attrs ...any) {
	s.logger.Log(ctx, slog.LevelInfo, "ledo patch audit: "+event, append([]any{"audit", true, "event", event}, attrs...)...)
}

// reportSummary is the part of a run's report that belongs in an audit
// line: what changed and whether it worked, without update titles or output.
func reportSummary(r *Report) map[string]any {
	if r == nil {
		return nil
	}
	m := map[string]any{"ok": r.OK}
	if r.Error != "" {
		m["error"] = r.Error
	}
	if len(r.Conflicts) > 0 {
		m["conflicts"] = len(r.Conflicts)
	}
	switch Action(r.Action) {
	case ActionApplyPolicy:
		m["policy_hash"] = r.PolicyHash
		m["changed"] = r.Changed
		m["removed"] = r.Removed
	case ActionRemovePolicy:
		m["kept"] = len(r.Kept)
	case ActionWindowsUpdate:
		m["found"] = r.Found
		m["installed"] = r.Installed
		m["failed"] = r.Failed
		m["reboot_required"] = r.RebootRequired
		m["reboot_scheduled"] = r.RebootScheduled
		var kbs []string
		for _, u := range r.Updates {
			if u.KB != "" {
				kbs = append(kbs, u.KB+":"+u.Result)
			}
		}
		if len(kbs) > 0 {
			m["kbs"] = kbs
		}
	case ActionWinget:
		apps := make(map[string]string, len(r.Apps))
		for _, a := range r.Apps {
			v := a.Status
			if a.Version != "" {
				v += " " + a.Version
			}
			apps[a.ID] = v
		}
		m["apps"] = apps
	}
	if r.OS != nil && r.OS.Build > 0 {
		m["build"] = r.OS.Build
		m["ubr"] = r.OS.UBR
	}
	return m
}

func (s *Service) auditRun(ctx context.Context, r runRow, status string, exit *int64, summary map[string]any) {
	attrs := []any{
		"run_id", r.ID, "request_id", r.RequestID, "host_id", r.HostID, "action", r.Action,
		"execution_id", r.ExecutionID, "status", status, "result", summary,
	}
	if exit != nil {
		attrs = append(attrs, "exit_code", *exit)
	}
	s.audit(ctx, "run", attrs...)
}
