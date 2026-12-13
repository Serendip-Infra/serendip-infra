package openchoreo

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// fakePlatformStore answers the logs store's search over the default
// stream from rows, within the asked bounds and size, ordered as the SQL
// asks (newest first, ties by line), recording every request.
type fakePlatformStore struct {
	mu   sync.Mutex
	rows []platformLogRow
	// code, when set, answers 400 with it.
	code int
	sqls []string
	asks []int
}

func (s *fakePlatformStore) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sqls)
}

func (s *fakePlatformStore) serve(t *testing.T) *http.Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.Method != http.MethodPost || r.URL.Path != "/api/default/_search" || r.Header.Get("Authorization") == "" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Query struct {
				SQL       string `json:"sql"`
				StartTime int64  `json:"start_time"`
				EndTime   int64  `json:"end_time"`
				Size      int    `json:"size"`
			} `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.sqls, s.asks = append(s.sqls, body.Query.SQL), append(s.asks, body.Query.Size)
		if s.code != 0 {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": s.code, "message": "no"})
			return
		}
		var out []platformLogRow
		for _, row := range s.rows {
			if row.Timestamp >= body.Query.StartTime && row.Timestamp < body.Query.EndTime {
				out = append(out, row)
			}
		}
		slices.SortStableFunc(out, func(a, b platformLogRow) int {
			if a.Timestamp != b.Timestamp {
				return int(b.Timestamp - a.Timestamp)
			}
			return strings.Compare(a.Log, b.Log)
		})
		if len(out) > body.Query.Size {
			out = out[:body.Query.Size]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"hits": out})
	}))
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}}}
}

var platformNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func platformProvider(t *testing.T, store *fakePlatformStore) *Provider {
	t.Helper()
	var gets int
	var mu sync.Mutex
	c := secretCountingClient(t, &gets, &mu)
	t.Cleanup(func() { forgetStoreAuth(c) })
	p := newProvider(c, func() time.Time { return platformNow })
	p.platform.http = store.serve(t)
	return p
}

var platformSrc = reconcile.PlatformLogSource{
	Partition: "openbao", Instance: "openbao-0", Container: "audit", Phrases: []string{"kv/data/x"},
}

func rowAt(ago time.Duration, log string) platformLogRow {
	return platformLogRow{Timestamp: platformNow.Add(-ago).UnixMicro(), Log: log}
}

func TestPlatformLogSQL(t *testing.T) {
	from, upper := platformNow.Add(-time.Hour), platformNow
	tests := []struct {
		name    string
		src     reconcile.PlatformLogSource
		phrases []string
		want    string
	}{
		{"no phrases", reconcile.PlatformLogSource{Partition: "ns", Instance: "pod-0", Container: "c"}, nil,
			`SELECT _timestamp, log FROM "default" WHERE _timestamp >= ` + itoa(from.UnixMicro()) + ` AND _timestamp <= ` + itoa(upper.UnixMicro()) +
				` AND kubernetes_namespace_name = 'ns' AND kubernetes_pod_name = 'pod-0' AND kubernetes_container_name = 'c'` +
				` ORDER BY _timestamp DESC, log ASC`},
		{"one str_match per phrase, in order", reconcile.PlatformLogSource{Partition: "ns", Instance: "pod-0", Container: "c"}, []string{"a b", "c"},
			`SELECT _timestamp, log FROM "default" WHERE _timestamp >= ` + itoa(from.UnixMicro()) + ` AND _timestamp <= ` + itoa(upper.UnixMicro()) +
				` AND kubernetes_namespace_name = 'ns' AND kubernetes_pod_name = 'pod-0' AND kubernetes_container_name = 'c'` +
				` AND str_match(log, 'a b') AND str_match(log, 'c') ORDER BY _timestamp DESC, log ASC`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := platformLogSQL(tc.src, tc.phrases, from, upper); got != tc.want {
				t.Errorf("SQL =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestCheckPlatformSource(t *testing.T) {
	ok := reconcile.PlatformLogSource{Partition: "ns", Instance: "pod-0", Container: "c"}
	with := func(f func(*reconcile.PlatformLogSource)) reconcile.PlatformLogSource { s := ok; f(&s); return s }
	tests := []struct {
		name    string
		src     reconcile.PlatformLogSource
		phrases []string
		wantErr bool
	}{
		{"plain names and phrases", ok, []string{"kv/data/x", `"a":"b"`}, false},
		{"no phrases", ok, nil, false},
		{"empty partition", with(func(s *reconcile.PlatformLogSource) { s.Partition = "" }), nil, true},
		{"upper-case instance", with(func(s *reconcile.PlatformLogSource) { s.Instance = "Pod" }), nil, true},
		{"container with a quote", with(func(s *reconcile.PlatformLogSource) { s.Container = "c'" }), nil, true},
		{"partition with a space", with(func(s *reconcile.PlatformLogSource) { s.Partition = "a b" }), nil, true},
		{"empty phrase", ok, []string{"x", ""}, true},
		{"phrase with a single quote", ok, []string{"it's"}, true},
		{"phrase with a backslash", ok, []string{`a\b`}, true},
		{"phrase with a newline", ok, []string{"a\nb"}, true},
		{"phrase with a NUL", ok, []string{"a\x00b"}, true},
		{"phrase with a tab", ok, []string{"a\tb"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkPlatformSource(tc.src, tc.phrases); (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestSearchPlatformLogs_Refusals(t *testing.T) {
	tests := []struct {
		name string
		src  reconcile.PlatformLogSource
		q    reconcile.LogQuery
	}{
		{"non-DNS partition", reconcile.PlatformLogSource{Partition: "Bad_NS", Instance: "p", Container: "c"}, reconcile.LogQuery{}},
		{"source phrase with a quote", reconcile.PlatformLogSource{Partition: "ns", Instance: "p", Container: "c", Phrases: []string{"a'b"}}, reconcile.LogQuery{}},
		{"source phrase empty", reconcile.PlatformLogSource{Partition: "ns", Instance: "p", Container: "c", Phrases: []string{""}}, reconcile.LogQuery{}},
		{"query text with a backslash", reconcile.PlatformLogSource{Partition: "ns", Instance: "p", Container: "c"}, reconcile.LogQuery{Text: `a\b`}},
		{"query text with a control character", reconcile.PlatformLogSource{Partition: "ns", Instance: "p", Container: "c"}, reconcile.LogQuery{Text: "a\x01"}},
		{"a bad cursor", reconcile.PlatformLogSource{Partition: "ns", Instance: "p", Container: "c"}, reconcile.LogQuery{Before: "!!"}},
		{"a cursor past maxPlatformSeen", reconcile.PlatformLogSource{Partition: "ns", Instance: "p", Container: "c"},
			reconcile.LogQuery{Before: reconcile.LogCursor{Time: time.Now().Add(-time.Minute), Seen: maxPlatformSeen + 1}.Encode()}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakePlatformStore{}
			p := platformProvider(t, store)
			if _, err := p.SearchPlatformLogs(context.Background(), tc.src, tc.q); err == nil {
				t.Error("err = nil, want a refusal")
			}
			if n := store.requests(); n != 0 {
				t.Errorf("%d requests sent, want none", n)
			}
		})
	}
}

func TestSearchPlatformLogs_Request(t *testing.T) {
	store := &fakePlatformStore{}
	p := platformProvider(t, store)
	src := reconcile.PlatformLogSource{Partition: "openbao", Instance: "openbao-0", Container: "audit", Phrases: []string{"kv/data/x"}}
	from := platformNow.Add(-time.Hour)
	page, err := p.SearchPlatformLogs(context.Background(), src, reconcile.LogQuery{From: from, Text: "read", Limit: 7})
	if err != nil || len(page.Lines) != 0 || page.Next != "" {
		t.Fatalf("page = %+v, %v", page, err)
	}
	want := platformLogSQL(src, []string{"kv/data/x", "read"}, from, platformNow)
	if len(store.sqls) != 1 || store.sqls[0] != want {
		t.Errorf("SQL = %v\nwant %s", store.sqls, want)
	}
	if store.asks[0] != 7 {
		t.Errorf("size = %d, want 7", store.asks[0])
	}
	if len(src.Phrases) != 1 {
		t.Errorf("the source's phrases were changed: %v", src.Phrases)
	}
}

func TestSearchPlatformLogs_Paging(t *testing.T) {
	src := reconcile.PlatformLogSource{Partition: "ns", Instance: "pod-0", Container: "ctr"}
	ctx := context.Background()
	q := func(limit int, before string) reconcile.LogQuery {
		return reconcile.LogQuery{From: platformNow.Add(-time.Hour), Limit: limit, Before: before}
	}
	t.Run("newest first, with instance and container set; a short answer has no next", func(t *testing.T) {
		store := &fakePlatformStore{rows: []platformLogRow{rowAt(3*time.Minute, "old"), rowAt(time.Minute, "new"), rowAt(2*time.Minute, "mid")}}
		page, err := p3(t, store).SearchPlatformLogs(ctx, src, q(10, ""))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, l := range page.Lines {
			got = append(got, l.Line)
			if l.Instance != "pod-0" || l.Container != "ctr" {
				t.Errorf("line %q has instance %q, container %q", l.Line, l.Instance, l.Container)
			}
		}
		if !slices.Equal(got, []string{"new", "mid", "old"}) || page.Next != "" || page.Truncated {
			t.Errorf("lines = %v, next = %q, truncated = %v", got, page.Next, page.Truncated)
		}
		if !page.Lines[0].Time.Equal(platformNow.Add(-time.Minute)) {
			t.Errorf("time = %v", page.Lines[0].Time)
		}
	})
	t.Run("an empty store is an empty, non-nil page", func(t *testing.T) {
		page, err := p3(t, &fakePlatformStore{}).SearchPlatformLogs(ctx, src, q(10, ""))
		if err != nil || page.Lines == nil || len(page.Lines) != 0 || page.Next != "" {
			t.Errorf("page = %+v, %v", page, err)
		}
	})
	t.Run("every page walks all lines once, including ties at one microsecond", func(t *testing.T) {
		var rows []platformLogRow
		var want []string
		// Five lines in one microsecond, then four distinct ones.
		for _, l := range []string{"t-a", "t-b", "t-c", "t-d", "t-e"} {
			rows = append(rows, rowAt(time.Minute, l))
			want = append(want, l)
		}
		for i, l := range []string{"n1", "n2", "n3", "n4"} {
			rows = append(rows, rowAt(time.Duration(i+2)*time.Minute, l))
			want = append(want, l)
		}
		for _, limit := range []int{1, 2, 3, 4, 9, 10} {
			store := &fakePlatformStore{rows: rows}
			p := p3(t, store)
			var got []string
			before := ""
			for range 20 {
				page, err := p.SearchPlatformLogs(ctx, src, q(limit, before))
				if err != nil {
					t.Fatal(err)
				}
				for _, l := range page.Lines {
					got = append(got, l.Line)
				}
				if page.Next == "" {
					break
				}
				before = page.Next
			}
			if !slices.Equal(got, want) {
				t.Errorf("limit %d: lines = %v, want %v", limit, got, want)
			}
		}
	})
	t.Run("a full answer sets next, which skips the tied lines already returned; the size is limit plus seen", func(t *testing.T) {
		store := &fakePlatformStore{rows: []platformLogRow{rowAt(time.Minute, "a"), rowAt(time.Minute, "b"), rowAt(time.Minute, "c"), rowAt(2*time.Minute, "d")}}
		p := p3(t, store)
		first, err := p.SearchPlatformLogs(ctx, src, q(2, ""))
		if err != nil || len(first.Lines) != 2 || first.Next == "" {
			t.Fatalf("first = %+v, %v", first, err)
		}
		cur, err := reconcile.DecodeLogCursor(first.Next)
		if err != nil || cur.Seen != 2 || !cur.Time.Equal(platformNow.Add(-time.Minute)) {
			t.Errorf("cursor = %+v, %v; want 2 seen at -1m", cur, err)
		}
		second, err := p.SearchPlatformLogs(ctx, src, q(2, first.Next))
		if err != nil {
			t.Fatal(err)
		}
		if store.asks[0] != 2 || store.asks[1] != 4 {
			t.Errorf("sizes = %v, want [2 4]", store.asks)
		}
		if len(second.Lines) != 2 || second.Lines[0].Line != "c" || second.Lines[1].Line != "d" {
			t.Errorf("second = %+v, want c then d", second.Lines)
		}
		if second.Next == "" {
			t.Errorf("second answer was full (4 rows asked 4), want a next")
		}
		third, err := p.SearchPlatformLogs(ctx, src, q(2, second.Next))
		if err != nil || len(third.Lines) != 0 || third.Next != "" {
			t.Errorf("third = %+v, %v; want empty and last", third, err)
		}
	})
	t.Run("a cursor past the end of the window is an empty page without a request", func(t *testing.T) {
		store := &fakePlatformStore{rows: []platformLogRow{rowAt(time.Minute, "a")}}
		cur := reconcile.LogCursor{Time: platformNow.Add(-2 * time.Hour), Seen: 0}.Encode()
		page, err := p3(t, store).SearchPlatformLogs(ctx, src, q(5, cur))
		if err != nil || len(page.Lines) != 0 || page.Next != "" || store.requests() != 0 {
			t.Errorf("page = %+v, %v, %d requests", page, err, store.requests())
		}
	})
	t.Run("a cursor in the future is ignored: the first page", func(t *testing.T) {
		store := &fakePlatformStore{rows: []platformLogRow{rowAt(time.Minute, "a")}}
		cur := reconcile.LogCursor{Time: platformNow.Add(time.Hour), Seen: 3}.Encode()
		page, err := p3(t, store).SearchPlatformLogs(ctx, src, q(5, cur))
		if err != nil || len(page.Lines) != 1 || store.asks[0] != 5 {
			t.Errorf("page = %+v, %v, asks %v", page, err, store.asks)
		}
	})
	t.Run("the limit is capped, and defaults when unset", func(t *testing.T) {
		store := &fakePlatformStore{}
		p := p3(t, store)
		for _, l := range []int{0, -1, reconcile.MaxLogQueryLimit + 500} {
			if _, err := p.SearchPlatformLogs(ctx, src, q(l, "")); err != nil {
				t.Fatal(err)
			}
		}
		if want := []int{defaultLogLimit, defaultLogLimit, reconcile.MaxLogQueryLimit}; !slices.Equal(store.asks, want) {
			t.Errorf("sizes = %v, want %v", store.asks, want)
		}
	})
}

func p3(t *testing.T, store *fakePlatformStore) *Provider { return platformProvider(t, store) }

func TestSearchPlatformLogs_StoreAnswers(t *testing.T) {
	src := reconcile.PlatformLogSource{Partition: "ns", Instance: "pod-0", Container: "ctr"}
	ctx := context.Background()
	t.Run("stream not found is an empty page", func(t *testing.T) {
		page, err := p3(t, &fakePlatformStore{code: 20002}).SearchPlatformLogs(ctx, src, reconcile.LogQuery{})
		if err != nil || page.Lines == nil || len(page.Lines) != 0 || page.Next != "" {
			t.Errorf("page = %+v, %v", page, err)
		}
	})
	t.Run("a missing field is an error naming the collector's configuration", func(t *testing.T) {
		_, err := p3(t, &fakePlatformStore{code: 20004}).SearchPlatformLogs(ctx, src, reconcile.LogQuery{})
		if err == nil || !strings.Contains(err.Error(), "log collector") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("another store failure is an error", func(t *testing.T) {
		_, err := p3(t, &fakePlatformStore{code: 99999}).SearchPlatformLogs(ctx, src, reconcile.LogQuery{})
		if err == nil || errors.Is(err, errNoStream) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a line longer than the limit is cut and the page is truncated", func(t *testing.T) {
		long := strings.Repeat("x", reconcile.MaxLogLineBytes+50)
		store := &fakePlatformStore{rows: []platformLogRow{rowAt(time.Minute, long), rowAt(2*time.Minute, "short")}}
		page, err := p3(t, store).SearchPlatformLogs(ctx, src, reconcile.LogQuery{From: platformNow.Add(-time.Hour)})
		if err != nil || len(page.Lines) != 2 {
			t.Fatalf("page = %+v, %v", page, err)
		}
		if len(page.Lines[0].Line) != reconcile.MaxLogLineBytes || page.Lines[1].Line != "short" || !page.Truncated {
			t.Errorf("lengths %d, %q, truncated %v", len(page.Lines[0].Line), page.Lines[1].Line, page.Truncated)
		}
	})
	t.Run("a line exactly at the limit is not cut", func(t *testing.T) {
		store := &fakePlatformStore{rows: []platformLogRow{rowAt(time.Minute, strings.Repeat("x", reconcile.MaxLogLineBytes))}}
		page, err := p3(t, store).SearchPlatformLogs(ctx, src, reconcile.LogQuery{From: platformNow.Add(-time.Hour)})
		if err != nil || page.Truncated || len(page.Lines[0].Line) != reconcile.MaxLogLineBytes {
			t.Errorf("page truncated = %v, %v", page.Truncated, err)
		}
	})
}
