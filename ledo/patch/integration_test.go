package patch

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/ledo/patch/migrations"
	"github.com/fleetdm/fleet/v4/server/authz"
	authz_ctx "github.com/fleetdm/fleet/v4/server/contexts/authz"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/datastore/mysql"
	"github.com/fleetdm/fleet/v4/server/datastore/mysql/mysqltest"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/ptr"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The integration test runs against Fleet's MySQL test database (start it
// with `docker compose up -d mysql_test`, then MYSQL_TEST=1). It drives the
// whole loop through Fleet's real datastore: queue through the module, see the
// script in Fleet's own queue, post the agent's result the way orbit's
// endpoint stores it, and collect.

type itEnv struct {
	t    *testing.T
	ds   *mysql.Datastore
	m    *Module
	svc  *Service
	ctx  context.Context
	now  time.Time
	cfg  string
	user map[string]*fleet.User
	logs *lockedBuffer
}

// lockedBuffer collects the module's JSON log lines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// auditLines returns the audit lines for one event, oldest first.
func (e *itEnv) auditLines(event string) []map[string]any {
	e.logs.mu.Lock()
	defer e.logs.mu.Unlock()
	var out []map[string]any
	for _, line := range bytes.Split(e.logs.buf.Bytes(), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var m map[string]any
		require.NoError(e.t, json.Unmarshal(line, &m), string(line))
		if m["audit"] == true && m["event"] == event {
			out = append(out, m)
		}
	}
	return out
}

func newITEnv(t *testing.T) *itEnv {
	if _, ok := os.LookupEnv("MYSQL_TEST"); !ok {
		t.Skip("MYSQL_TEST not set")
	}
	ds, conns := mysqltest.CreateNamedMySQLDSWithConns(t, strings.ReplaceAll(t.Name(), "/", "_"))
	ctx := context.Background()

	cfgPath := filepath.Join(t.TempDir(), "patch-policy.yaml")
	b, err := os.ReadFile("testdata/patch-policy.yaml")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(cfgPath, b, 0o600))

	logs := &lockedBuffer{}
	m := New(ctx, Deps{DS: ds, DB: conns, ConfigPath: cfgPath, VulnDBPath: writeFeeds(t), Logger: slog.New(slog.NewJSONHandler(logs, nil))})
	require.NoError(t, m.svc.initErr)
	// Migrations are idempotent and live in their own status table.
	require.NoError(t, migrations.Up(ctx, conns.Primary.DB))

	e := &itEnv{t: t, ds: ds, m: m, svc: m.svc, ctx: ctx, now: time.Now().UTC().Truncate(time.Second), cfg: cfgPath, user: map[string]*fleet.User{}, logs: logs}
	e.svc.now = func() time.Time { return e.now }
	for role, email := range map[string]string{
		fleet.RoleAdmin:      "admin@example.com",
		fleet.RoleMaintainer: "maint@example.com",
		fleet.RoleObserver:   "it.operator@example.com", // operator in the example config
	} {
		u, err := ds.NewUser(ctx, &fleet.User{Name: role, Email: email, GlobalRole: ptr.String(role), Password: []byte("x")})
		require.NoError(t, err)
		e.user[role] = u
	}
	return e
}

func (e *itEnv) as(role string) context.Context {
	ctx := authz_ctx.NewContext(e.ctx, &authz_ctx.AuthorizationContext{})
	return viewer.NewContext(ctx, viewer.Viewer{User: e.user[role]})
}

