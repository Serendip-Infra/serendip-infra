package sqlite

import (
	"context"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/graph"
)

// SecretFileUser is a Deployment with secret files (spec 036 plan
// decision 6): a user of the secret-files package, with the names a
// person knows it by.
type SecretFileUser struct {
	DeploymentID    string
	ComponentName   string
	EnvironmentName string
}

// SecretFileUsers lists the Deployments with secret files, their
// Component's or their overrides' (resource.MergeSecretFiles has files
// when either list does), whether or not their identity is on: turning it
// on mounts them. By Component and Environment name. It reads through q,
// so a delete's transaction can ask it.
func SecretFileUsers(ctx context.Context, q graph.Queryer) ([]SecretFileUser, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT d.id, COALESCE(c.name, ''), COALESCE(e.name, '')
		FROM resources d
		LEFT JOIN resources c ON c.kind = 'Component' AND c.id = json_extract(d.spec, '$.component')
		LEFT JOIN edges eo ON eo.edge_type = 'owns' AND eo.from_kind = 'Environment' AND eo.to_kind = 'Deployment' AND eo.to_id = d.id
		LEFT JOIN resources e ON e.kind = 'Environment' AND e.id = eo.from_id
		WHERE d.kind = 'Deployment'
		  AND (COALESCE(json_array_length(c.spec, '$.secretFiles.files'), 0) > 0
		       OR COALESCE(json_array_length(d.spec, '$.overrides.secretFiles.files'), 0) > 0)
		ORDER BY 2, 3, 1`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list secret-file users: %w", err)
	}
	defer rows.Close()
	var out []SecretFileUser
	for rows.Next() {
		var u SecretFileUser
		if err := rows.Scan(&u.DeploymentID, &u.ComponentName, &u.EnvironmentName); err != nil {
			return nil, fmt.Errorf("sqlite: scan secret-file user: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
