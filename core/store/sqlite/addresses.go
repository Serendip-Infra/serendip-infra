package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// AppAddresses keeps the name each Deployment's open port is reached at
// (spec 035 T040), over migration 0022's table. The table's keys are what
// makes a name one Deployment's alone.
type AppAddresses struct {
	db *sql.DB
}

func NewAppAddresses(db *sql.DB) *AppAddresses { return &AppAddresses{db: db} }

// Of are the names the Deployment has, by port.
func (a *AppAddresses) Of(ctx context.Context, deploymentID string) (map[string]string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT port, label FROM app_address WHERE deployment_id = ?`, deploymentID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: read %s's addresses: %w", deploymentID, err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var port, label string
		if err := rows.Scan(&port, &label); err != nil {
			return nil, fmt.Errorf("sqlite: read %s's addresses: %w", deploymentID, err)
		}
		out[port] = label
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: read %s's addresses: %w", deploymentID, err)
	}
	return out, nil
}

// Move gives the name port from has to port to, which has none.
func (a *AppAddresses) Move(ctx context.Context, deploymentID, from, to string) error {
	if _, err := a.db.ExecContext(ctx, `UPDATE app_address SET port = ?3 WHERE deployment_id = ?1 AND port = ?2`, deploymentID, from, to); err != nil {
		return fmt.Errorf("sqlite: move the address of %s's port %s: %w", deploymentID, from, err)
	}
	return nil
}

// Free gives up every name the Deployment has.
func (a *AppAddresses) Free(ctx context.Context, deploymentID string) error {
	if _, err := a.db.ExecContext(ctx, `DELETE FROM app_address WHERE deployment_id = ?`, deploymentID); err != nil {
		return fmt.Errorf("sqlite: free %s's addresses: %w", deploymentID, err)
	}
	return nil
}

// Take gives port of the Deployment the name label, and says whether it
// has it: false when another holds it. A port that has a name keeps it.
func (a *AppAddresses) Take(ctx context.Context, deploymentID, port, label string) (bool, error) {
	if deploymentID == "" || port == "" || label == "" {
		return false, errors.New("sqlite: take an address: a Deployment, a port and a name are required")
	}
	// Only a Deployment that's still there: one deleted during its own pass
	// would hold the name for good.
	if _, err := a.db.ExecContext(ctx, `
		INSERT INTO app_address (label, deployment_id, port)
		SELECT ?1, ?2, ?3 WHERE EXISTS (SELECT 1 FROM resources WHERE id = ?2 AND kind = 'Deployment')
		ON CONFLICT DO NOTHING`, label, deploymentID, port); err != nil {
		return false, fmt.Errorf("sqlite: take the address %s: %w", label, err)
	}
	got, err := a.Of(ctx, deploymentID)
	return got[port] == label, err
}
