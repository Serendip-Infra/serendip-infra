package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// PlatformNames keeps the name each resource's object has on the
// application platform (spec 035 item 51), over migration 0023's table. It
// holds them all in memory: a name is asked for on every pass, and one that
// couldn't be read must never look like one that isn't there.
type PlatformNames struct {
	db *sql.DB

	giving sync.Mutex // one name at a time; mu isn't held while it's stored

	mu    sync.RWMutex
	names map[string]string
}

// LoadPlatformNames reads the names given so far.
func LoadPlatformNames(ctx context.Context, db *sql.DB) (*PlatformNames, error) {
	rows, err := db.QueryContext(ctx, `SELECT resource_id, name FROM platform_name`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: read the platform names: %w", err)
	}
	defer rows.Close()
	p := &PlatformNames{db: db, names: map[string]string{}}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("sqlite: read the platform names: %w", err)
		}
		p.names[id] = name
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: read the platform names: %w", err)
	}
	return p, nil
}

// Of is the name given to the resource, or "" when it has none: it's from
// before names were given, or nothing of it was ever made on the platform.
func (p *PlatformNames) Of(id string) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.names[id]
}

func (p *PlatformNames) know(id, name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.names[id] = name
}

// The code at a name's end starts this long, and grows when it's taken.
const minCode = 4

// Give names the resource after itself, once: its name, cut to fit within
// longest, and a code no other has. word stands in front of a name that
// can't start one. A resource that has a name, or is gone, is left alone.
//
// The code is what tells names apart, also inside a longer one made of two
// ("web-4139-test-91c0"), whatever people call their apps.
func (p *PlatformNames) Give(ctx context.Context, id, word string, longest int) error {
	p.giving.Lock()
	defer p.giving.Unlock()
	p.mu.RLock()
	_, ok := p.names[id] // "" is a name too: the derived one, from before names
	p.mu.RUnlock()
	if ok {
		return nil
	}
	// One stored by a write that looked failed (stopped as it committed).
	var had string
	switch err := p.db.QueryRowContext(ctx, `SELECT name FROM platform_name WHERE resource_id = ?`, id).Scan(&had); {
	case err == nil:
		p.know(id, had)
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("sqlite: name %s on the platform: %w", id, err)
	}
	var own string
	switch err := p.db.QueryRowContext(ctx, `SELECT name FROM resources WHERE id = ?`, id).Scan(&own); {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("sqlite: name %s on the platform: %w", id, err)
	}
	sum := sha256.Sum256([]byte(id))
	hash := hex.EncodeToString(sum[:])
	for n := minCode; n <= longest-2; n++ {
		name := readable(own, word, longest-1-n) + "-" + hash[:n]
		res, err := p.db.ExecContext(ctx, `INSERT INTO platform_name (resource_id, name, code) VALUES (?, ?, ?) ON CONFLICT (code) DO NOTHING`, id, name, hash[:n])
		if err != nil {
			return fmt.Errorf("sqlite: name %s on the platform: %w", id, err)
		}
		if added, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("sqlite: name %s on the platform: %w", id, err)
		} else if added == 1 {
			p.know(id, name)
			return nil
		}
	}
	return fmt.Errorf("sqlite: name %s on the platform: every code is taken", id)
}

// readable is name as a DNS label of at most n characters that starts with
// a letter and doesn't end with a hyphen.
func readable(name, word string, n int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		s = word
	} else if s[0] < 'a' {
		s = word + "-" + s
	}
	return strings.TrimRight(s[:min(len(s), n)], "-")
}
