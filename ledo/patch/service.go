package patch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
	platform_errors "github.com/fleetdm/fleet/v4/server/platform/errors"
)

const (
	// dailyEvery is how long after the last run a scheduled action is due
	// again. A little under a day, so the time of day drifts rather than
	// sticking to a moment the PC is always off.
	dailyEvery = 20 * time.Hour
	// schedulePass is how often the scheduler looks for due actions.
	schedulePass = time.Hour
	// maxHostsPerRequest bounds one manual request.
	maxHostsPerRequest = 500
	// maxFleetPending mirrors Fleet's own per-host queue limit.
	maxFleetPending = 1000
)

// Service is the patch module: the API behind the Updates page, and the jobs
// that schedule actions and collect their results.
type Service struct {
	ds     Datastore
	st     *store
	az     *authorizer
	feeds  *vulnFeeds
	logger *slog.Logger
	now    func() time.Time

	cfgPath string
	cfgMu   sync.Mutex
	cfgMod  time.Time
	cfgSize int64
	cfg     LoadedConfig

	schedMu   sync.Mutex
	lastSched time.Time

	// initErr is set when the module's own tables could not be prepared. The
	// lockdown still applies; the API reports the error and the jobs idle.
	initErr error
}

// ---- configuration --------------------------------------------------------

// config returns the current configuration, re-reading the file when it
// changes (a ConfigMap update swaps the file under the mount).
func (s *Service) config() LoadedConfig {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfgPath == "" {
		return LoadedConfig{Error: "no patch config: set LEDO_PATCH_CONFIG to the policy file"}
	}
	fi, err := os.Stat(s.cfgPath)
	if err != nil {
		s.cfg, s.cfgMod, s.cfgSize = LoadedConfig{Path: s.cfgPath, Error: err.Error()}, time.Time{}, 0
		return s.cfg
	}
	if fi.ModTime().Equal(s.cfgMod) && fi.Size() == s.cfgSize {
		return s.cfg
	}
	cfg, sum, err := LoadConfig(s.cfgPath)
	s.cfgMod, s.cfgSize = fi.ModTime(), fi.Size()
	s.cfg = LoadedConfig{Path: s.cfgPath, SHA256: sum}
	if err != nil {
		s.cfg.Error = err.Error()
		s.logger.Error("ledo patch: config rejected", "path", s.cfgPath, "err", err)
	} else {
		s.cfg.Config = cfg
		s.logger.Info("ledo patch: config loaded", "path", s.cfgPath, "sha256", sum)
	}
	return s.cfg
}

func operators(lc LoadedConfig) []string {
	if lc.Config == nil {
		return nil
	}
	return lc.Config.Operators
}

// rings assigns each host to the first ring (in config order) whose label it
// is in, and notes any further rings it also matches.
func (s *Service) rings(ctx context.Context, cfg *Config) (map[uint]Ring, map[uint][]string, error) {
	names := make([]string, 0, len(cfg.Rings))
	for _, r := range cfg.Rings {
		names = append(names, r.Label)
	}
	members, err := s.st.labelMembers(ctx, names)
	if err != nil {
		return nil, nil, err
	}
	assigned, extra := map[uint]Ring{}, map[uint][]string{}
	for _, r := range cfg.Rings {
		for _, id := range members[r.Label] {
			if _, ok := assigned[id]; ok {
				extra[id] = append(extra[id], r.Name)
				continue
			}
			assigned[id] = r
		}
	}
	return assigned, extra, nil
}

func (s *Service) unavailable() error {
	if s.initErr == nil {
		return nil
	}
	return fleet.NewUserMessageError(fmt.Errorf("the Updates module is not available: %w", s.initErr), http.StatusServiceUnavailable)
}

// ---- manual actions -------------------------------------------------------

// ActionRequest asks for one action on a set of hosts.
type ActionRequest struct {
	Action  Action   `json:"action"`
	HostIDs []uint   `json:"host_ids"`
	Reboot  string   `json:"reboot,omitempty"` // windows-update-now: "later" (default) or "now"
	Apps    []string `json:"apps,omitempty"`   // winget-upgrade: allowlisted IDs; empty means all
	Force   bool     `json:"force,omitempty"`  // winget-upgrade: go ahead even while the app runs
}

