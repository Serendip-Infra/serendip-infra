// Package imageinfo reads from a container image's registry which ports
// the image says it listens on (spec 035 item 48), standard library only.
//
// It speaks the OCI distribution protocol, a public one, without signing
// in: an image that needs credentials is Unreadable. Someone may type any
// image name, so every connection is HTTPS and goes through the same
// address check as notifications: loopback, private networks and the
// cluster's own addresses, public ones too, are refused, and nothing says
// which of them was tried (RP-348 has what's left).
package imageinfo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/serendip-infra/serendip-infra/core/notify"
)

var (
	// ErrInvalid is a name that can't be an image's.
	ErrInvalid = errors.New("imageinfo: not an image name")
	// ErrNotFound is a registry's answer that it has no such image.
	ErrNotFound = errors.New("imageinfo: no such image")
	// ErrUnreadable is every other failure: it needs signing in (or, as
	// some registries say it, doesn't exist), or can't be reached.
	ErrUnreadable = errors.New("imageinfo: the image can't be read")
)

const (
	timeout   = 6 * time.Second
	maxBody   = 4 << 20
	cacheFor  = 10 * time.Minute
	maxCached = 256
	maxAtOnce = 4
	// maxPorts are kept: more than any real image lists.
	maxPorts = 16

	// A name without a registry is on this one, under library/ when it
	// has one part. The reference format's default.
	defaultHost   = "registry-1.docker.io"
	defaultPrefix = "library/"
)

var (
	repoRE   = regexp.MustCompile(`^[a-z0-9]+(?:(?:\.|_|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:\.|_|__|-+)[a-z0-9]+)*)*$`)
	tagRE    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	digestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	hostRE   = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?(?::[0-9]{1,5})?$`)
	paramRE  = regexp.MustCompile(`([a-z]+)="([^"]*)"`)
)

const manifestTypes = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

type reference struct{ host, repo, ref string }

func parse(image string) (reference, error) {
	name, digest, pinned := strings.Cut(strings.TrimSpace(image), "@")
	if len(name) > 512 || pinned && !digestRE.MatchString(digest) {
		return reference{}, ErrInvalid
	}
	out := reference{host: defaultHost, ref: "latest"}
	if first, rest, ok := strings.Cut(name, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		if !hostRE.MatchString(first) {
			return reference{}, ErrInvalid
		}
		name = rest
		if first != "docker.io" && first != "index.docker.io" {
			out.host = first
		}
	}
	if i := strings.LastIndexByte(name, ':'); i >= 0 {
		name, out.ref = name[:i], name[i+1:]
	}
	if !repoRE.MatchString(name) || !tagRE.MatchString(out.ref) {
		return reference{}, ErrInvalid
	}
	if pinned {
		out.ref = digest
	}
	if out.host == defaultHost && !strings.Contains(name, "/") {
		name = defaultPrefix + name
	}
	out.repo = name
	return out, nil
}

// Reader reads images' ports, and remembers what it read for a while.
type Reader struct {
	client *http.Client
	slots  chan struct{}
	now    func() time.Time

	mu     sync.Mutex
	cached map[string]cachedPorts
}

type cachedPorts struct {
	ports []int32
	at    time.Time
}

// New returns a Reader that connects to public addresses only, and to none
// of the cluster's own, which check is kept told of. Until it knows them it
// connects to nothing.
func New(check *notify.Checker) *Reader {
	dialer := &net.Dialer{Timeout: timeout, Control: func(_, address string, _ syscall.RawConn) error {
		at, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if !check.Known() {
			return errors.New("the cluster's own addresses aren't known yet")
		}
		return check.CheckAddr(at.Addr(), false)
	}}
	return newReader(&http.Transport{Proxy: nil, DialContext: dialer.DialContext, ForceAttemptHTTP2: true, TLSHandshakeTimeout: timeout,
		ResponseHeaderTimeout: timeout, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second})
}

func newReader(t http.RoundTripper) *Reader {
	return &Reader{now: time.Now, slots: make(chan struct{}, maxAtOnce), cached: map[string]cachedPorts{},
		client: &http.Client{Transport: t, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if r.URL.Scheme != "https" || len(via) > 4 {
				return ErrUnreadable
			}
			return nil
		}}}
}

// Ports are the TCP ports image says it listens on, lowest first; none
// when it doesn't say.
func (r *Reader) Ports(ctx context.Context, image string) ([]int32, error) {
	ref, err := parse(image)
	if err != nil {
		return nil, err
	}
	key := ref.host + "/" + ref.repo + "@" + ref.ref
	r.mu.Lock()
	hit, ok := r.cached[key]
	r.mu.Unlock()
	if ok && r.now().Sub(hit.at) < cacheFor {
		return slices.Clone(hit.ports), nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", ErrUnreadable, ctx.Err())
	}
	ports, err := r.read(ctx, ref)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.cached) >= maxCached {
		clear(r.cached)
	}
	r.cached[key] = cachedPorts{ports: ports, at: r.now()}
	return slices.Clone(ports), nil
}

