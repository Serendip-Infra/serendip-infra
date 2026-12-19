package sqlite

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// VolumeInUseError is VolumeDeleteGuard's refusal. Its text doesn't name
// the Deployment, since whoever may delete a Volume may not be allowed to
// read that; the API names it to a caller who is.
type VolumeInUseError struct {
	Volume, DeploymentID, DeploymentName string
}

func (e *VolumeInUseError) Error() string {
	return fmt.Sprintf("%v: volume %s is used by a Deployment in its Environment; undeploy that or remove the volume from its Component first", store.ErrInUse, e.Volume)
}

func (e *VolumeInUseError) Unwrap() error { return store.ErrInUse }

// VolumeDeleteGuard refuses deleting an app's Volume while a Deployment
// uses it (spec 032), with a *VolumeInUseError: the one it's attached to, or
// one that would attach it, because its Component declares the volume. It
// runs on a direct delete only, so a cascade that takes the Deployment
// too isn't stopped. It's a DeleteGuard.
func VolumeDeleteGuard(ctx context.Context, q graph.Queryer, id string, raw json.RawMessage) error {
	var spec resource.VolumeSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return fmt.Errorf("sqlite: read Volume %s before its delete: %w", id, err)
	}
	if !spec.ForComponent() {
		return nil
	}
	rows, err := q.QueryContext(ctx, `
		SELECT d.id, d.name
		FROM resources d
		WHERE d.kind = 'Deployment'
		  AND (d.id = (SELECT json_extract(v.status, '$.attachedTo') FROM resources v WHERE v.kind = 'Volume' AND v.id = ?)
		       OR (json_extract(d.spec, '$.component') = ?
		           AND EXISTS (SELECT 1 FROM edges e WHERE e.edge_type = 'owns' AND e.from_kind = 'Environment' AND e.from_id = ?
		                       AND e.to_kind = 'Deployment' AND e.to_id = d.id)
		           AND EXISTS (SELECT 1 FROM resources c, json_each(c.spec, '$.volumes') cv
		                       WHERE c.kind = 'Component' AND c.id = ? AND json_extract(cv.value, '$.name') = ?)))
		ORDER BY d.id LIMIT 1`, id, spec.Component, spec.Environment, spec.Component, spec.Name)
	if err != nil {
		return fmt.Errorf("sqlite: find Volume %s's Deployment: %w", id, err)
	}
	defer rows.Close()
	if !rows.Next() {
		return rows.Err()
	}
	used := &VolumeInUseError{Volume: spec.Name}
	if err := rows.Scan(&used.DeploymentID, &used.DeploymentName); err != nil {
		return fmt.Errorf("sqlite: scan Volume %s's Deployment: %w", id, err)
	}
	return used
}
