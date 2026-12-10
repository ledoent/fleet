package patch

import (
	"context"
	"testing"

	authz_ctx "github.com/fleetdm/fleet/v4/server/contexts/authz"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func userCtx(role, email string) (context.Context, *authz_ctx.AuthorizationContext) {
	u := &fleet.User{ID: 7, Email: email}
	if role != "" {
		u.GlobalRole = &role
	}
	ac := &authz_ctx.AuthorizationContext{}
	ctx := authz_ctx.NewContext(context.Background(), ac)
	return viewer.NewContext(ctx, viewer.Viewer{User: u}), ac
}

func TestAuthorizationMatrix(t *testing.T) {
	az, err := newAuthorizer()
	require.NoError(t, err)
	ops := []string{"op@example.com"}
	cases := []struct {
		role, email     string
		canRead, canFix bool
	}{
		{fleet.RoleAdmin, "a@example.com", true, true},
		{fleet.RoleMaintainer, "m@example.com", true, false},
		{fleet.RoleMaintainer, "OP@example.com", true, true}, // operator, any case
		{fleet.RoleObserver, "op@example.com", true, true},   // operators need only some global role
		{fleet.RoleObserver, "o@example.com", true, false},
		{fleet.RoleTechnician, "t@example.com", true, false},
		{fleet.RoleGitOps, "g@example.com", true, false},
		{"", "op@example.com", false, false}, // no global role: no access at all
	}
	for _, c := range cases {
		ctx, ac := userCtx(c.role, c.email)
		_, err := az.authorize(ctx, permRead, ops)
		assert.Equal(t, c.canRead, err == nil, "read %s/%s", c.role, c.email)
		assert.True(t, ac.Checked(), "authorization must be marked checked even when refused")
		_, err = az.authorize(ctx, permPatch, ops)
		assert.Equal(t, c.canFix, err == nil, "patch %s/%s", c.role, c.email)
	}
}

func TestAuthorizationNoUser(t *testing.T) {
	az, err := newAuthorizer()
	require.NoError(t, err)
	ac := &authz_ctx.AuthorizationContext{}
	ctx := authz_ctx.NewContext(context.Background(), ac)
	_, err = az.authorize(ctx, permRead, nil)
	assert.Error(t, err)
	assert.True(t, ac.Checked())
}

func TestUnknownPermissionIsRefused(t *testing.T) {
	az, err := newAuthorizer()
	require.NoError(t, err)
	ctx, _ := userCtx(fleet.RoleAdmin, "a@example.com")
	_, err = az.authorize(ctx, "delete_everything", nil)
	assert.Error(t, err)
}
