package patch

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/fleetdm/fleet/v4/server/authz"
	authz_ctx "github.com/fleetdm/fleet/v4/server/contexts/authz"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/open-policy-agent/opa/v1/rego"
)

const (
	permRead  = "read"
	permPatch = "patch"
)

//go:embed authz.rego
var policyRego string

type authorizer struct {
	query rego.PreparedEvalQuery
}

func newAuthorizer() (*authorizer, error) {
	q, err := rego.New(
		rego.Query("allowed = data.ledo.patch.allow"),
		rego.Module("authz.rego", policyRego),
	).PrepareForEval(context.Background())
	if err != nil {
		return nil, fmt.Errorf("prepare patch policy: %w", err)
	}
	return &authorizer{query: q}, nil
}

// object is what Fleet's Forbidden error records as the target.
type object struct{}

func (object) AuthzType() string { return "ledo_patch" }

// allowed evaluates the policy without touching the request context.
func (a *authorizer) allowed(ctx context.Context, user *fleet.User, perm string, operators []string) (bool, error) {
	if user == nil {
		return false, nil
	}
	role := ""
	if user.GlobalRole != nil {
		role = *user.GlobalRole
	}
	ops := make([]any, len(operators))
	for i, o := range operators {
		ops[i] = o
	}
	rs, err := a.query.Eval(ctx, rego.EvalInput(map[string]any{
		"action":    perm,
		"subject":   map[string]any{"global_role": role, "email": strings.ToLower(user.Email)},
		"operators": ops,
	}))
	if err != nil {
		return false, err
	}
	return len(rs) == 1 && rs[0].Bindings["allowed"] == true, nil
}

// authorize marks the request as authorization-checked (Fleet's middleware
// refuses any response that was not) and returns the user if allowed.
func (a *authorizer) authorize(ctx context.Context, perm string, operators []string) (*fleet.User, error) {
	if ac, ok := authz_ctx.FromContext(ctx); ok {
		ac.SetChecked()
	}
	user := authz.UserFromContext(ctx)
	ok, err := a.allowed(ctx, user, perm, operators)
	if err != nil {
		return nil, authz.ForbiddenWithInternal("patch policy: "+err.Error(), user, object{}, perm)
	}
	if !ok {
		return nil, authz.ForbiddenWithInternal("patch policy disallows request", user, object{}, perm)
	}
	return user, nil
}

// markChecked is for endpoints that answer every authenticated user.
func markChecked(ctx context.Context) {
	if ac, ok := authz_ctx.FromContext(ctx); ok {
		ac.SetChecked()
	}
}

func userFromContext(ctx context.Context) *fleet.User {
	return authz.UserFromContext(ctx)
}