type QueuedHost struct {
	HostID      uint   `json:"host_id"`
	ExecutionID string `json:"execution_id"`
}

type SkippedHost struct {
	HostID uint   `json:"host_id"`
	Reason string `json:"reason"`
}

type ActionResponse struct {
	RequestID uint          `json:"request_id,omitempty"`
	Queued    []QueuedHost  `json:"queued"`
	Skipped   []SkippedHost `json:"skipped"`
}

// QueueAction runs a patch action on hosts, as the signed-in user.
func (s *Service) QueueAction(ctx context.Context, req ActionRequest) (*ActionResponse, error) {
	lc := s.config()
	user, err := s.az.authorize(ctx, permPatch, operators(lc))
	if err != nil {
		// A refused attempt at a privileged action is audited too.
		attrs := []any{"action", string(req.Action), "hosts", len(req.HostIDs)}
		if u := userFromContext(ctx); u != nil {
			attrs = append(attrs, "user_id", u.ID, "user_email", u.Email)
		}
		s.audit(ctx, "denied", attrs...)
		return nil, err
	}
	if err := s.unavailable(); err != nil {
		return nil, err
	}
	if !req.Action.Valid() {
		return nil, fleet.NewInvalidArgumentError("action", "unknown action")
	}
	ids := dedupe(req.HostIDs)
	if len(ids) == 0 || len(ids) > maxHostsPerRequest {
		return nil, fleet.NewInvalidArgumentError("host_ids", fmt.Sprintf("give 1 to %d hosts", maxHostsPerRequest))
	}

	cfg := lc.Config
	needsConfig := req.Action == ActionApplyPolicy || req.Action == ActionWinget
	if needsConfig && cfg == nil {
		return nil, fleet.NewInvalidArgumentError("action", "the patch config is not loaded: "+lc.Error)
	}

	var wingetApps []App
	switch req.Action {
	case ActionWindowsUpdate:
		if req.Reboot == "" {
			req.Reboot = RebootLater
		}
		if req.Reboot != RebootLater && req.Reboot != RebootNow {
			return nil, fleet.NewInvalidArgumentError("reboot", `must be "later" or "now"`)
		}
	case ActionWinget:
		if len(req.Apps) == 0 {
			wingetApps = cfg.Apps
		}
		for _, id := range req.Apps {
			a, ok := cfg.App(id)
			if !ok {
				return nil, fleet.NewInvalidArgumentError("apps", fmt.Sprintf("%q is not on the allowlist", id))
			}
			wingetApps = append(wingetApps, a)
		}
		if len(wingetApps) == 0 {
			return nil, fleet.NewInvalidArgumentError("apps", "the allowlist is empty")
		}
	}

	hosts, err := s.st.windowsHosts(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[uint]hostRow, len(hosts))
	for _, h := range hosts {
		byID[h.ID] = h
	}
	var ringOf map[uint]Ring
	if cfg != nil {
		if ringOf, _, err = s.rings(ctx, cfg); err != nil {
			return nil, err
		}
	}
	summaries, err := s.st.runSummaries(ctx, req.Action)
	if err != nil {
		return nil, err
	}

	resp := &ActionResponse{Queued: []QueuedHost{}, Skipped: []SkippedHost{}}
	var targets []uint
	for _, id := range ids {
		h, ok := byID[id]
		reason := ""
		ring, inRing := ringOf[id]
		switch {
		case !ok:
			reason = "not a Windows host"
		case !h.HasOrbit:
			reason = "no fleetd agent (plain osquery cannot run actions)"
		case h.ScriptsEnabled == nil:
			reason = "the agent has not reported whether scripts are on"
		case !*h.ScriptsEnabled:
			reason = "scripts are off in this host's agent"
		case req.Action == ActionApplyPolicy && !inRing:
			reason = "not in an update ring: add the host to a ring label first"
		case req.Action == ActionWinget && inRing && !ring.AppsEnabled():
			reason = fmt.Sprintf("apps are not updated in the %s ring", ring.Name)
		case summaries[id].HasQueued:
			reason = "this action is already waiting for the host"
		}
		if reason == "" {
			pending, err := s.ds.ListPendingHostScriptExecutions(ctx, id)
			if err != nil {
				return nil, err
			}
			if len(pending) >= maxFleetPending {
				reason = "the host's queue is full"
			}
		}
		if reason != "" {
			resp.Skipped = append(resp.Skipped, SkippedHost{HostID: id, Reason: reason})
			continue
		}
		targets = append(targets, id)
	}
	if len(targets) == 0 {
		return resp, nil
	}

	reqID, err := s.st.insertRequest(ctx, &user.ID, user.Email, SourceManual, req.Action, struct {
		ActionRequest
		Config string `json:"config_sha256,omitempty"`
	}{req, lc.SHA256})
	if err != nil {
		return nil, err
	}
	resp.RequestID = reqID

	queued := make([]auditHost, 0, len(targets))
	for _, id := range targets {
		params, hash := s.paramsFor(req, cfg, ringOf[id], wingetApps, hostState{})
		execID, sha, err := s.queue(ctx, reqID, id, req.Action, params, &user.ID)
		if execID != "" {
			queued = append(queued, auditHost{HostID: id, ExecutionID: execID, ScriptSHA256: sha})
		}
		if err != nil {
			s.logger.ErrorContext(ctx, "ledo patch: queue failed", "host_id", id, "action", req.Action, "err", err)
			resp.Skipped = append(resp.Skipped, SkippedHost{HostID: id, Reason: "could not queue: " + err.Error()})
			continue
		}
		if hash != "" {
			if err := s.st.setQueuedHash(ctx, id, hash); err != nil {
				s.logger.ErrorContext(ctx, "ledo patch: record queued hash", "host_id", id, "err", err)
			}
		}
		resp.Queued = append(resp.Queued, QueuedHost{HostID: id, ExecutionID: execID})
	}
	s.audit(ctx, "request",
		"request_id", reqID, "source", SourceManual, "user_id", user.ID, "user_email", user.Email,
		"action", string(req.Action), "reboot", string(req.Reboot), "apps", req.Apps, "force", req.Force,
		"config_sha256", lc.SHA256, "queued", queued, "skipped", len(resp.Skipped))
	return resp, nil
}

