package api

import (
	"context"
	"net/http"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// environmentTerminals checks an Environment's terminals setting (spec 035
// plan decision 15). Turning it on, or creating an Environment with it on,
// needs ActionEnvironmentAllowTerminals, which only Owners hold. So does
// moving one that has it on, at its new owners: they never agreed to it.
// Leaving it as it is or turning it off needs only the write the route asked
// for.
func environmentTerminals(ctx context.Context, env resource.Environment, current *resource.Environment) (context.Context, error) {
	if !env.Spec.Terminals {
		return ctx, nil
	}
	if current != nil && env.Metadata.ResourceVersion != current.Metadata.ResourceVersion {
		// What's checked here must be what's replaced: otherwise someone could
		// name the version that turning them off is about to make.
		return ctx, store.ErrConflict
	}
	var at []resource.Scope
	moved := current != nil && !sameOwners(env.Metadata, current.Metadata)
	if current != nil && !current.Spec.Terminals {
		at = append(at, resource.Scope{Kind: resource.KindEnvironment, ID: env.Metadata.ID})
	}
	if current == nil || moved {
		at = append(at, ownerScopes(env.Metadata)...)
	}
	act := policy.Action{Name: policy.ActionEnvironmentAllowTerminals}
	for _, s := range at {
		var ok bool
		var err error
		if ctx, ok, err = allowedNoted(ctx, act, s); err != nil {
			return ctx, err
		}
		if !ok {
			return ctx, deployRefuse(http.StatusForbidden, "forbidden",
				"missing %s at %s: a terminal can read every Secret given to an app, so only an Owner may allow terminals in an environment, and not through an agent or an assistant", act.Name, s)
		}
	}
	return ctx, nil
}
