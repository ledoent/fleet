package patch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/jmoiron/sqlx"
)

// Datastore is the narrow part of fleet.Datastore this module uses. All
// writes to upstream tables go through it; if upstream changes one of these
// methods, the build breaks here rather than at runtime.
type Datastore interface {
	NewHostScriptExecutionRequest(ctx context.Context, request *fleet.HostScriptRequestPayload) (*fleet.HostScriptResult, error)
	NewInternalHostScriptExecutionRequest(ctx context.Context, request *fleet.HostScriptRequestPayload) (*fleet.HostScriptResult, error)
	GetHostScriptExecutionResult(ctx context.Context, execID string) (*fleet.HostScriptResult, error)
	ListPendingHostScriptExecutions(ctx context.Context, hostID uint) ([]*fleet.HostScriptResult, error)
}

// store holds this module's SQL: its own ledo_patch_* tables, and read-only
// queries of upstream tables (exercised by the integration tests, so schema
// drift in a new upstream release fails CI).
type store struct {
	primary *sqlx.DB
	replica *sqlx.DB
}

func newStore(primary, replica *sqlx.DB) *store {
	if replica == nil {
		replica = primary
	}
	return &store{primary: primary, replica: replica}
}

// ---- upstream reads -------------------------------------------------------

type hostRow struct {
	ID                  uint       `db:"id"`
	Hostname            string     `db:"hostname"`
	ComputerName        string     `db:"computer_name"`
	OSVersion           string     `db:"os_version"`
	DistributedInterval int        `db:"distributed_interval"`
	ConfigTLSRefresh    int        `db:"config_tls_refresh"`
	HasOrbit            bool       `db:"has_orbit"`
	ScriptsEnabled      *bool      `db:"scripts_enabled"`
	SeenTime            *time.Time `db:"seen_time"`
}

func (h hostRow) displayName() string {
	if h.ComputerName != "" {
		return h.ComputerName
	}
	return h.Hostname
}

// online mirrors fleet.Host.Status: seen within the longer of the two check-in
// intervals plus Fleet's online buffer.
func (h hostRow) online(now time.Time) bool {
	if h.SeenTime == nil {
		return false
	}
	interval := max(h.DistributedInterval, h.ConfigTLSRefresh)
	window := time.Duration(interval)*time.Second + fleet.OnlineIntervalBuffer*time.Second
	return now.Sub(*h.SeenTime) <= window
}

// windowsHosts lists Windows hosts with what the module needs to decide whether
// an action can run. fleetd is detected by its host_orbit_info row, which orbit
// fills in on every check-in; the orbit node key is a credential and is not read.
func (s *store) windowsHosts(ctx context.Context) ([]hostRow, error) {
	var rows []hostRow
	err := sqlx.SelectContext(ctx, s.replica, &rows, `
		SELECT h.id, h.hostname, h.computer_name, h.os_version,
		       IFNULL(h.distributed_interval, 0) AS distributed_interval,
		       IFNULL(h.config_tls_refresh, 0) AS config_tls_refresh,
		       (hoi.host_id IS NOT NULL) AS has_orbit,
		       hoi.scripts_enabled, hst.seen_time
		FROM hosts h
		LEFT JOIN host_orbit_info hoi ON hoi.host_id = h.id
		LEFT JOIN host_seen_times hst ON hst.host_id = h.id
		WHERE h.platform = 'windows'
		ORDER BY h.hostname, h.id`)
	return rows, err
}

// labelMembers maps label name to member host IDs, for the given names.
func (s *store) labelMembers(ctx context.Context, names []string) (map[string][]uint, error) {
	out := map[string][]uint{}
	if len(names) == 0 {
		return out, nil
	}
	q, args, err := sqlx.In(`
		SELECT l.name, lm.host_id
		FROM labels l JOIN label_membership lm ON lm.label_id = l.id
		WHERE l.name IN (?)`, names)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Name   string `db:"name"`
		HostID uint   `db:"host_id"`
	}
	if err := sqlx.SelectContext(ctx, s.replica, &rows, q, args...); err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Name] = append(out[r.Name], r.HostID)
	}
	return out, nil
}