func (e *itEnv) host(name string, scripts *bool, labels ...string) *fleet.Host {
	h, err := e.ds.NewHost(e.ctx, &fleet.Host{
		Hostname: name, ComputerName: name, Platform: "windows", OSVersion: "Windows 11 Pro 26H2 10.0.26300.9974",
		OsqueryHostID: ptr.String(name), NodeKey: ptr.String(name), UUID: name, OrbitNodeKey: ptr.String("orbit-" + name),
		DetailUpdatedAt: e.now, LabelUpdatedAt: e.now, PolicyUpdatedAt: e.now, SeenTime: e.now,
		DistributedInterval: 10, ConfigTLSRefresh: 30,
	})
	require.NoError(e.t, err)
	se := sql.NullBool{}
	if scripts != nil {
		se = sql.NullBool{Bool: *scripts, Valid: true}
	}
	require.NoError(e.t, e.ds.SetOrUpdateHostOrbitInfo(e.ctx, h.ID, "1.64.0", sql.NullString{}, se))
	require.NoError(e.t, e.ds.MarkHostsSeen(e.ctx, []uint{h.ID}, e.now))
	for _, l := range labels {
		ids, err := e.ds.LabelIDsByName(e.ctx, []string{l}, fleet.TeamFilter{User: e.user[fleet.RoleAdmin]})
		require.NoError(e.t, err)
		id, ok := ids[l]
		if !ok {
			lbl, err := e.ds.NewLabel(e.ctx, &fleet.Label{Name: l, Query: "", LabelType: fleet.LabelTypeRegular, LabelMembershipType: fleet.LabelMembershipTypeManual})
			require.NoError(e.t, err)
			id = lbl.ID
		}
		require.NoError(e.t, e.ds.AddLabelsToHost(e.ctx, h.ID, []uint{id}))
	}
	return h
}

// agentResult stores a result the way orbit's /scripts/result endpoint does.
func (e *itEnv) agentResult(hostID uint, execID string, exit int, output string) {
	_, _, err := e.ds.SetHostScriptExecutionResult(e.ctx, &fleet.HostScriptResultPayload{
		HostID: hostID, ExecutionID: execID, Output: output, ExitCode: exit, Runtime: 3,
	}, nil)
	require.NoError(e.t, err)
}

func (e *itEnv) runStatus(execID string) (status string, result string) {
	row := e.svc.st.primary.QueryRowContext(e.ctx, `SELECT status, IFNULL(result, '') FROM ledo_patch_runs WHERE execution_id = ?`, execID)
	require.NoError(e.t, row.Scan(&status, &result))
	return status, result
}

func hostStatus(t *testing.T, st *Status, id uint) HostStatus {
	for _, h := range st.Hosts {
		if h.ID == id {
			return h
		}
	}
	t.Fatalf("host %d not in status", id)
	return HostStatus{}
}

