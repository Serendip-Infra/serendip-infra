package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/store"
)

// AppAddresses keeps the name each Deployment's open port is reached at
// (spec 035 T040), over migrations 0022 and 0030's table. The table's keys are what
// makes a name one Deployment's alone.
type AppAddresses struct {
	db *sql.DB
}

func NewAppAddresses(db *sql.DB) *AppAddresses { return &AppAddresses{db: db} }

// Of are the names the Deployment has, by port.
func (a *AppAddresses) Of(ctx context.Context, deploymentID string) (map[string]store.GivenAddress, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT port, label, with_port, former FROM app_address WHERE deployment_id = ? ORDER BY former DESC`, deploymentID)
	if err != nil {
		return nil, fmt.Errorf("sqlite: read %s's addresses: %w", deploymentID, err)
	}
	defer rows.Close()
	out := map[string]store.GivenAddress{}
	for rows.Next() {
		var port, label string
		var withPort bool
		var former int
		if err := rows.Scan(&port, &label, &withPort, &former); err != nil {
			return nil, fmt.Errorf("sqlite: read %s's addresses: %w", deploymentID, err)
		}
		at := out[port]
		if former > 0 {
			if len(at.Former) < servedFormer {
				at.Former = append(at.Former, label)
			}
		} else {
			at.Label, at.WithPort = label, withPort
		}
		out[port] = at
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: read %s's addresses: %w", deploymentID, err)
	}
	return out, nil
}

// Move gives the names port from has to port to, which has none.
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

// servedFormer is how many earlier names of a port still work, the newest:
// a route takes 16 in all. The rest stay held, so that no other app is
// reached by a link that was given out for this one.
const servedFormer = 9

// Take gives port of the Deployment the name label, and says whether it
// has it: false when another holds it. The one it had becomes a former one.
func (a *AppAddresses) Take(ctx context.Context, deploymentID, port, label string, withPort bool) (bool, error) {
	if deploymentID == "" || port == "" || label == "" {
		return false, errors.New("sqlite: take an address: a Deployment, a port and a name are required")
	}
	taken := false
	err := a.take(ctx, deploymentID, port, label, withPort, &taken)
	if err != nil {
		return false, fmt.Errorf("sqlite: take the address %s: %w", label, err)
	}
	return taken, nil
}

func (a *AppAddresses) take(ctx context.Context, deploymentID, port, label string, withPort bool, taken *bool) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // after a commit it does nothing
	var holder, at string
	var former int
	switch err := tx.QueryRowContext(ctx, `SELECT deployment_id, port, former FROM app_address WHERE label = ?`, label).Scan(&holder, &at, &former); {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case holder == deploymentID && at == port && former == 0:
		*taken = true
		return nil
	case holder != deploymentID || former == 0:
		return nil
	default: // one it had before
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_address WHERE label = ?`, label); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE app_address SET former = 1 + (SELECT max(former) FROM app_address WHERE deployment_id = ?1 AND port = ?2)
		WHERE deployment_id = ?1 AND port = ?2 AND former = 0`, deploymentID, port); err != nil {
		return err
	}
	// Only a Deployment that's still there: one deleted during its own pass
	// would hold the name for good.
	res, err := tx.ExecContext(ctx, `
		INSERT INTO app_address (label, deployment_id, port, with_port)
		SELECT ?1, ?2, ?3, ?4 WHERE EXISTS (SELECT 1 FROM resources WHERE id = ?2 AND kind = 'Deployment')`, label, deploymentID, port, withPort)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	*taken = true
	return nil
}