// paramsFor builds an action's parameters for one host. For apply-policy it
// also returns the policy hash.
func (s *Service) paramsFor(req ActionRequest, cfg *Config, ring Ring, apps []App, state hostState) (any, string) {
	switch req.Action {
	case ActionApplyPolicy:
		values := DesiredPolicy(cfg, ring)
		hash := PolicyHash(values)
		return ApplyPolicyParams{Action: ActionApplyPolicy, Hash: hash, Values: values}, hash
	case ActionRemovePolicy:
		return RemovePolicyParams{Action: ActionRemovePolicy}, ""
	case ActionWindowsUpdate:
		return WindowsUpdateParams{Action: ActionWindowsUpdate, Reboot: req.Reboot}, ""
	default: // ActionWinget
		skips := state.skips()
		out := WingetParams{Action: ActionWinget}
		for _, a := range apps {
			force := req.Force
			if since, ok := skips[strings.ToLower(a.ID)]; ok && a.ForceAfterDays > 0 &&
				s.now().Sub(since) >= time.Duration(a.ForceAfterDays)*24*time.Hour {
				force = true
			}
			procs := a.Processes
			if procs == nil {
				procs = []string{}
			}
			out.Apps = append(out.Apps, WingetApp{ID: a.ID, Signer: a.Signer, Processes: procs, Force: force})
		}
		return out, ""
	}
}

// queue renders the action and puts it on Fleet's queue for the host. A
// person's request appears in the host's activity feed under their name;
// scheduled runs are queued as internal, so a daily job does not flood it.
func (s *Service) queue(ctx context.Context, reqID, hostID uint, action Action, params any, userID *uint) (string, string, error) {
	script, sha, err := Render(params)
	if err != nil {
		return "", "", err
	}
	payload := &fleet.HostScriptRequestPayload{HostID: hostID, ScriptContents: script, UserID: userID}
	var res *fleet.HostScriptResult
	if userID != nil {
		res, err = s.ds.NewHostScriptExecutionRequest(ctx, payload)
	} else {
		res, err = s.ds.NewInternalHostScriptExecutionRequest(ctx, payload)
	}
	if err != nil {
		return "", "", err
	}
	if err := s.st.insertRun(ctx, reqID, hostID, action, res.ExecutionID, sha); err != nil {
		// The script is queued but untracked; say so loudly with the ID.
		s.logger.ErrorContext(ctx, "ledo patch: queued but not recorded", "host_id", hostID, "execution_id", res.ExecutionID, "err", err)
		return res.ExecutionID, sha, err
	}
	return res.ExecutionID, sha, nil
}