func TestIntegrationManualActionsAndResults(t *testing.T) {
	e := newITEnv(t)
	pilot := e.host("pc-pilot", ptr.Bool(true), "Patch ring: pilot")
	off := e.host("pc-scripts-off", ptr.Bool(false), "Patch ring: pilot")
	noRing := e.host("pc-no-ring", ptr.Bool(true))
	server := e.host("srv-web", ptr.Bool(true), "Windows servers", "Patch ring: broad")

	// Permissions: a plain maintainer may look but not act; the operator acts.
	_, err := e.svc.QueueAction(e.as(fleet.RoleMaintainer), ActionRequest{Action: ActionWindowsUpdate, HostIDs: []uint{pilot.ID}})
	require.Error(t, err)
	denied := e.auditLines("denied")
	require.Len(t, denied, 1)
	assert.Equal(t, "maint@example.com", denied[0]["user_email"])
	assert.Equal(t, string(ActionWindowsUpdate), denied[0]["action"])
	_, err = e.svc.Status(e.as(fleet.RoleMaintainer))
	require.NoError(t, err)

	// apply-policy: queued only where it can run.
	resp, err := e.svc.QueueAction(e.as(fleet.RoleAdmin), ActionRequest{Action: ActionApplyPolicy, HostIDs: []uint{pilot.ID, off.ID, noRing.ID, 999999}})
	require.NoError(t, err)
	require.Len(t, resp.Queued, 1, "skipped: %+v", resp.Skipped)
	assert.Equal(t, pilot.ID, resp.Queued[0].HostID)
	reasons := map[uint]string{}
	for _, s := range resp.Skipped {
		reasons[s.HostID] = s.Reason
	}
	assert.Contains(t, reasons[off.ID], "scripts are off")
	assert.Contains(t, reasons[noRing.ID], "not in an update ring")
	assert.Contains(t, reasons[999999], "not a Windows host")
	execID := resp.Queued[0].ExecutionID

	// It is in Fleet's own queue, attributed to the admin, with our script.
	pending, err := e.ds.ListPendingHostScriptExecutions(e.ctx, pilot.ID)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	hsr, err := e.ds.GetHostScriptExecutionResult(e.ctx, execID)
	require.NoError(t, err)
	assert.Contains(t, hsr.ScriptContents, "apply-policy")
	assert.Contains(t, hsr.ScriptContents, `"k":"wu"`)
	require.NotNil(t, hsr.UserID)
	assert.Equal(t, e.user[fleet.RoleAdmin].ID, *hsr.UserID)

	// A second request while it waits is skipped, not stacked.
	again, err := e.svc.QueueAction(e.as(fleet.RoleAdmin), ActionRequest{Action: ActionApplyPolicy, HostIDs: []uint{pilot.ID}})
	require.NoError(t, err)
	require.Len(t, again.Skipped, 1)
	assert.Contains(t, again.Skipped[0].Reason, "already waiting")

	// Nothing is collected before the agent answers.
	require.NoError(t, e.svc.Collect(e.ctx))
	st, _ := e.runStatus(execID)
	assert.Equal(t, RunQueued, st)

	// The agent reports success with the policy hash.
	cfg := e.svc.config().Config
	ring, _ := cfg.Ring("pilot")
	hash := PolicyHash(DesiredPolicy(cfg, ring))
	e.agentResult(pilot.ID, execID, 0, fmt.Sprintf("noise\r\n%s{\"action\":\"apply-policy\",\"ok\":true,\"changed\":21,\"policy_hash\":%q,\"os\":{\"build\":26300,\"ubr\":9974},\"pending_reboot\":false,\"winget\":true}\r\n", ResultPrefix, hash))
	require.NoError(t, e.svc.Collect(e.ctx))
	st, res := e.runStatus(execID)
	assert.Equal(t, RunDone, st)
	assert.Contains(t, res, `"changed": 21`)

	// Both the request and its outcome are in the audit lines, with who
	// asked, the exact script's hash, and what changed.
	reqs := e.auditLines("request")
	require.Len(t, reqs, 1, "skipped-only requests write no audit line")
	assert.Equal(t, "ledo-patch", reqs[0]["component"])
	assert.Equal(t, SourceManual, reqs[0]["source"])
	assert.Equal(t, "admin@example.com", reqs[0]["user_email"])
	assert.Equal(t, string(ActionApplyPolicy), reqs[0]["action"])
	assert.EqualValues(t, 3, reqs[0]["skipped"])
	q := reqs[0]["queued"].([]any)
	require.Len(t, q, 1)
	qh := q[0].(map[string]any)
	assert.EqualValues(t, pilot.ID, qh["host_id"])
	assert.Equal(t, execID, qh["execution_id"])
	assert.Len(t, qh["script_sha256"], 64)
	assert.NotContains(t, e.logs.buf.String(), "HKLM", "script bodies stay out of the log")
	done := e.auditLines("run")
	require.Len(t, done, 1)
	assert.Equal(t, execID, done[0]["execution_id"])
	assert.Equal(t, RunDone, done[0]["status"])
	assert.EqualValues(t, 0, done[0]["exit_code"])
	assert.Equal(t, reqs[0]["request_id"], done[0]["request_id"])
	result := done[0]["result"].(map[string]any)
	assert.EqualValues(t, 21, result["changed"])
	assert.Equal(t, hash, result["policy_hash"])

	status, err := e.svc.Status(e.as(fleet.RoleObserver))
	require.NoError(t, err)
	hp := hostStatus(t, status, pilot.ID)
	assert.Equal(t, "pilot", hp.Ring)
	assert.Equal(t, "current", hp.Policy)
	require.NotNil(t, hp.Report)
	assert.Equal(t, 9974, hp.Report.OS.UBR)
	assert.Equal(t, "none", hostStatus(t, status, noRing.ID).Policy)
	hs := hostStatus(t, status, server.ID)
	assert.Equal(t, "server", hs.Ring, "first ring in config order wins")
	assert.Equal(t, []string{"broad"}, hs.OtherRings)
	assert.Equal(t, "not_applied", hs.Policy)
	assert.Zero(t, status.Lockdown.SavedScripts)
	assert.Zero(t, status.Lockdown.PolicyScripts)
	for _, r := range status.Rings {
		assert.True(t, r.LabelExists, r.Name)
	}

	// A conflict is recorded as such and shown.
	resp, err = e.svc.QueueAction(e.as(fleet.RoleObserver), ActionRequest{Action: ActionApplyPolicy, HostIDs: []uint{server.ID}})
	require.NoError(t, err, "operators may act")
	require.Len(t, resp.Queued, 1)
	e.agentResult(server.ID, resp.Queued[0].ExecutionID, 3, ResultPrefix+`{"action":"apply-policy","ok":false,"conflicts":"WUServer is set: this PC gets updates from WSUS","os":{"build":17763,"ubr":9376}}`)
	require.NoError(t, e.svc.Collect(e.ctx))
	st, _ = e.runStatus(resp.Queued[0].ExecutionID)
	assert.Equal(t, RunConflict, st)
	status, err = e.svc.Status(e.as(fleet.RoleAdmin))
	require.NoError(t, err)
	assert.Equal(t, "conflict", hostStatus(t, status, server.ID).Policy)

	// winget is not run on the server ring.
	resp, err = e.svc.QueueAction(e.as(fleet.RoleAdmin), ActionRequest{Action: ActionWinget, HostIDs: []uint{server.ID}})
	require.NoError(t, err)
	require.Len(t, resp.Skipped, 1)
	assert.Contains(t, resp.Skipped[0].Reason, "apps are not updated")
	// An app off the allowlist is refused outright.
	_, err = e.svc.QueueAction(e.as(fleet.RoleAdmin), ActionRequest{Action: ActionWinget, HostIDs: []uint{pilot.ID}, Apps: []string{"Evil.App"}})
	require.Error(t, err)

	// windows-update-now that times out comes back as failed with a reason.
	resp, err = e.svc.QueueAction(e.as(fleet.RoleAdmin), ActionRequest{Action: ActionWindowsUpdate, HostIDs: []uint{pilot.ID}, Reboot: RebootNow})
	require.NoError(t, err)
	require.Len(t, resp.Queued, 1)
	e.agentResult(pilot.ID, resp.Queued[0].ExecutionID, fleet.ExitCodeScriptTimeout, "Searching...")
	require.NoError(t, e.svc.Collect(e.ctx))
	st, res = e.runStatus(resp.Queued[0].ExecutionID)
	assert.Equal(t, RunFailed, st)
	assert.Contains(t, res, "timed out")
	done = e.auditLines("run")
	last := done[len(done)-1]
	assert.Equal(t, RunFailed, last["status"])
	assert.Contains(t, last["result"].(map[string]any)["error"], "timed out")

	// History lists all of it, newest first, with who asked.
	runs, err := e.svc.Runs(e.as(fleet.RoleMaintainer), RunsFilter{Source: SourceManual})
	require.NoError(t, err)
	require.Len(t, runs, 3)
	// The export filter: since a date, and refusing a malformed one.
	all, err := e.svc.Runs(e.as(fleet.RoleMaintainer), RunsFilter{Since: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)})
	require.NoError(t, err)
	assert.Len(t, all, 3)
	none, err := e.svc.Runs(e.as(fleet.RoleMaintainer), RunsFilter{Since: time.Now().UTC().AddDate(0, 0, 2).Format("2006-01-02")})
	require.NoError(t, err)
	assert.Empty(t, none)
	_, err = e.svc.Runs(e.as(fleet.RoleMaintainer), RunsFilter{Since: "last month"})
	require.Error(t, err)
	assert.Equal(t, string(ActionWindowsUpdate), runs[0].Action)
	assert.Equal(t, "admin@example.com", runs[0].UserEmail)
	assert.Len(t, runs[0].ScriptSHA, 64)

	// Config preview is readable and matches what was queued.
	cv, err := e.svc.Config(e.as(fleet.RoleMaintainer))
	require.NoError(t, err)
	require.Len(t, cv.Preview, 3)
	assert.Equal(t, hash, cv.Preview[1].Hash)
}

