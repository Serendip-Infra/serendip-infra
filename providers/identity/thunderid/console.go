package thunderid

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SetupConsoleAddress names, for Activity, what the keeper takes away: the
// address of a Console that never closed.
const SetupConsoleAddress = "a private console's address, left behind"

// localConsole matches the redirects Console registers.
var localConsole = regexp.MustCompile(`^http://localhost:[0-9]+/console$`)

// maxConsoleBody bounds an answer that's rewritten: settings, not data.
const maxConsoleBody = 1 << 20

// Console serves ThunderID's own console on the operator's machine only (spec
// 040 plan decision 12): the console's API is closed on the public address,
// and stays so. Every request goes through a port-forward to ThunderID, with
// the public address in its answers replaced by the local one, as tried in
// specs/040-people-and-sign-in/testdata/trials/tunnel.py.
//
// ThunderID signs people in there only at an address it knows. Allow registers
// this one, Close takes it away, and the keeper does (setup.go) when Close
// never ran. Should the keeper look while the console is open, the next
// sign-in registers it again.
type Console struct {
	http   *HTTPS
	issuer string
	// public is ThunderID's own origin, local the one served here.
	public, local *url.URL
	record        SetupRecorder
	proxy         *httputil.ReverseProxy
}

// NewConsole returns the console at http://localhost:port, for a listener
// that only this machine reaches. It changes nothing before Allow.
func NewConsole(ctx context.Context, d *Deployer, port int, record SetupRecorder) (*Console, error) {
	issuer, err := d.InstalledIssuer(ctx)
	if err != nil {
		return nil, err
	}
	if issuer == "" {
		return nil, errors.New("thunderid: it isn't installed yet")
	}
	return newConsole(NewHTTPS(d, HTTPSOptions{}), issuer, port, record, &http.Transport{
		DialContext:     d.client.ServiceDialer(Namespace, ServiceName, ServicePort),
		IdleConnTimeout: 30 * time.Second, MaxConnsPerHost: 8, MaxIdleConnsPerHost: 8,
		DisableCompression: true,
	})
}

func newConsole(h *HTTPS, issuer string, port int, record SetupRecorder, rt http.RoundTripper) (*Console, error) {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("thunderid: its address %q isn't a URL", issuer)
	}
	c := &Console{http: h, issuer: issuer, record: record,
		public: &url.URL{Scheme: u.Scheme, Host: u.Host},
		local:  &url.URL{Scheme: "http", Host: "localhost:" + strconv.Itoa(port)}}
	c.proxy = &httputil.ReverseProxy{Rewrite: c.request, ModifyResponse: c.answer, Transport: rt,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil {
				log.Printf("thunderid: console: %s %s: %v", r.Method, r.URL.Path, err)
			}
			http.Error(w, "ThunderID didn't answer; the command's output says why", http.StatusBadGateway)
		}}
	return c, nil
}

// URL is where a browser on this machine opens the console.
func (c *Console) URL() string { return c.local.String() + "/console" }

// Allow has ThunderID sign people in at this address. It writes nothing when
// that's so already.
func (c *Console) Allow(ctx context.Context) error {
	found := false
	err := c.edit(ctx, "added", func(cfg map[string]any) bool {
		found = true
		return addURI(cfg, "redirectUris", c.URL())
	})
	if err == nil && !found {
		return errors.New("thunderid: its console's client, " + consoleClientID + ", is gone")
	}
	return err
}

// Close takes back what Allow did.
func (c *Console) Close(ctx context.Context) error {
	if c.URL() == c.issuer+"/console" {
		return nil // ThunderID's own
	}
	return c.edit(ctx, "removed", func(cfg map[string]any) bool { return removeURI(cfg, "redirectUris", []string{c.URL()}) })
}

// edit records the address and what becomes of it.
func (c *Console) edit(ctx context.Context, how string, edit func(cfg map[string]any) bool) error {
	return c.http.managing(ctx, []string{c.issuer}, func(hc *http.Client, token string) error {
		return recordedStep(ctx, c.record, "the private console's address "+c.URL()+", "+how, func(begin func() error) (bool, error) {
			return editConsoleClient(ctx, c.http.base, hc, token, begin, edit)
		})
	})
}