func dedupe(ids []uint) []uint {
	seen := map[uint]bool{}
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id != 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ---- jobs -----------------------------------------------------------------

// Collect picks up finished runs from Fleet's script results.
func (s *Service) Collect(ctx context.Context) error {
	if s.initErr != nil {
		return nil
	}
	runs, err := s.st.queuedRuns(ctx, 500)
	if err != nil {
		return err
	}
	for _, r := range runs {
		res, err := s.ds.GetHostScriptExecutionResult(ctx, r.ExecutionID)
		if err != nil {
			if platform_errors.IsNotFound(err) {
				const msg = "no longer in Fleet's queue: cancelled, or the host was deleted"
				if err := s.st.finishRun(ctx, r.ID, RunCancelled, nil, map[string]string{"error": msg}); err == nil {
					s.auditRun(ctx, r, RunCancelled, nil, map[string]any{"error": msg})
				}
				continue
			}
			s.logger.ErrorContext(ctx, "ledo patch: read result", "execution_id", r.ExecutionID, "err", err)
			continue
		}
		if res.ExitCode == nil {
			continue
		}
		report, perr := ParseResult(res.Output)
		status := classify(*res.ExitCode, report)
		var result any = report
		summary := reportSummary(report)
		if report == nil {
			msg := "no result from the script"
			switch {
			case *res.ExitCode == fleet.ExitCodeScriptTimeout:
				msg = "timed out, or the script could not start"
			case *res.ExitCode == fleet.ExitCodeScriptsDisabled:
				msg = "scripts are off in this host's agent"
			case perr != nil && !errors.Is(perr, ErrNoResult):
				msg = "unreadable result: " + perr.Error()
			}
			result = map[string]string{"error": msg, "output_tail": tail(res.Output, 2000)}
			summary = map[string]any{"error": msg}
		}
		if err := s.st.finishRun(ctx, r.ID, status, res.ExitCode, result); err != nil {
			s.logger.ErrorContext(ctx, "ledo patch: save result", "run_id", r.ID, "err", err)
			continue
		}
		s.auditRun(ctx, r, status, res.ExitCode, summary)
		if report != nil {
			if err := s.applyReport(ctx, r, status, report); err != nil {
				s.logger.ErrorContext(ctx, "ledo patch: save host state", "host_id", r.HostID, "err", err)
			}
		}
	}
	return nil
}

func classify(exit int64, r *Report) string {
	switch {
	case r == nil:
		return RunFailed
	case exit == 3 && len(r.Conflicts) > 0:
		return RunConflict
	case exit == 0 && r.OK:
		return RunDone
	default:
		return RunFailed
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

func (s *Service) applyReport(ctx context.Context, r runRow, status string, rep *Report) error {
	var hash *string
	var conflict *bool
	yes, no, none := true, false, ""
	switch Action(r.Action) {
	case ActionApplyPolicy:
		switch status {
		case RunDone:
			hash, conflict = &rep.PolicyHash, &no
		case RunConflict:
			conflict = &yes
		}
	case ActionRemovePolicy:
		if status == RunDone {
			hash, conflict = &none, &no
		}
	case ActionWinget:
		st, err := s.st.hostState(ctx, r.HostID)
		if err != nil {
			return err
		}
		skips := st.skips()
		now := s.now()
		for _, a := range rep.Apps {
			key := strings.ToLower(a.ID)
			switch a.Status {
			case AppSkippedRunning:
				if _, ok := skips[key]; !ok {
					skips[key] = now
				}
			case AppUpgraded, AppCurrent, AppNotInstalled, AppSkippedScope:
				delete(skips, key)
			}
		}
		if err := s.st.saveAppSkips(ctx, r.HostID, skips); err != nil {
			return err
		}
	}
	if rep.OS == nil && hash == nil && conflict == nil {
		return nil // an error before the script reached its state report
	}
	return s.st.saveReport(ctx, r.HostID, rep, s.now(), hash, conflict)
}

// Schedule queues the daily policy check and app sweep where they are due.
// It runs at most once per schedulePass however often it is called.
func (s *Service) Schedule(ctx context.Context) error {
	s.schedMu.Lock()
	due := s.lastSched.IsZero() || s.now().Sub(s.lastSched) >= schedulePass
	if due {
		s.lastSched = s.now()
	}
	s.schedMu.Unlock()
	if !due || s.initErr != nil {
		return nil
	}
	return s.schedulePass(ctx)
}

func (s *Service) schedulePass(ctx context.Context) error {
	lc := s.config()
	if lc.Config == nil {
		return nil
	}
	cfg := lc.Config
	hosts, err := s.st.windowsHosts(ctx)
	if err != nil {
		return err
	}
	ringOf, _, err := s.rings(ctx, cfg)
	if err != nil {
		return err
	}
	policyRuns, err := s.st.runSummaries(ctx, ActionApplyPolicy)
	if err != nil {
		return err
	}
	appRuns, err := s.st.runSummaries(ctx, ActionWinget)
	if err != nil {
		return err
	}
	states, err := s.st.hostStates(ctx)
	if err != nil {
		return err
	}
	now := s.now()

	type job struct {
		host uint
		req  ActionRequest
		ring Ring
	}
	var jobs []job
	for _, h := range hosts {
		ring, ok := ringOf[h.ID]
		if !ok || !h.HasOrbit || h.ScriptsEnabled == nil || !*h.ScriptsEnabled {
			continue
		}
		st := states[h.ID]
		hash := PolicyHash(DesiredPolicy(cfg, ring))
		pr := policyRuns[h.ID]
		changed := hash != st.PolicyHash && hash != st.QueuedHash
		if !pr.HasQueued && (changed || now.Sub(pr.LastAt) >= dailyEvery) {
			jobs = append(jobs, job{h.ID, ActionRequest{Action: ActionApplyPolicy}, ring})
		}
		ar := appRuns[h.ID]
		if ring.AppsEnabled() && len(cfg.Apps) > 0 && !ar.HasQueued && now.Sub(ar.LastAt) >= dailyEvery {
			jobs = append(jobs, job{h.ID, ActionRequest{Action: ActionWinget}, ring})
		}
	}
	if len(jobs) == 0 {
		return nil
	}

	reqIDs := map[Action]uint{}
	queued := map[Action][]auditHost{}
	for _, j := range jobs {
		reqID, ok := reqIDs[j.req.Action]
		if !ok {
			id, err := s.st.insertRequest(ctx, nil, "", SourceSchedule, j.req.Action, map[string]string{"config_sha256": lc.SHA256})
			if err != nil {
				return err
			}
			reqID, reqIDs[j.req.Action] = id, id
		}
		params, hash := s.paramsFor(j.req, cfg, j.ring, cfg.Apps, states[j.host])
		execID, sha, err := s.queue(ctx, reqID, j.host, j.req.Action, params, nil)
		if execID != "" {
			queued[j.req.Action] = append(queued[j.req.Action], auditHost{HostID: j.host, ExecutionID: execID, ScriptSHA256: sha})
		}
		if err != nil {
			s.logger.ErrorContext(ctx, "ledo patch: scheduled queue failed", "host_id", j.host, "action", j.req.Action, "err", err)
			continue
		}
		if hash != "" {
			if err := s.st.setQueuedHash(ctx, j.host, hash); err != nil {
				s.logger.ErrorContext(ctx, "ledo patch: record queued hash", "host_id", j.host, "err", err)
			}
		}
	}
	for action, reqID := range reqIDs {
		s.audit(ctx, "request",
			"request_id", reqID, "source", SourceSchedule, "action", string(action),
			"config_sha256", lc.SHA256, "queued", queued[action])
	}
	s.logger.InfoContext(ctx, "ledo patch: scheduled actions queued", "count", len(jobs))
	return nil
}

// ---- read views -----------------------------------------------------------

// Me says what the signed-in user may do here.
type Me struct {
	CanRead    bool `json:"can_read"`
	CanPatch   bool `json:"can_patch"`
	Configured bool `json:"configured"`
}

func (s *Service) Me(ctx context.Context) (*Me, error) {
	markChecked(ctx)
	lc := s.config()
	user := userFromContext(ctx)
	read, err := s.az.allowed(ctx, user, permRead, operators(lc))
	if err != nil {
		return nil, err
	}
	patch, err := s.az.allowed(ctx, user, permPatch, operators(lc))
	if err != nil {
		return nil, err
	}
	return &Me{CanRead: read, CanPatch: patch, Configured: lc.Config != nil}, nil
}

// HostStatus is one Windows host as the Updates page shows it.
type HostStatus struct {
	ID             uint       `json:"id"`
	Name           string     `json:"name"`
	Online         bool       `json:"online"`
	SeenAt         *time.Time `json:"seen_at"`
	HasAgent       bool       `json:"has_agent"`
	ScriptsEnabled *bool      `json:"scripts_enabled"`
	Ring           string     `json:"ring,omitempty"`
	OtherRings     []string   `json:"other_rings,omitempty"`
	OSVersion      string     `json:"os_version"`
	OSCVEs         int        `json:"os_cves"`
	OSFixedIn      string     `json:"os_fixed_in,omitempty"`
	UrgentCount    int        `json:"urgent_count"`
	Urgent         []Urgency  `json:"urgent,omitempty"`
	// Policy: none (not in a ring), not_applied, current, outdated, conflict.
	Policy     string     `json:"policy"`
	Report     *Report    `json:"report,omitempty"`
	ReportedAt *time.Time `json:"reported_at,omitempty"`
	Queued     []string   `json:"queued"`
}

type RingSummary struct {
	Ring
	LabelExists bool `json:"label_exists"`
	Hosts       int  `json:"hosts"`
}

type Status struct {
	Config      LoadedConfig   `json:"config"`
	ModuleError string         `json:"module_error,omitempty"`
	Lockdown    lockdownCounts `json:"lockdown"`
	Rings       []RingSummary  `json:"rings"`
	Hosts       []HostStatus   `json:"hosts"`
	GeneratedAt time.Time      `json:"generated_at"`
}

const maxUrgentListed = 10

func (s *Service) Status(ctx context.Context) (*Status, error) {
	lc := s.config()
	if _, err := s.az.authorize(ctx, permRead, operators(lc)); err != nil {
		return nil, err
	}
	now := s.now()
	out := &Status{Config: lc, Rings: []RingSummary{}, Hosts: []HostStatus{}, GeneratedAt: now}
	out.Config.Config = nil // the config endpoint serves it
	if s.initErr != nil {
		out.ModuleError = s.initErr.Error()
		return out, nil
	}
	var err error
	if out.Lockdown, err = s.st.lockdownCounts(ctx); err != nil {
		return nil, err
	}
	hosts, err := s.st.windowsHosts(ctx)
	if err != nil {
		return nil, err
	}
	states, err := s.st.hostStates(ctx)
	if err != nil {
		return nil, err
	}
	queued, err := s.st.queuedActions(ctx)
	if err != nil {
		return nil, err
	}
	osRows, err := s.st.osVulns(ctx)
	if err != nil {
		return nil, err
	}
	swRows, err := s.st.softwareRows(ctx, nil)
	if err != nil {
		return nil, err
	}

	var ringOf map[uint]Ring
	var extra map[uint][]string
	if cfg := lc.Config; cfg != nil {
		if ringOf, extra, err = s.rings(ctx, cfg); err != nil {
			return nil, err
		}
		labels := make([]string, 0, len(cfg.Rings))
		for _, r := range cfg.Rings {
			labels = append(labels, r.Label)
		}
		exists, err := s.st.existingLabels(ctx, labels)
		if err != nil {
			return nil, err
		}
		counts := map[string]int{}
		for _, r := range ringOf {
			counts[r.Name]++
		}
		for _, r := range cfg.Rings {
			out.Rings = append(out.Rings, RingSummary{Ring: r, LabelExists: exists[r.Label], Hosts: counts[r.Name]})
		}
	}

	type agg struct {
		cves   int
		fixed  string
		urgent map[string]Urgency
	}
	per := map[uint]*agg{}
	get := func(id uint) *agg {
		if per[id] == nil {
			per[id] = &agg{urgent: map[string]Urgency{}}
		}
		return per[id]
	}
	for _, r := range osRows {
		a := get(r.HostID)
		a.cves++
		if r.Fixed != "" && compareVersions(r.Fixed, a.fixed) > 0 {
			a.fixed = r.Fixed
		}
		if u, ok := s.feeds.urgent(r.CVE, now); ok {
			a.urgent[r.CVE] = u
		}
	}
	for _, r := range swRows {
		if r.CVE == "" {
			continue
		}
		if u, ok := s.feeds.urgent(r.CVE, now); ok {
			get(r.HostID).urgent[r.CVE] = u
		}
	}

	for _, h := range hosts {
		hs := HostStatus{
			ID: h.ID, Name: h.displayName(), Online: h.online(now), SeenAt: h.SeenTime,
			HasAgent: h.HasOrbit, ScriptsEnabled: h.ScriptsEnabled, OSVersion: h.OSVersion,
			Policy: "none", Queued: queued[h.ID],
		}
		if hs.Queued == nil {
			hs.Queued = []string{}
		}
		if a := per[h.ID]; a != nil {
			hs.OSCVEs, hs.OSFixedIn, hs.UrgentCount = a.cves, a.fixed, len(a.urgent)
			for _, u := range a.urgent {
				hs.Urgent = append(hs.Urgent, u)
			}
			sort.Slice(hs.Urgent, func(i, j int) bool {
				if (hs.Urgent[i].KEV != nil) != (hs.Urgent[j].KEV != nil) {
					return hs.Urgent[i].KEV != nil
				}
				return hs.Urgent[i].EPSS > hs.Urgent[j].EPSS
			})
			if len(hs.Urgent) > maxUrgentListed {
				hs.Urgent = hs.Urgent[:maxUrgentListed]
			}
		}
		st, hasState := states[h.ID]
		if hasState && len(st.Report) > 0 {
			if rep, err := ParseResult(ResultPrefix + string(st.Report)); err == nil {
				hs.Report = rep
			}
			hs.ReportedAt = st.ReportedAt
		}
		if ring, ok := ringOf[h.ID]; ok {
			hs.Ring, hs.OtherRings = ring.Name, extra[h.ID]
			hash := PolicyHash(DesiredPolicy(lc.Config, ring))
			switch {
			case st.Conflict:
				hs.Policy = "conflict"
			case st.PolicyHash == "":
				hs.Policy = "not_applied"
			case st.PolicyHash == hash:
				hs.Policy = "current"
			default:
				hs.Policy = "outdated"
			}
		}
		out.Hosts = append(out.Hosts, hs)
	}
	return out, nil
}

// AppStatus is one allowlisted app and the Windows hosts that have it.
type AppStatus struct {
	App   App       `json:"app"`
	Hosts []AppHost `json:"hosts"`
}

type AppHost struct {
	HostID   uint     `json:"host_id"`
	Name     string   `json:"name"`
	Versions []string `json:"versions"`
	CVEs     int      `json:"cves"`
	FixedIn  string   `json:"fixed_in,omitempty"`
	Urgent   bool     `json:"urgent"`
}

func (s *Service) Apps(ctx context.Context) ([]AppStatus, error) {
	lc := s.config()
	if _, err := s.az.authorize(ctx, permRead, operators(lc)); err != nil {
		return nil, err
	}
	if err := s.unavailable(); err != nil {
		return nil, err
	}
	out := []AppStatus{}
	if lc.Config == nil {
		return out, nil
	}
	var names []string
	for _, a := range lc.Config.Apps {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	rows, err := s.st.softwareRows(ctx, names)
	if err != nil {
		return nil, err
	}
	hosts, err := s.st.windowsHosts(ctx)
	if err != nil {
		return nil, err
	}
	hostName := map[uint]string{}
	for _, h := range hosts {
		hostName[h.ID] = h.displayName()
	}
	now := s.now()
	for _, a := range lc.Config.Apps {
		as := AppStatus{App: a, Hosts: []AppHost{}}
		if a.Name == "" {
			out = append(out, as)
			continue
		}
		type acc struct {
			vers   map[string]bool
			cves   map[string]bool
			fixed  string
			urgent bool
		}
		byHost := map[uint]*acc{}
		for _, r := range rows {
			if !strings.EqualFold(r.Name, a.Name) {
				continue
			}
			x := byHost[r.HostID]
			if x == nil {
				x = &acc{vers: map[string]bool{}, cves: map[string]bool{}}
				byHost[r.HostID] = x
			}
			x.vers[r.Version] = true
			if r.CVE != "" {
				x.cves[r.CVE] = true
				if r.Fixed != "" && compareVersions(r.Fixed, x.fixed) > 0 {
					x.fixed = r.Fixed
				}
				if _, ok := s.feeds.urgent(r.CVE, now); ok {
					x.urgent = true
				}
			}
		}
		for id, x := range byHost {
			vers := make([]string, 0, len(x.vers))
			for v := range x.vers {
				vers = append(vers, v)
			}
			sort.Slice(vers, func(i, j int) bool { return compareVersions(vers[i], vers[j]) < 0 })
			as.Hosts = append(as.Hosts, AppHost{HostID: id, Name: hostName[id], Versions: vers, CVEs: len(x.cves), FixedIn: x.fixed, Urgent: x.urgent})
		}
		sort.Slice(as.Hosts, func(i, j int) bool {
			if as.Hosts[i].CVEs != as.Hosts[j].CVEs {
				return as.Hosts[i].CVEs > as.Hosts[j].CVEs
			}
			return as.Hosts[i].Name < as.Hosts[j].Name
		})
		out = append(out, as)
	}
	return out, nil
}

// RunsFilter narrows the history. Since (YYYY-MM-DD, UTC, or RFC 3339) is
// for exports: with it, up to maxExportRuns runs are returned, enough for a
// month of daily runs on every host.
type RunsFilter struct {
	HostID uint
	Source string
	Since  string
	Limit  int
}

const (
	defaultRuns   = 100
	maxRuns       = 500
	maxExportRuns = 20000
)

func (s *Service) Runs(ctx context.Context, f RunsFilter) ([]RunView, error) {
	lc := s.config()
	if _, err := s.az.authorize(ctx, permRead, operators(lc)); err != nil {
		return nil, err
	}
	if err := s.unavailable(); err != nil {
		return nil, err
	}
	if f.Source != "" && f.Source != SourceManual && f.Source != SourceSchedule {
		return nil, fleet.NewInvalidArgumentError("source", `must be "manual" or "schedule"`)
	}
	var since *time.Time
	limit, max := f.Limit, maxRuns
	if f.Since != "" {
		t, err := time.Parse("2006-01-02", f.Since)
		if err != nil {
			if t, err = time.Parse(time.RFC3339, f.Since); err != nil {
				return nil, fleet.NewInvalidArgumentError("since", "use YYYY-MM-DD or an RFC 3339 time")
			}
		}
		t = t.UTC()
		since, max = &t, maxExportRuns
		if limit <= 0 {
			limit = maxExportRuns
		}
	}
	if limit <= 0 || limit > max {
		limit = defaultRuns
	}
	runs, err := s.st.listRuns(ctx, f.HostID, f.Source, since, limit)
	if runs == nil {
		runs = []RunView{}
	}
	return runs, err
}

// RingPreview shows exactly what apply-policy writes for a ring.
type RingPreview struct {
	Ring   string     `json:"ring"`
	Hash   string     `json:"hash"`
	Values []RegValue `json:"values"`
}

type ConfigView struct {
	LoadedConfig
	Preview []RingPreview `json:"preview"`
}

func (s *Service) Config(ctx context.Context) (*ConfigView, error) {
	lc := s.config()
	if _, err := s.az.authorize(ctx, permRead, operators(lc)); err != nil {
		return nil, err
	}
	out := &ConfigView{LoadedConfig: lc, Preview: []RingPreview{}}
	if lc.Config != nil {
		for _, r := range lc.Config.Rings {
			v := DesiredPolicy(lc.Config, r)
			out.Preview = append(out.Preview, RingPreview{Ring: r.Name, Hash: PolicyHash(v), Values: v})
		}
	}
	return out, nil
}