func TestIntegrationSchedule(t *testing.T) {
	e := newITEnv(t)
	pilot := e.host("pc-pilot", ptr.Bool(true), "Patch ring: pilot")
	server := e.host("srv-web", ptr.Bool(true), "Windows servers")
	e.host("pc-unknown-scripts", nil, "Patch ring: pilot") // agent has not reported: never scheduled

	count := func(hostID uint, action Action) int {
		var n int
		require.NoError(t, e.svc.st.primary.GetContext(e.ctx, &n, `SELECT COUNT(*) FROM ledo_patch_runs WHERE host_id = ? AND action = ?`, hostID, string(action)))
		return n
	}

	// First pass: policy everywhere in a ring, apps only on deadline rings.
	require.NoError(t, e.svc.Schedule(e.ctx))
	assert.Equal(t, 1, count(pilot.ID, ActionApplyPolicy))
	assert.Equal(t, 1, count(pilot.ID, ActionWinget))
	assert.Equal(t, 1, count(server.ID, ActionApplyPolicy))
	assert.Equal(t, 0, count(server.ID, ActionWinget))

	// One audit line per scheduled request, with no user.
	byAction := map[string]map[string]any{}
	for _, l := range e.auditLines("request") {
		byAction[l["action"].(string)] = l
	}
	require.Len(t, byAction, 2)
	assert.Equal(t, SourceSchedule, byAction[string(ActionApplyPolicy)]["source"])
	assert.Nil(t, byAction[string(ActionApplyPolicy)]["user_email"])
	assert.Len(t, byAction[string(ActionApplyPolicy)]["queued"], 2)
	assert.Len(t, byAction[string(ActionWinget)]["queued"], 1)

	// Scheduled runs are internal: no user, out of the activity feed.
	var execID string
	require.NoError(t, e.svc.st.primary.GetContext(e.ctx, &execID, `SELECT execution_id FROM ledo_patch_runs WHERE host_id = ? AND action = 'winget-upgrade'`, pilot.ID))
	hsr, err := e.ds.GetHostScriptExecutionResult(e.ctx, execID)
	require.NoError(t, err)
	assert.Nil(t, hsr.UserID)

	// Calling again within the hour does nothing.
	require.NoError(t, e.svc.Schedule(e.ctx))
	assert.Equal(t, 1, count(pilot.ID, ActionApplyPolicy))

	// Fleet runs one activity per host at a time, in queue order, so the agent
	// answers the policy run (queued first) before it gets the app sweep.
	cfg := e.svc.config().Config
	ring, _ := cfg.Ring("pilot")
	policyOK := fmt.Sprintf(`%s{"action":"apply-policy","ok":true,"policy_hash":%q,"os":{"build":26300,"ubr":9974}}`, ResultPrefix, PolicyHash(DesiredPolicy(cfg, ring)))
	latest := func(action Action) string {
		var id string
		require.NoError(t, e.svc.st.primary.GetContext(e.ctx, &id, `SELECT execution_id FROM ledo_patch_runs WHERE host_id = ? AND action = ? ORDER BY id DESC LIMIT 1`, pilot.ID, string(action)))
		return id
	}
	scriptOf := func(execID string) string {
		res, err := e.ds.GetHostScriptExecutionResult(e.ctx, execID)
		require.NoError(t, err)
		return res.ScriptContents
	}
	answerPolicyThenApps := func(apps string) {
		e.agentResult(pilot.ID, latest(ActionApplyPolicy), 0, policyOK)
		require.NoError(t, e.svc.Collect(e.ctx))
		e.agentResult(pilot.ID, latest(ActionWinget), 0, ResultPrefix+`{"action":"winget-upgrade","ok":true,"apps":`+apps+`}`)
		require.NoError(t, e.svc.Collect(e.ctx))
	}

	// Chrome was running: skipped, and the first skip is remembered.
	answerPolicyThenApps(`[{"id":"Google.Chrome","status":"skipped_running","detail":"chrome"},{"id":"7zip.7zip","status":"upgraded","version":"25.01"}]`)
	st, _ := e.runStatus(execID)
	assert.Equal(t, RunDone, st)
	state, err := e.svc.st.hostState(e.ctx, pilot.ID)
	require.NoError(t, err)
	skips := state.skips()
	require.Contains(t, skips, "google.chrome")
	assert.NotContains(t, skips, "7zip.7zip")
	assert.Equal(t, PolicyHash(DesiredPolicy(cfg, ring)), state.PolicyHash)

	// Next day: the daily policy check and app sweep come round again, and
	// Chrome is not forced yet (force_after_days is 3).
	e.now = e.now.Add(21 * time.Hour)
	require.NoError(t, e.svc.Schedule(e.ctx))
	assert.Equal(t, 2, count(pilot.ID, ActionApplyPolicy))
	assert.Equal(t, 2, count(pilot.ID, ActionWinget))
	assert.Contains(t, scriptOf(latest(ActionWinget)), `"id":"Google.Chrome","signer":"Google LLC","processes":["chrome"],"force":false`)

	// Still skipped; three days after the first skip the sweep forces Chrome.
	answerPolicyThenApps(`[{"id":"Google.Chrome","status":"skipped_running"}]`)
	e.now = e.now.Add(3 * 24 * time.Hour)
	require.NoError(t, e.svc.Schedule(e.ctx))
	assert.Contains(t, scriptOf(latest(ActionWinget)), `"id":"Google.Chrome","signer":"Google LLC","processes":["chrome"],"force":true`)

	// Upgraded: the skip record is cleared.
	answerPolicyThenApps(`[{"id":"Google.Chrome","status":"upgraded","version":"159.0.1"}]`)
	state, err = e.svc.st.hostState(e.ctx, pilot.ID)
	require.NoError(t, err)
	assert.NotContains(t, state.skips(), "google.chrome")

	// A config change (new active hours) re-queues the policy on the next pass
	// without waiting for the daily check.
	before := count(pilot.ID, ActionApplyPolicy)
	b, err := os.ReadFile(e.cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(e.cfg, []byte(strings.Replace(string(b), "end: 19", "end: 18", 1)), 0o600))
	future := time.Now().Add(time.Minute)
	require.NoError(t, os.Chtimes(e.cfg, future, future)) // make sure the change is seen
	e.now = e.now.Add(time.Hour)
	require.NoError(t, e.svc.Schedule(e.ctx))
	assert.Equal(t, before+1, count(pilot.ID, ActionApplyPolicy))
	assert.Contains(t, scriptOf(latest(ActionApplyPolicy)), `"n":"ActiveHoursEnd","t":"d","d":"18"`)

	// Deleted from Fleet's queue (e.g. cancelled): the run is closed as cancelled.
	lastPolicy := latest(ActionApplyPolicy)
	mysqltest.ExecAdhocSQL(t, e.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(e.ctx, `DELETE FROM upcoming_activities WHERE execution_id = ?`, lastPolicy)
		if err != nil {
			return err
		}
		_, err = q.ExecContext(e.ctx, `DELETE FROM host_script_results WHERE execution_id = ?`, lastPolicy)
		return err
	})
	require.NoError(t, e.svc.Collect(e.ctx))
	st, _ = e.runStatus(lastPolicy)
	assert.Equal(t, RunCancelled, st)
}

func TestIntegrationUnauthenticatedAndMe(t *testing.T) {
	e := newITEnv(t)
	me, err := e.svc.Me(e.as(fleet.RoleMaintainer))
	require.NoError(t, err)
	assert.True(t, me.CanRead)
	assert.False(t, me.CanPatch)
	assert.True(t, me.Configured)
	me, err = e.svc.Me(e.as(fleet.RoleObserver))
	require.NoError(t, err)
	assert.True(t, me.CanPatch, "observer listed as operator")

	ctx := authz_ctx.NewContext(e.ctx, &authz_ctx.AuthorizationContext{})
	_, err = e.svc.Status(ctx)
	var forbidden *authz.Forbidden
	assert.ErrorAs(t, err, &forbidden)
}