// ServeHTTP answers this machine's browser. Another name in Host is a page
// that had its own name lead here, and another Origin is some other page: both
// are refused.
func (c *Console) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != c.local.Host {
		http.Error(w, "open "+c.URL(), http.StatusMisdirectedRequest)
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != c.local.String() {
		http.Error(w, "only for ThunderID's console", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/" {
		http.Redirect(w, r, c.URL(), http.StatusFound)
		return
	}
	if r.URL.Path == "/oauth2/authorize" {
		if err := c.Allow(r.Context()); err != nil {
			log.Printf("thunderid: console: ThunderID may refuse this sign-in, as its address couldn't be registered: %v", err)
		}
	}
	c.proxy.ServeHTTP(w, r)
}

func (c *Console) request(r *httputil.ProxyRequest) {
	r.Out.URL.Scheme, r.Out.URL.Host = "http", "thunderid" // the dialer ignores it
	r.Out.Host = c.public.Host
	r.Out.Header.Del("Accept-Encoding")
	if r.Out.Header.Get("Origin") != "" {
		r.Out.Header.Set("Origin", c.public.String())
	}
}

var (
	// issuerField is the issuer in a discovery document.
	issuerField = regexp.MustCompile(`"issuer"\s*:\s*"[^"]*"`)
	// resourceField is what the console asks for access to, in its settings.
	// The chart derives it from the public address, which isn't what the
	// install registered (systemResource): sign-in then ends in invalid_target.
	resourceField = regexp.MustCompile(`resource_identifier:\s*"[^"]*"`)
)

func (c *Console) answer(r *http.Response) error {
	// It would hold for everything on this machine's localhost.
	r.Header.Del("Strict-Transport-Security")
	if v := r.Header.Get("Content-Security-Policy"); v != "" {
		r.Header.Set("Content-Security-Policy", strings.ReplaceAll(v, c.public.String(), c.local.String()))
	}
	if l, err := url.Parse(r.Header.Get("Location")); err == nil && l.Hostname() != "" && l.Hostname() == c.public.Hostname() {
		l.Scheme, l.Host = c.local.Scheme, c.local.Host
		r.Header.Set("Location", l.String())
	}
	discovery := strings.HasPrefix(r.Request.URL.Path, "/.well-known/")
	if !discovery && !strings.HasSuffix(r.Request.URL.Path, "/config.js") {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, maxConsoleBody+1))
	r.Body.Close()
	if err != nil {
		return err
	}
	if len(b) > maxConsoleBody {
		return fmt.Errorf("%s is too long", r.Request.URL.Path)
	}
	issuer := issuerField.Find(b)
	b = bytes.ReplaceAll(b, []byte(c.public.String()), []byte(c.local.String()))
	if discovery && issuer != nil {
		// Tokens name the public one.
		b = issuerField.ReplaceAllLiteral(b, issuer)
	}
	if !discovery {
		b = resourceField.ReplaceAllLiteral(b, []byte(`resource_identifier: "`+systemResource+`"`))
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	r.Header.Set("Content-Length", strconv.Itoa(len(b)))
	return nil
}

// editConsoleClient lets edit change the CONSOLE client's configuration, with
// begin called before a write, and answers whether it wrote. No such client
// is nothing to do.
func editConsoleClient(ctx context.Context, base string, hc *http.Client, token string, begin func() error, edit func(cfg map[string]any) bool) (bool, error) {
	id, err := findApplication(ctx, base, hc, token, consoleClientID)
	if err != nil || id == "" {
		return false, err
	}
	var refused error
	wrote := false
	err = editClient(ctx, base, hc, token, id, consoleClientID, func(cfg map[string]any) bool {
		if !edit(cfg) {
			return false
		}
		refused = begin()
		wrote = refused == nil
		return wrote
	})
	return wrote && err == nil, errors.Join(refused, err)
}

// dropLocalConsoles takes away the addresses that a Console which never ended
// properly left behind.
func dropLocalConsoles(ctx context.Context, base string, hc *http.Client, token, issuer string, begin func() error) (bool, error) {
	return editConsoleClient(ctx, base, hc, token, begin, func(cfg map[string]any) bool {
		var left []string
		uris, _ := cfg["redirectUris"].([]any)
		for _, u := range uris {
			if s, _ := u.(string); localConsole.MatchString(s) && s != issuer+"/console" && !slices.Contains(left, s) {
				left = append(left, s)
			}
		}
		return len(left) > 0 && removeURI(cfg, "redirectUris", left)
	})
}