// existingLabels returns which of the given label names exist.
func (s *store) existingLabels(ctx context.Context, names []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(names) == 0 {
		return out, nil
	}
	q, args, err := sqlx.In(`SELECT name FROM labels WHERE name IN (?)`, names)
	if err != nil {
		return nil, err
	}
	var found []string
	if err := sqlx.SelectContext(ctx, s.replica, &found, q, args...); err != nil {
		return nil, err
	}
	for _, n := range found {
		out[n] = true
	}
	return out, nil
}

type cveRow struct {
	HostID  uint   `db:"host_id"`
	Name    string `db:"name"`
	Version string `db:"version"`
	CVE     string `db:"cve"`
	Fixed   string `db:"fixed"`
}

// osVulns lists the CVEs Fleet matched to each host's operating system build.
func (s *store) osVulns(ctx context.Context) ([]cveRow, error) {
	var rows []cveRow
	err := sqlx.SelectContext(ctx, s.replica, &rows, `
		SELECT ho.host_id, os.name, os.version, ov.cve, IFNULL(ov.resolved_in_version, '') AS fixed
		FROM host_operating_system ho
		JOIN hosts h ON h.id = ho.host_id AND h.platform = 'windows'
		JOIN operating_systems os ON os.id = ho.os_id
		JOIN operating_system_vulnerabilities ov ON ov.operating_system_id = ho.os_id`)
	return rows, err
}

// softwareRows lists Windows hosts' software that either has CVEs or carries
// one of the given names (the allowlisted apps), with the CVE when there is one.
func (s *store) softwareRows(ctx context.Context, names []string) ([]cveRow, error) {
	if len(names) == 0 {
		names = []string{""}
	}
	q, args, err := sqlx.In(`
		SELECT hs.host_id, s.name, s.version, IFNULL(sc.cve, '') AS cve, IFNULL(sc.resolved_in_version, '') AS fixed
		FROM host_software hs
		JOIN hosts h ON h.id = hs.host_id AND h.platform = 'windows'
		JOIN software s ON s.id = hs.software_id
		LEFT JOIN software_cve sc ON sc.software_id = s.id
		WHERE sc.cve IS NOT NULL OR s.name IN (?)`, names)
	if err != nil {
		return nil, err
	}
	var rows []cveRow
	err = sqlx.SelectContext(ctx, s.replica, &rows, q, args...)
	return rows, err
}

// Lockdown health: with free-form scripts refused, both should stay zero.
type lockdownCounts struct {
	SavedScripts       int `json:"saved_scripts" db:"saved_scripts"`
	PolicyScripts      int `json:"policies_with_scripts" db:"policy_scripts"`
	SoftwareInstallers int `json:"software_installers" db:"software_installers"`
}

func (s *store) lockdownCounts(ctx context.Context) (lockdownCounts, error) {
	var c lockdownCounts
	err := sqlx.GetContext(ctx, s.replica, &c, `
		SELECT (SELECT COUNT(*) FROM scripts) AS saved_scripts,
		       (SELECT COUNT(*) FROM policies WHERE script_id IS NOT NULL) AS policy_scripts,
		       (SELECT COUNT(*) FROM software_installers) AS software_installers`)
	return c, err
}

// ---- own tables ----------------------------------------------------------

const (
	SourceManual   = "manual"
	SourceSchedule = "schedule"

	RunQueued    = "queued"
	RunDone      = "done"
	RunFailed    = "failed"
	RunConflict  = "conflict"
	RunCancelled = "cancelled"
)

func (s *store) insertRequest(ctx context.Context, userID *uint, email, source string, action Action, params any) (uint, error) {
	b, err := json.Marshal(params)
	if err != nil {
		return 0, err
	}
	res, err := s.primary.ExecContext(ctx, `
		INSERT INTO ledo_patch_requests (user_id, user_email, source, action, params) VALUES (?, ?, ?, ?, ?)`,
		userID, email, source, string(action), b)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	return uint(id), err //nolint:gosec // auto-increment id
}

func (s *store) insertRun(ctx context.Context, requestID, hostID uint, action Action, executionID, scriptSHA string) error {
	_, err := s.primary.ExecContext(ctx, `
		INSERT INTO ledo_patch_runs (request_id, host_id, action, execution_id, script_sha256) VALUES (?, ?, ?, ?, ?)`,
		requestID, hostID, string(action), executionID, scriptSHA)
	return err
}

