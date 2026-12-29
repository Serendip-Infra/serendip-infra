package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// sensitive are the fields whose values must show in no answer, wherever a
// row holds them.
var sensitive = regexp.MustCompile(`(?i)(^|\.)(env|config|settings|params|parameters|traits|data)\.[^.]+$|codeHash$|webhook\.url$|(password|token|apiKey|secretKey|encryptionKey|chatId)$|\.(notes|text|description|report\.summary)$`)

// tokenShaped is text that looks like a credential.
var tokenShaped = regexp.MustCompile(`eyJ[\w-]{10,}\.[\w-]{10,}|\b(?:gh[pousr]_|github_pat_|glpat-|xox[abprs]-|sk-|AKIA|srun_|snode_|sjoin_|hvs\.|s\.[A-Za-z0-9]{24})[\w-]{8,}|-----BEGIN [A-Z ]*PRIVATE KEY`)

// TestActivity_StoreCopy reads the whole activity of a copy of a real store,
// named by SERENDIP_ACTIVITY_STORE, as an Owner, and searches every answer for
// what the store's rows hold and must not show (criterion 5). It changes the
// copy: it's migrated and filled in.
func TestActivity_StoreCopy(t *testing.T) {
	path := os.Getenv("SERENDIP_ACTIVITY_STORE")
	if path == "" {
		t.Skip("SERENDIP_ACTIVITY_STORE names no copy of a store")
	}
	ctx := context.Background()
	db, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.FillActivity(ctx, db); err != nil {
		t.Fatal(err)
	}
	known, listed := knownValues(t, path)
	reader, err := sqlite.OpenReader(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	h := NewServer(db, event.NewInProcessBus(), map[string]string{"key": "search"}, nil, nil, provider.NewRegistry(), nil, WithActivity(sqlite.NewActivity(reader))).Handler
	get := func(path string) []byte {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Authorization", "Bearer key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	leaks := map[string]int{}
	entries, slowest := 0, time.Duration(0)
	for after := ""; ; {
		start := time.Now()
		body := get("/v1/activity?includeSerendip=true&limit=200&after=" + after)
		slowest = max(slowest, time.Since(start))
		var p activityList
		if err := json.Unmarshal(body, &p); err != nil {
			t.Fatal(err)
		}
		for _, e := range p.Entries {
			entries++
			if e.MoreChanges > 0 {
				b := get("/v1/activity/" + e.ID)
				if json.Unmarshal(b, &e) != nil {
					t.Fatal("unreadable entry")
				}
			}
			if s := tokenShaped.FindString(e.Decision + e.Cause + e.Actor); s != "" {
				leaks["a token in "+e.ID]++
			}
			for _, c := range e.Changes {
				for _, v := range []json.RawMessage{c.From, c.To} {
					var s string
					if json.Unmarshal(v, &s) != nil {
						s = string(v)
					}
					if field, bad := known[s]; bad || tokenShaped.MatchString(s) {
						leaks[e.Resource.Kind+" "+c.Field+" shows "+field]++
					}
				}
			}
		}
		if after = p.Next; after == "" {
			break
		}
	}
	t.Logf("%d entries of %d rows, searched for %d values; the slowest page took %v", entries, listed, len(known), slowest)
	// Rows whose time doesn't move on (none are known) would be missed.
	if entries < listed {
		t.Errorf("read %d entries, the store holds %d", entries, listed)
	}
	for l, n := range leaks {
		t.Errorf("%s (%d times)", l, n)
	}
}

// knownValues are the values of the sensitive fields in every row, by where
// they are, and how many rows the activity log has. Short ones say nothing: a
// variable set to "true" isn't a leak elsewhere.
func knownValues(t *testing.T, path string) (map[string]string, int) {
	t.Helper()
	db, err := sqlite.OpenReader(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT kind, coalesce(before, ''), coalesce(after, '') FROM audit_log`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	known, listed := map[string]string{}, 0
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				walk(path+"."+k, x)
			}
		case []any:
			for _, x := range v {
				walk(path, x)
			}
		case string:
			if len(v) >= 8 && sensitive.MatchString(path) {
				known[v] = path
			}
		}
	}
	for rows.Next() {
		var kind string
		docs := make([]string, 2)
		if err := rows.Scan(&kind, &docs[0], &docs[1]); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains([]string{"IncidentConversation", "IncidentMessage"}, kind) {
			listed++
		}
		for _, d := range docs {
			var v any
			if strings.HasPrefix(d, "{") && json.Unmarshal([]byte(d), &v) == nil {
				walk(kind, v)
			}
		}
	}
	return known, listed
}
