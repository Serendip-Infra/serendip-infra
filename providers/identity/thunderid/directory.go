package thunderid

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The directory reads ThunderID's management API through a port-forward
// (kubernetes.Client.ServiceDialer), the one channel that keeps the
// Authorization header (ADR 0015; specs/018-agent-manager-poc plan.md
// decisions 2-4),
// with serendipd's own credential (credential.go). people.go and groups.go
// write through the same channel.

const (
	// pageSize is the largest page ThunderID 1.0.1 serves.
	pageSize = 100
	// maxScanned bounds how many people or groups one search reads. The
	// management API filters by exact match only, so substring search
	// pages through the directory itself.
	maxScanned = 1000
	// maxResults bounds what one search returns.
	maxResults = 50
	// tokenSlack renews the token this long before it expires.
	tokenSlack = time.Minute
	// fallbackTokenLife is assumed when the token response has no
	// expires_in.
	fallbackTokenLife = 5 * time.Minute
)

// tunnelBase is the in-tunnel origin: the dialer ignores the address, so
// the host only names the request.
const tunnelBase = "http://thunderid"

// Directory is the Identity capability's identity.Directory for ThunderID.
// Safe for concurrent use.
type Directory struct {
	client *kubernetes.Client
	issuer string
	cred   *Credential
	hc     *http.Client
	now    func() time.Time

	loginMu sync.Mutex // one login at a time
	mu      sync.Mutex
	token   string
	expiry  time.Time
	// controls is who controls ThunderID, read at controlsAt (groups.go).
	controls   map[string]bool
	controlsAt time.Time

	// around has the groups each group is directly inside of, read at
	// aroundAt under nesting (groups.go).
	nesting  sync.Mutex
	around   map[string][]groupDoc
	aroundAt time.Time

	// editing (a one-slot semaphore, so a wait honours its context) keeps
	// two callers from changing a person at once: ThunderID replaces all
	// that's kept of them.
	editing chan struct{}
}

var _ identity.Directory = (*Directory)(nil)

// NewDirectory returns a Directory reaching ThunderID through client. issuer
// is the public issuer URL, where the administrator can sign in should cred
// have to be made. It does no I/O.
func NewDirectory(client *kubernetes.Client, cred *Credential, issuer string) *Directory {
	return &Directory{
		client:  client,
		issuer:  issuer,
		cred:    cred,
		hc:      managementClient(client),
		now:     time.Now,
		editing: make(chan struct{}, 1),
	}
}

type userPage struct {
	TotalResults int `json:"totalResults"`
	Users        []struct {
		ID         string         `json:"id"`
		Attributes map[string]any `json:"attributes"`
	} `json:"users"`
}