type runRow struct {
	ID          uint   `db:"id"`
	RequestID   uint   `db:"request_id"`
	HostID      uint   `db:"host_id"`
	Action      string `db:"action"`
	ExecutionID string `db:"execution_id"`
}

func (s *store) queuedRuns(ctx context.Context, limit int) ([]runRow, error) {
	var rows []runRow
	err := sqlx.SelectContext(ctx, s.primary, &rows, `
		SELECT id, request_id, host_id, action, execution_id FROM ledo_patch_runs
		WHERE status = ? ORDER BY id LIMIT ?`, RunQueued, limit)
	return rows, err
}

func (s *store) finishRun(ctx context.Context, id uint, status string, exitCode *int64, result any) error {
	var b []byte
	if result != nil {
		var err error
		if b, err = json.Marshal(result); err != nil {
			return err
		}
	}
	_, err := s.primary.ExecContext(ctx, `
		UPDATE ledo_patch_runs SET status = ?, exit_code = ?, result = ? WHERE id = ? AND status = ?`,
		status, exitCode, nullJSON(b), id, RunQueued)
	return err
}

func nullJSON(b []byte) any {
	if b == nil {
		return nil
	}
	return b
}

// runSummary is, per host, the newest run of an action and whether one is
// still waiting for the host.
type runSummary struct {
	HostID    uint      `db:"host_id"`
	LastAt    time.Time `db:"last_at"`
	HasQueued bool      `db:"has_queued"`
}

func (s *store) runSummaries(ctx context.Context, action Action) (map[uint]runSummary, error) {
	var rows []runSummary
	if err := sqlx.SelectContext(ctx, s.primary, &rows, `
		SELECT host_id, MAX(created_at) AS last_at, MAX(status = ?) AS has_queued
		FROM ledo_patch_runs WHERE action = ? GROUP BY host_id`, RunQueued, string(action)); err != nil {
		return nil, err
	}
	out := make(map[uint]runSummary, len(rows))
	for _, r := range rows {
		out[r.HostID] = r
	}
	return out, nil
}

// queuedActions maps host ID to the actions still waiting for it.
func (s *store) queuedActions(ctx context.Context) (map[uint][]string, error) {
	var rows []struct {
		HostID uint   `db:"host_id"`
		Action string `db:"action"`
	}
	if err := sqlx.SelectContext(ctx, s.replica, &rows, `
		SELECT DISTINCT host_id, action FROM ledo_patch_runs WHERE status = ?`, RunQueued); err != nil {
		return nil, err
	}
	out := map[uint][]string{}
	for _, r := range rows {
		out[r.HostID] = append(out[r.HostID], r.Action)
	}
	return out, nil
}

// jsonCol is a JSON column that may be NULL. NULL scans to an empty value and
// marshals as null; anything else passes through unchanged.
type jsonCol []byte

func (j *jsonCol) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*j = nil
	case []byte:
		*j = append((*j)[:0], v...)
	case string:
		*j = jsonCol(v)
	default:
		return fmt.Errorf("json column: unsupported type %T", src)
	}
	return nil
}

func (j jsonCol) MarshalJSON() ([]byte, error) {
	if len(j) == 0 {
		return []byte("null"), nil
	}
	return []byte(j), nil
}

type hostState struct {
	HostID     uint       `db:"host_id"`
	Report     jsonCol    `db:"report"`
	ReportedAt *time.Time `db:"reported_at"`
	PolicyHash string     `db:"policy_hash"`
	QueuedHash string     `db:"queued_hash"`
	Conflict   bool       `db:"conflict"`
	AppSkips   jsonCol    `db:"app_skips"`
}

func (h hostState) skips() map[string]time.Time {
	m := map[string]time.Time{}
	if len(h.AppSkips) > 0 {
		_ = json.Unmarshal([]byte(h.AppSkips), &m)
	}
	return m
}

func (s *store) hostStates(ctx context.Context) (map[uint]hostState, error) {
	var rows []hostState
	if err := sqlx.SelectContext(ctx, s.primary, &rows, `
		SELECT host_id, report, reported_at, policy_hash, queued_hash, conflict, app_skips FROM ledo_patch_host_state`); err != nil {
		return nil, err
	}
	out := make(map[uint]hostState, len(rows))
	for _, r := range rows {
		out[r.HostID] = r
	}
	return out, nil
}

