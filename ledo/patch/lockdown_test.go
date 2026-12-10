package patch

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	authz_ctx "github.com/fleetdm/fleet/v4/server/contexts/authz"
	"github.com/fleetdm/fleet/v4/server/fleet"
	platform_http "github.com/fleetdm/fleet/v4/server/platform/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// innerService records calls that reach the wrapped service. Calling any
// method it does not implement panics on the nil embedded interface, which
// is what we want: a refused call must never reach it.
type innerService struct {
	fleet.Service
	batchSetCalls int
	listCalls     int
}

func (s *innerService) BatchSetScripts(context.Context, *uint, *string, []fleet.ScriptPayload, bool) ([]fleet.ScriptResponse, error) {
	s.batchSetCalls++
	return nil, nil
}

func (s *innerService) ListScripts(context.Context, *uint, fleet.ListOptions) ([]*fleet.Script, *fleet.PaginationMetadata, error) {
	s.listCalls++
	return nil, nil, nil
}

func checkRefused(t *testing.T, name string, call func(ctx context.Context) error) {
	t.Helper()
	ac := &authz_ctx.AuthorizationContext{}
	ctx := authz_ctx.NewContext(context.Background(), ac)
	err := call(ctx)
	require.Error(t, err, name)
	var ue *platform_http.UserMessageError
	require.True(t, errors.As(err, &ue), "%s: want a user message error, got %T", name, err)
	assert.Equal(t, http.StatusForbidden, ue.StatusCode(), name)
	assert.True(t, strings.Contains(ue.UserMessage(), "free-form scripts"), name)
	assert.True(t, ac.Checked(), "%s must mark authorization checked", name)
}

func TestLockdownRefuses(t *testing.T) {
	inner := &innerService{}
	svc := Wrap(inner)
	checkRefused(t, "RunHostScript", func(ctx context.Context) error {
		_, err := svc.RunHostScript(ctx, &fleet.HostScriptRequestPayload{HostID: 1, ScriptContents: "whoami"}, 0)
		return err
	})
	checkRefused(t, "RunHostScript sync", func(ctx context.Context) error {
		_, err := svc.RunHostScript(ctx, &fleet.HostScriptRequestPayload{HostID: 1, ScriptContents: "whoami"}, time.Minute)
		return err
	})
	checkRefused(t, "NewScript", func(ctx context.Context) error {
		_, err := svc.NewScript(ctx, nil, "x.ps1", strings.NewReader("whoami"))
		return err
	})
	checkRefused(t, "UpdateScript", func(ctx context.Context) error {
		_, err := svc.UpdateScript(ctx, 1, strings.NewReader("whoami"))
		return err
	})
	checkRefused(t, "BatchSetScripts", func(ctx context.Context) error {
		_, err := svc.BatchSetScripts(ctx, nil, nil, []fleet.ScriptPayload{{Name: "x.ps1", ScriptContents: []byte("whoami")}}, false)
		return err
	})
	checkRefused(t, "BatchSetScripts dry run", func(ctx context.Context) error {
		_, err := svc.BatchSetScripts(ctx, nil, nil, []fleet.ScriptPayload{{Name: "x.ps1"}}, true)
		return err
	})
	checkRefused(t, "BatchScriptExecute", func(ctx context.Context) error {
		_, err := svc.BatchScriptExecute(ctx, 1, []uint{1}, nil, nil)
		return err
	})
	checkRefused(t, "SetSetupExperienceScript", func(ctx context.Context) error {
		return svc.SetSetupExperienceScript(ctx, nil, "x.ps1", strings.NewReader("whoami"))
	})
	checkRefused(t, "InstallSoftwareTitle", func(ctx context.Context) error {
		return svc.InstallSoftwareTitle(ctx, 1, 1)
	})
	checkRefused(t, "SelfServiceInstallSoftwareTitle", func(ctx context.Context) error {
		return svc.SelfServiceInstallSoftwareTitle(ctx, &fleet.Host{}, 1)
	})
	checkRefused(t, "SelfServiceInstallAllSoftwareTitles", func(ctx context.Context) error {
		return svc.SelfServiceInstallAllSoftwareTitles(ctx, &fleet.Host{}, nil, "")
	})
	assert.Zero(t, inner.batchSetCalls)
}

func TestLockdownPassesThrough(t *testing.T) {
	inner := &innerService{}
	svc := Wrap(inner)
	// GitOps with no scripts keeps working.
	_, err := svc.BatchSetScripts(context.Background(), nil, nil, nil, false)
	require.NoError(t, err)
	assert.Equal(t, 1, inner.batchSetCalls)
	// Everything not overridden reaches the inner service untouched.
	_, _, err = svc.ListScripts(context.Background(), nil, fleet.ListOptions{})
	require.NoError(t, err)
	assert.Equal(t, 1, inner.listCalls)
}

func TestLockdownKeepsVPPInstaller(t *testing.T) {
	// serve.go does svc.(fleet.AppleMDMVPPInstaller) when a server private
	// key is set; the wrapped service must still satisfy it.
	_, ok := Wrap(&innerService{}).(fleet.AppleMDMVPPInstaller)
	assert.True(t, ok)
}
