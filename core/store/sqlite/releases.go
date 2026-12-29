package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// ReleaseNumbers keeps each release's number within its Component (spec
// 035 T006), over migration 0021's table: 1 for the first release that
// ran, and never changed afterwards. A Component's numbers go with it.
type ReleaseNumbers struct {
	db *sql.DB
}

func NewReleaseNumbers(db *sql.DB) *ReleaseNumbers { return &ReleaseNumbers{db: db} }

// Number gives release the Component's next number, unless it has one.
func (n *ReleaseNumbers) Number(ctx context.Context, componentID, release string) error {
	if componentID == "" || release == "" {
		return errors.New("sqlite: number a release: a Component and a release are required")
	}
	if _, err := n.db.ExecContext(ctx, `
		INSERT INTO release_number (component_id, release, number)
		SELECT ?1, ?2, COALESCE(MAX(number), 0) + 1 FROM release_number WHERE component_id = ?1
		ON CONFLICT (component_id, release) DO NOTHING`, componentID, release); err != nil {
		return fmt.Errorf("sqlite: number release %s of %s: %w", release, componentID, err)
	}
	return nil
}

// Of reads the numbers of the given Components' releases, by Component ID
// and release, in one query.
func (n *ReleaseNumbers) Of(ctx context.Context, componentIDs []string) (map[string]map[string]int, error) {
	out := map[string]map[string]int{}
	if len(componentIDs) == 0 {
		return out, nil
	}
	ids, err := json.Marshal(componentIDs)
	if err != nil {
		return nil, fmt.Errorf("sqlite: read release numbers: %w", err)
	}
	rows, err := n.db.QueryContext(ctx, `
		SELECT component_id, release, number FROM release_number
		WHERE component_id IN (SELECT value FROM json_each(?))`, string(ids))
	if err != nil {
		return nil, fmt.Errorf("sqlite: read release numbers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var comp, release string
		var number int
		if err := rows.Scan(&comp, &release, &number); err != nil {
			return nil, fmt.Errorf("sqlite: read release numbers: %w", err)
		}
		if out[comp] == nil {
			out[comp] = map[string]int{}
		}
		out[comp][release] = number
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: read release numbers: %w", err)
	}
	return out, nil
}