func (s *store) hostState(ctx context.Context, hostID uint) (hostState, error) {
	var h hostState
	err := sqlx.GetContext(ctx, s.primary, &h, `
		SELECT host_id, report, reported_at, policy_hash, queued_hash, conflict, app_skips FROM ledo_patch_host_state WHERE host_id = ?`, hostID)
	if errors.Is(err, sql.ErrNoRows) {
		return hostState{HostID: hostID}, nil
	}
	return h, err
}

// saveReport records the state a host reported. policyHash is only replaced
// when the report comes from a successful apply-policy or remove-policy.
func (s *store) saveReport(ctx context.Context, hostID uint, report *Report, at time.Time, policyHash *string, conflict *bool) error {
	b, err := json.Marshal(report)
	if err != nil {
		return err
	}
	_, err = s.primary.ExecContext(ctx, `
		INSERT INTO ledo_patch_host_state (host_id, report, reported_at, policy_hash, conflict)
		VALUES (?, ?, ?, IFNULL(?, ''), IFNULL(?, 0))
		ON DUPLICATE KEY UPDATE report = VALUES(report), reported_at = VALUES(reported_at),
		  policy_hash = IF(? IS NULL, policy_hash, VALUES(policy_hash)),
		  conflict = IF(? IS NULL, conflict, VALUES(conflict))`,
		hostID, b, at, policyHash, conflict, policyHash, conflict)
	return err
}

// setQueuedHash records the policy hash last queued for a host, so a policy
// that fails is retried daily rather than on every pass.
func (s *store) setQueuedHash(ctx context.Context, hostID uint, hash string) error {
	_, err := s.primary.ExecContext(ctx, `
		INSERT INTO ledo_patch_host_state (host_id, queued_hash) VALUES (?, ?)
		ON DUPLICATE KEY UPDATE queued_hash = VALUES(queued_hash)`, hostID, hash)
	return err
}

func (s *store) saveAppSkips(ctx context.Context, hostID uint, skips map[string]time.Time) error {
	b, err := json.Marshal(skips)
	if err != nil {
		return err
	}
	_, err = s.primary.ExecContext(ctx, `
		INSERT INTO ledo_patch_host_state (host_id, app_skips) VALUES (?, ?)
		ON DUPLICATE KEY UPDATE app_skips = VALUES(app_skips)`, hostID, b)
	return err
}

// RunView is one run as the history shows it.
type RunView struct {
	ID          uint      `json:"id" db:"id"`
	RequestID   uint      `json:"request_id" db:"request_id"`
	HostID      uint      `json:"host_id" db:"host_id"`
	Hostname    string    `json:"hostname" db:"hostname"`
	Action      string    `json:"action" db:"action"`
	Status      string    `json:"status" db:"status"`
	ExitCode    *int64    `json:"exit_code" db:"exit_code"`
	Result      jsonCol   `json:"result" db:"result"`
	Source      string    `json:"source" db:"source"`
	UserEmail   string    `json:"requested_by" db:"user_email"`
	Params      jsonCol   `json:"params" db:"params"`
	ScriptSHA   string    `json:"script_sha256" db:"script_sha256"`
	ExecutionID string    `json:"execution_id" db:"execution_id"`
	CreatedAt   time.Time `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time `json:"updated_at" db:"updated_at"`
}

func (s *store) listRuns(ctx context.Context, hostID uint, source string, since *time.Time, limit int) ([]RunView, error) {
	q := `
		SELECT r.id, r.request_id, r.host_id, IFNULL(NULLIF(h.computer_name, ''), IFNULL(h.hostname, '')) AS hostname,
		       r.action, r.status, r.exit_code, r.result, q.source, q.user_email, q.params,
		       r.script_sha256, r.execution_id, r.created_at, r.updated_at
		FROM ledo_patch_runs r
		JOIN ledo_patch_requests q ON q.id = r.request_id
		LEFT JOIN hosts h ON h.id = r.host_id
		WHERE (? = 0 OR r.host_id = ?) AND (? = '' OR q.source = ?) AND (? IS NULL OR r.created_at >= ?)
		ORDER BY r.id DESC LIMIT ?`
	var rows []RunView
	err := sqlx.SelectContext(ctx, s.replica, &rows, q, hostID, hostID, source, source, since, since, limit)
	return rows, err
}
