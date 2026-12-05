package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// maxSessions bounds the conversation → session map; the oldest go first.
const maxSessions = 500

// sessionMap keeps which Claude Code session answers each conversation,
// so a later turn resumes it (plan decision 7). It lives in the watcher's
// folder, which only its owner can open; it holds IDs, never text.
type sessionMap struct {
	mu   sync.Mutex
	path string
}

type sessionEntry struct {
	Session string    `json:"session"`
	Used    time.Time `json:"used"`
}

func (m *sessionMap) load() (map[string]sessionEntry, error) {
	b, err := os.ReadFile(m.path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]sessionEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]sessionEntry{}
	if err := json.Unmarshal(b, &out); err != nil {
		// A damaged map only costs resumes: start again.
		return map[string]sessionEntry{}, nil
	}
	return out, nil
}

// get is conversation's session, if one answered it here before.
func (m *sessionMap) get(conversation string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all, err := m.load()
	if err != nil {
		return "", false
	}
	e, ok := all[conversation]
	return e.Session, ok && e.Session != ""
}

// put records conversation's session.
func (m *sessionMap) put(conversation, session string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	all, err := m.load()
	if err != nil {
		return err
	}
	all[conversation] = sessionEntry{Session: session, Used: now.UTC()}
	if len(all) > maxSessions {
		keys := make([]string, 0, len(all))
		for k := range all {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, func(a, b string) int { return all[a].Used.Compare(all[b].Used) })
		for _, k := range keys[:len(all)-maxSessions] {
			delete(all, k)
		}
	}
	b, err := json.Marshal(all)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(m.path), "sessions-*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), m.path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// watcherDir is the watcher's own folder in the CLI's config folder:
// owner-only, holding the session map and claude's working folder (empty,
// so a run picks up no project's files, and fixed, so --resume finds
// Claude Code's sessions).
func watcherDir(configDir string) (string, string, error) {
	dir := filepath.Join(configDir, "watcher")
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return "", "", err
	}
	for _, d := range []string{dir, work} {
		if err := makePrivate(d); err != nil {
			return "", "", err
		}
	}
	return dir, work, nil
}
