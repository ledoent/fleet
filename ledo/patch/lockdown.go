package patch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
)

// RefusedMessage is returned by every entry point the lockdown closes.
const RefusedMessage = "This Fleet build does not run free-form scripts or software installers. " +
	"Windows updates go through Updates, which runs a fixed set of reviewed actions only."

// lockdown wraps fleet.Service and refuses the entry points that would let a
// Fleet user run arbitrary code on a host once the agent has scripts enabled:
// ad-hoc and saved scripts, batch runs, setup scripts and software installs.
// Saved scripts are what policy automations run, so refusing their creation
// closes that path too.
//
// The refusal is compiled in. There is no setting to turn it off, on purpose:
// a setting could be flipped by any admin, a build can't.
//
// Like Fleet's own metrics middleware, it embeds the interface and overrides
// only what it needs; everything else passes straight through.
type lockdown struct {
	fleet.Service
}

var (
	_ fleet.Service              = (*lockdown)(nil)
	_ fleet.AppleMDMVPPInstaller = (*lockdown)(nil) // serve.go type-asserts this
)

// Wrap returns svc with the lockdown applied.
func Wrap(svc fleet.Service) fleet.Service {
	return &lockdown{Service: svc}
}

func refuse(ctx context.Context) error {
	markChecked(ctx)
	return fleet.NewUserMessageError(errors.New(RefusedMessage), http.StatusForbidden)
}

func (l *lockdown) RunHostScript(ctx context.Context, _ *fleet.HostScriptRequestPayload, _ time.Duration) (*fleet.HostScriptResult, error) {
	return nil, refuse(ctx)
}

func (l *lockdown) NewScript(ctx context.Context, _ *uint, _ string, _ io.Reader) (*fleet.Script, error) {
	return nil, refuse(ctx)
}

func (l *lockdown) UpdateScript(ctx context.Context, _ uint, _ io.Reader) (*fleet.Script, error) {
	return nil, refuse(ctx)
}

// BatchSetScripts is what `fleetctl gitops` calls on every run. An empty list
// (no scripts) is let through so GitOps keeps working and can still delete
// scripts; adding any script is refused.
func (l *lockdown) BatchSetScripts(ctx context.Context, tmID *uint, tmName *string, payloads []fleet.ScriptPayload, dryRun bool) ([]fleet.ScriptResponse, error) {
	if len(payloads) > 0 {
		return nil, refuse(ctx)
	}
	return l.Service.BatchSetScripts(ctx, tmID, tmName, payloads, dryRun)
}

func (l *lockdown) BatchScriptExecute(ctx context.Context, _ uint, _ []uint, _ *map[string]any, _ *time.Time) (string, error) {
	return "", refuse(ctx)
}

func (l *lockdown) SetSetupExperienceScript(ctx context.Context, _ *uint, _ string, _ io.Reader) error {
	return refuse(ctx)
}

func (l *lockdown) InstallSoftwareTitle(ctx context.Context, _ uint, _ uint) error {
	return refuse(ctx)
}

func (l *lockdown) SelfServiceInstallSoftwareTitle(ctx context.Context, _ *fleet.Host, _ uint) error {
	return refuse(ctx)
}

func (l *lockdown) SelfServiceInstallAllSoftwareTitles(ctx context.Context, _ *fleet.Host, _ *uint, _ string) error {
	return refuse(ctx)
}
