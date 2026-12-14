package api

import (
	"context"
	"net/http"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// secretFilesChecker checks the Secrets a Component's or a Deployment's
// secret files name (specs/036-workload-identity plan decision 5):
//   - the Secret exists (422);
//   - it sits in the workload's Project or above it (422), the reach rule
//     of spec 026's variables.
//
// Unlike a secret variable, naming a Secret in a file needs no Secrets
// role from the person: the platform never reads the value for them. The
// Deployment's own identity reads it, so its role assignment decides
// (Azure: a SecretProviderClass names a Key Vault secret, and the
// managed identity's role decides). Without that assignment the file
// isn't delivered, which the Deployment's status says.
//
// Only Secrets newly named are checked, so a Secret that has since moved
// out of reach doesn't block editing the rest.
type secretFilesChecker struct{}

// check checks files' newly named Secrets (field names the list in
// messages) against the Project the workload runs in, which project
// returns; it's called only when there is something to check.
func (secretFilesChecker) check(ctx context.Context, v workloadView, field string, files, was *resource.SecretFiles, project func(context.Context) (string, error)) error {
	before := resource.SecretFilesSecretIDs(was)
	var fresh []int
	var seen []string
	if files != nil {
		for i, e := range files.Files {
			if slices.Contains(before, e.Secret) || slices.Contains(seen, e.Secret) {
				continue
			}
			seen = append(seen, e.Secret)
			fresh = append(fresh, i)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	projectID, err := project(ctx)
	if err != nil {
		return err
	}
	for _, i := range fresh {
		id := files.Files[i].Secret
		found, err := v.exists(ctx, resource.KindSecret, id)
		if err != nil {
			return err
		}
		if !found {
			return deployRefuse(http.StatusUnprocessableEntity, "unprocessable", "%s.files[%d].secret: Secret %s not found", field, i, id)
		}
		ok, err := secretEnvChecker{}.inProject(ctx, v, id, projectID)
		if err != nil {
			return err
		}
		if !ok {
			return deployRefuse(http.StatusUnprocessableEntity, "unprocessable", "%s.files[%d].secret: the Secret must be in this Project or above it", field, i)
		}
	}
	return nil
}
