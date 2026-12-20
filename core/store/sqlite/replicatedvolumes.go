package sqlite

import (
	"context"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/graph"
)

// ReplicatedVolume is an app's Volume on replicated storage.
type ReplicatedVolume struct {
	ID, Name, ComponentName, EnvironmentName string
}

// ReplicatedVolumes lists them all, unattached ones too, sorted by what
// they're of (spec 032): while there are any, the package can't be removed.
func ReplicatedVolumes(ctx context.Context, q graph.Queryer) ([]ReplicatedVolume, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT v.id, json_extract(v.spec, '$.name'), COALESCE(c.name, json_extract(v.spec, '$.component')), COALESCE(e.name, json_extract(v.spec, '$.environment'))
		FROM resources v
		LEFT JOIN resources c ON c.kind = 'Component' AND c.id = json_extract(v.spec, '$.component')
		LEFT JOIN resources e ON e.kind = 'Environment' AND e.id = json_extract(v.spec, '$.environment')
		WHERE v.kind = 'Volume' AND json_extract(v.spec, '$.storage') = 'replicated'
		ORDER BY 3, 4, 2, 1`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: list replicated volumes: %w", err)
	}
	defer rows.Close()
	var out []ReplicatedVolume
	for rows.Next() {
		var v ReplicatedVolume
		if err := rows.Scan(&v.ID, &v.Name, &v.ComponentName, &v.EnvironmentName); err != nil {
			return nil, fmt.Errorf("sqlite: scan replicated volume: %w", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