type groupPage struct {
	TotalResults int `json:"totalResults"`
	Groups       []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"groups"`
}

// People searches people by username, name, given and family name, and
// email.
func (d *Directory) People(ctx context.Context, query string) (identity.DirectoryResult, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	var res identity.DirectoryResult
	for offset := 0; ; offset += pageSize {
		var page userPage
		if err := d.get(ctx, fmt.Sprintf("/users?limit=%d&offset=%d", pageSize, offset), &page, false); err != nil {
			return identity.DirectoryResult{}, err
		}
		for _, u := range page.Users {
			attr := func(k string) string { s, _ := u.Attributes[k].(string); return s }
			name := firstNonEmpty(attr("username"), attr("name"), attr("email"), u.ID)
			if q == "" || containsFold(q, attr("username"), attr("name"), attr("given_name"), attr("family_name"), attr("email")) {
				if !add(&res, identity.DirectoryEntry{ID: u.ID, Name: name}) {
					return res, nil
				}
			}
		}
		if done(&res, offset, len(page.Users), page.TotalResults) {
			return res, nil
		}
	}
}

// Groups searches groups by name.
func (d *Directory) Groups(ctx context.Context, query string) (identity.DirectoryResult, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	var res identity.DirectoryResult
	for offset := 0; ; offset += pageSize {
		var page groupPage
		if err := d.get(ctx, fmt.Sprintf("/groups?limit=%d&offset=%d", pageSize, offset), &page, false); err != nil {
			return identity.DirectoryResult{}, err
		}
		for _, g := range page.Groups {
			name := html.UnescapeString(g.Name)
			if q == "" || containsFold(q, name) {
				if !add(&res, identity.DirectoryEntry{ID: g.ID, Name: name}) {
					return res, nil
				}
			}
		}
		if done(&res, offset, len(page.Groups), page.TotalResults) {
			return res, nil
		}
	}
}

// GroupsOf returns subject's groups and the groups around those, as ThunderID
// puts them in tokens. Unlike GroupsOfPerson it doesn't ask who controls
// ThunderID.
func (d *Directory) GroupsOf(ctx context.Context, subject string) ([]identity.DirectoryEntry, error) {
	groups, err := d.groupsOf(ctx, subject)
	if err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return nil, nil
	}
	around, err := d.groupsAround(ctx)
	if err != nil {
		return nil, err
	}
	var in []identity.DirectoryEntry
	seen := map[string]bool{}
	for len(groups) > 0 {
		g := groups[0]
		groups = groups[1:]
		if seen[g.ID] {
			continue
		}
		seen[g.ID] = true
		in = append(in, identity.DirectoryEntry{ID: g.ID, Name: html.UnescapeString(g.Name)})
		groups = append(groups, around[g.ID]...)
	}
	return in, nil
}

// get GETs path from the management API into out. Every failure wraps
// reconcile.ErrProviderNotReady, keeping its cause, except a 404 when
// want404 is set, which is returned as a *statusError for the caller to
// inspect.
func (d *Directory) get(ctx context.Context, path string, out any, want404 bool) error {
	err := d.call(ctx, http.MethodGet, path, nil, out)
	if code := refusal(err); code != 0 && !(want404 && code == http.StatusNotFound) {
		return fmt.Errorf("%w: thunderid directory: %w", reconcile.ErrProviderNotReady, err)
	}
	return err
}

// call makes one management call, logging in first if needed and once more
// if the cached token is refused. ThunderID refusing what was asked (400,
// 404 or 409) is answered as a plain *statusError; every other failure wraps
// reconcile.ErrProviderNotReady, keeping its cause.
func (d *Directory) call(ctx context.Context, method, path string, body, out any) error {
	for attempt := 0; ; attempt++ {
		token, err := d.managementToken(ctx)
		if err != nil {
			return err
		}
		err = callJSON(ctx, d.hc, method, tunnelBase+path, token, body, out)
		var se *statusError
		switch {
		case err == nil:
			return nil
		case errors.As(err, &se) && se.code == http.StatusUnauthorized && attempt == 0:
			d.forget(token)
			continue
		case errors.As(err, &se) && (se.code == http.StatusBadRequest || se.code == http.StatusNotFound || se.code == http.StatusConflict):
			return se
		default:
			return fmt.Errorf("%w: thunderid directory: %w", reconcile.ErrProviderNotReady, err)
		}
	}
}

// refusal is the status of a call that ThunderID refused, 0 for any other
// error or none.
func refusal(err error) int {
	var se *statusError
	if errors.As(err, &se) && !errors.Is(err, reconcile.ErrProviderNotReady) {
		return se.code
	}
	return 0
}

// managementToken returns a cached management token, logging in when there
// is none or it is about to expire.
func (d *Directory) managementToken(ctx context.Context) (string, error) {
	if tok, ok := d.cached(); ok {
		return tok, nil
	}
	d.loginMu.Lock()
	defer d.loginMu.Unlock()
	if tok, ok := d.cached(); ok { // another caller logged in meanwhile
		return tok, nil
	}
	tok, life, err := d.cred.token(ctx, tunnelBase, noRedirects(d.hc), []string{d.issuer})
	if err != nil {
		return "", fmt.Errorf("%w: thunderid directory: %w", reconcile.ErrProviderNotReady, err)
	}
	if life <= 0 {
		life = fallbackTokenLife
	}
	// Renew tokenSlack early; a token too short-lived for that is kept for
	// half its life, so it is still reused rather than logging in per call.
	keep := life - tokenSlack
	if life <= 2*tokenSlack {
		keep = life / 2
	}
	d.mu.Lock()
	d.token, d.expiry = tok, d.now().Add(keep)
	d.mu.Unlock()
	return tok, nil
}

func (d *Directory) cached() (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.token, d.token != "" && d.now().Before(d.expiry)
}

// forget drops token if it is still the cached one.
func (d *Directory) forget(token string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.token == token {
		d.token = ""
	}
}

// add appends e to res unless res is full, in which case it marks res
// truncated and reports false, ending the search.
func add(res *identity.DirectoryResult, e identity.DirectoryEntry) bool {
	if len(res.Items) == maxResults {
		res.Truncated = true
		return false
	}
	res.Items = append(res.Items, e)
	return true
}

// done reports whether a search has read everything it will: the last
// page, or maxScanned entries, which marks res truncated when more remain.
func done(res *identity.DirectoryResult, offset, n, total int) bool {
	switch {
	case lastPage(offset, n, total):
		return true
	case offset+n >= maxScanned:
		res.Truncated = true
		return true
	}
	return false
}

// lastPage reports whether a page of n entries at offset was the last. A
// response without totalResults is taken as complete only once a page
// comes back short.
func lastPage(offset, n, total int) bool {
	if total > 0 {
		return n == 0 || offset+n >= total
	}
	return n < pageSize
}

func containsFold(q string, fields ...string) bool {
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