type descriptor struct {
	Digest   string `json:"digest"`
	Platform struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
	} `json:"platform"`
}

func (r *Reader) read(ctx context.Context, ref reference) ([]int32, error) {
	var m struct {
		Manifests []descriptor `json:"manifests"`
		Config    descriptor   `json:"config"`
	}
	token, err := r.get(ctx, ref, "manifests/"+ref.ref, "", &m)
	if err != nil {
		return nil, err
	}
	if len(m.Manifests) > 0 {
		// One per platform; they say the same ports.
		i := slices.IndexFunc(m.Manifests, func(d descriptor) bool { return d.Platform.OS == "linux" && d.Platform.Architecture == "amd64" })
		if i < 0 {
			i = slices.IndexFunc(m.Manifests, func(d descriptor) bool { return d.Platform.OS == "linux" })
		}
		if i < 0 || !digestRE.MatchString(m.Manifests[i].Digest) {
			return nil, errors.New("no image for Linux")
		}
		one := m.Manifests[i].Digest
		m.Manifests = nil
		if token, err = r.get(ctx, ref, "manifests/"+one, token, &m); err != nil {
			return nil, err
		}
	}
	if !digestRE.MatchString(m.Config.Digest) {
		return nil, errors.New("the manifest names no configuration")
	}
	var config struct {
		Config struct {
			ExposedPorts map[string]struct{} `json:"ExposedPorts"`
		} `json:"config"`
	}
	if _, err := r.get(ctx, ref, "blobs/"+m.Config.Digest, token, &config); err != nil {
		return nil, err
	}
	ports := []int32{}
	for p := range config.Config.ExposedPorts {
		number, proto, _ := strings.Cut(p, "/")
		n, err := strconv.ParseUint(number, 10, 16)
		if err != nil || n == 0 || proto != "" && proto != "tcp" {
			continue
		}
		ports = append(ports, int32(n))
	}
	slices.Sort(ports)
	return slices.Clone(ports[:min(len(ports), maxPorts)]), nil
}

// get reads one document of ref's repository into out, with an anonymous
// token when the registry asks for one. It returns the token to go on with.
func (r *Reader) get(ctx context.Context, ref reference, path, token string, out any) (string, error) {
	target := "https://" + ref.host + "/v2/" + ref.repo + "/" + path
	resp, body, err := r.fetch(ctx, target, token)
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusUnauthorized && token == "" {
		if token, err = r.anonymous(ctx, ref, resp.Header.Get("WWW-Authenticate")); err != nil {
			return "", err
		}
		if resp, body, err = r.fetch(ctx, target, token); err != nil {
			return "", err
		}
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", ErrNotFound
	default:
		return "", fmt.Errorf("the registry answered %d", resp.StatusCode)
	}
	if _, digest, ok := strings.Cut(path, "/"); ok && digestRE.MatchString(digest) {
		if sum := sha256.Sum256(body); "sha256:"+hex.EncodeToString(sum[:]) != digest {
			return "", errors.New("the registry sent something else than what was asked for")
		}
	}
	return token, json.Unmarshal(body, out)
}

// anonymous asks for the token the registry's challenge names, as nobody.
func (r *Reader) anonymous(ctx context.Context, ref reference, challenge string) (string, error) {
	scheme, rest, _ := strings.Cut(challenge, " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return "", errors.New("the registry needs signing in")
	}
	said := map[string]string{}
	for _, m := range paramRE.FindAllStringSubmatch(rest, -1) {
		said[m[1]] = m[2]
	}
	realm, err := url.Parse(said["realm"])
	if err != nil || realm.Scheme != "https" || realm.Host == "" || realm.User != nil {
		return "", errors.New("the registry's sign-in address can't be used")
	}
	q := realm.Query()
	if said["service"] != "" {
		q.Set("service", said["service"])
	}
	q.Set("scope", "repository:"+ref.repo+":pull")
	realm.RawQuery = q.Encode()
	resp, body, err := r.fetch(ctx, realm.String(), "")
	if err != nil {
		return "", err
	}
	var got struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &got) != nil || got.Token+got.AccessToken == "" {
		return "", errors.New("the registry needs signing in")
	}
	if got.Token == "" {
		return got.AccessToken, nil
	}
	return got.Token, nil
}

func (r *Reader) fetch(ctx context.Context, target, token string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", manifestTypes+", application/json, */*;q=0.1")
	req.Header.Set("User-Agent", "serendip")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err == nil && len(body) > maxBody {
		err = errors.New("the answer is too large")
	}
	return resp, body, err
}
