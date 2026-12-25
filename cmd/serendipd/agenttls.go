package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// The agent channel over TLS (spec 034 plan decision 9). Its certificate,
// serendip-agent-channel, comes from the internal CA whatever the HTTPS
// setting (the HTTPS reconciler issues it) and names SERENDIP_AGENT_ADDR's
// host. serendipd reads the key pair from its Secret every keyPairEvery,
// as for the console, and the channel serves nothing until it has one.

// sniffTimeout bounds the wait for a new connection's first byte.
const sniffTimeout = api.ReadHeaderTimeout

// tlsHandshakeRecord is the first byte of a TLS connection: a handshake
// record.
const tlsHandshakeRecord = 0x16

// The agent channel's readiness reasons (GET /v1/readiness).
const (
	agentReasonStarting       = "Starting"
	agentReasonNoCluster      = "NoCluster"
	agentReasonNotIssued      = "CertificateNotIssued"
	agentReasonKeyPairInvalid = "KeyPairInvalid"
	agentReasonReadFailed     = "ReadFailed"
	agentReasonExpired        = "CertificateExpired"
	agentReasonServing        = "Serving"
)

// agentKeyPair is the key pair the channel serves.
type agentKeyPair struct {
	// version is its Secret's resourceVersion, or without one the PEM's
	// SHA-256: unchanged means the same pair.
	version string
	cert    *tls.Certificate
	trust   api.AgentTrust
	// sha256 is the leaf's fingerprint, lower-case hex, for the log.
	sha256 string
}

// agentTLS is the agent channel's TLS: the key pair it serves, what the
// API prints and hands out from it (the key's pin, the CA), and its
// readiness.
type agentTLS struct {
	// host is the name the certificate must carry: SERENDIP_AGENT_ADDR's.
	host string
	ref  reconcile.SecretRef
	// read and ca are nil without a cluster: then nothing is served.
	read  func(context.Context, reconcile.SecretRef) (keyPairSecret, error)
	ca    func(context.Context) ([]byte, error)
	every time.Duration
	now   func() time.Time

	pair      atomic.Pointer[agentKeyPair]
	first     chan struct{}
	firstOnce sync.Once

	mu      sync.Mutex
	ready   provider.Readiness
	problem string
}

func newAgentTLS(host string, ref reconcile.SecretRef, read func(context.Context, reconcile.SecretRef) (keyPairSecret, error),
	ca func(context.Context) ([]byte, error)) *agentTLS {
	a := &agentTLS{host: host, ref: ref, read: read, ca: ca, every: keyPairEvery, now: time.Now, first: make(chan struct{})}
	a.ready = provider.Readiness{Reason: agentReasonStarting, Message: "the agent channel waits for serendipd to start (and for a restore's review)", Since: a.now().UTC()}
	return a
}

// Trust is what the channel serves now (api.AgentChannel.Trust): nothing
// while its certificate has ended, which the script's download and the
// agent would refuse after the pin passed.
func (a *agentTLS) Trust() (api.AgentTrust, bool) {
	if p := a.pair.Load(); p != nil && a.now().Before(p.cert.Leaf.NotAfter) {
		return p.trust, true
	}
	return api.AgentTrust{}, false
}

// Readiness is the channel's entry in GET /v1/readiness.
func (a *agentTLS) Readiness(context.Context) provider.Readiness {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ready
}

// served closes once a key pair is served for the first time.
func (a *agentTLS) served() <-chan struct{} { return a.first }

// canServe says whether the channel can ever serve: without a cluster
// there's no certificate.
func (a *agentTLS) canServe() bool { return a.read != nil && a.ca != nil }

// config is the listener's TLS: 1.2 and up, HTTP/1.1, the pair served now.
func (a *agentTLS) config() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if p := a.pair.Load(); p != nil {
				return p.cert, nil
			}
			return nil, errors.New("the agent channel has no key pair to serve")
		}}
}

// setReady records the readiness, keeping its since while ready and
// reason stay.
func (a *agentTLS) setReady(ready bool, reason, message string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	since := a.ready.Since
	if a.ready.Ready != ready || a.ready.Reason != reason {
		since = a.now().UTC()
	}
	a.ready = provider.Readiness{Ready: ready, Reason: reason, Message: message, Since: since}
}

// watch serves the key pair, read now and every a.every, until ctx ends.
func (a *agentTLS) watch(ctx context.Context) {
	if !a.canServe() {
		a.setReady(false, agentReasonNoCluster, "the agent channel's certificate comes from the cluster's internal CA, and serendipd runs without a cluster")
		return
	}
	t := time.NewTicker(a.every)
	defer t.Stop()
	for {
		a.reload(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// reload reads the key pair and serves it if it changed. A problem leaves
// the pair served in place (logged once per problem); with none served
// yet, the channel stays closed and its readiness says why. Only the
// watch goroutine calls it (a.problem has no lock).
func (a *agentTLS) reload(ctx context.Context) {
	cur := a.pair.Load()
	next, reason, problem := a.load(ctx, cur)
	switch {
	case problem != "":
		if problem != a.problem {
			log.Printf("serendipd: the agent channel's key pair: %s", problem)
		}
		a.problem = problem
	default:
		if a.problem != "" {
			log.Printf("serendipd: the agent channel's key pair reads again")
			a.problem = ""
		}
		if next != cur {
			a.pair.Store(next)
			if cur == nil {
				log.Printf("serendipd: the agent channel serves TLS for %s (certificate sha256 %s, pin sha256//%s)", a.host, short(next.sha256), next.trust.Pin)
			} else {
				log.Printf("serendipd: the agent channel's key pair changed (certificate sha256 %s, was %s; pin sha256//%s): new connections get it, "+
					"and an invitation printed before is refused by its pin", short(next.sha256), short(cur.sha256), next.trust.Pin)
			}
		}
		a.firstOnce.Do(func() { close(a.first) })
	}
	served := a.pair.Load()
	switch {
	case served == nil:
		a.setReady(false, reason, problem)
	case !a.now().Before(served.cert.Leaf.NotAfter):
		// A pair isn't verified again while its Secret is unchanged, but
		// its end is checked: an ended certificate stays served (nothing
		// better is there), and agents refuse it.
		a.setReady(false, agentReasonExpired, fmt.Sprintf("its certificate (Secret %s/%s) ended at %s and wasn't renewed: agents refuse it; "+
			"the HTTPS setting's certificate status says why", a.ref.Namespace, a.ref.Name, served.cert.Leaf.NotAfter.UTC().Format(time.RFC3339)))
	case problem != "":
		a.setReady(true, agentReasonServing, fmt.Sprintf("TLS for %s (pin sha256//%s); the key pair wasn't read again, so the one served stays: %s",
			a.host, served.trust.Pin, problem))
	default:
		a.setReady(true, agentReasonServing, fmt.Sprintf("TLS for %s (pin sha256//%s); plain HTTP only for joined agents' own node routes", a.host, served.trust.Pin))
	}
}

// load reads and checks the key pair: cur again when its Secret hasn't
// changed. A problem is answered with its reason.
func (a *agentTLS) load(ctx context.Context, cur *agentKeyPair) (*agentKeyPair, string, string) {
	rctx, cancel := context.WithTimeout(ctx, keyPairReadTimeout)
	defer cancel()
	s, err := a.read(rctx, a.ref)
	switch {
	case errors.Is(err, errKeyPairMissing):
		return nil, agentReasonNotIssued, fmt.Sprintf("its certificate (Secret %s/%s) isn't issued yet: the HTTPS reconciler issues it from the internal CA "+
			"once setup is done", a.ref.Namespace, a.ref.Name)
	case err != nil:
		return nil, agentReasonReadFailed, fmt.Sprintf("read Secret %s/%s: %v", a.ref.Namespace, a.ref.Name, err)
	}
	version := s.version
	if version == "" {
		sum := sha256.Sum256(append(append([]byte{}, s.cert...), s.key...))
		version = "sha256:" + hex.EncodeToString(sum[:])
	}
	if cur != nil && cur.version == version {
		return cur, "", ""
	}
	cert, err := tls.X509KeyPair(s.cert, s.key)
	if err != nil {
		return nil, agentReasonKeyPairInvalid, fmt.Sprintf("Secret %s/%s doesn't load: %v", a.ref.Namespace, a.ref.Name, err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, agentReasonKeyPairInvalid, fmt.Sprintf("the certificate in Secret %s/%s doesn't parse: %v", a.ref.Namespace, a.ref.Name, err)
	}
	cert.Leaf = leaf
	if err := leaf.VerifyHostname(a.host); err != nil {
		return nil, agentReasonKeyPairInvalid, fmt.Sprintf("the certificate in Secret %s/%s doesn't name %s (SERENDIP_AGENT_ADDR's host)", a.ref.Namespace, a.ref.Name, a.host)
	}
	caPEM, err := a.ca(rctx)
	if err != nil {
		return nil, agentReasonReadFailed, fmt.Sprintf("read the internal CA: %v", err)
	}
	// The leaf must chain to the one CA certificate the agent is handed,
	// so verification uses that one alone.
	ca, err := firstCertificatePEM(caPEM)
	if err != nil {
		return nil, agentReasonReadFailed, "the internal CA: " + err.Error()
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	inter := x509.NewCertPool()
	for _, der := range cert.Certificate[1:] {
		if c, err := x509.ParseCertificate(der); err == nil {
			inter.AddCert(c)
		}
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, CurrentTime: a.now()}); err != nil {
		return nil, agentReasonKeyPairInvalid, fmt.Sprintf("the certificate in Secret %s/%s doesn't verify against the internal CA: %v", a.ref.Namespace, a.ref.Name, err)
	}
	pin := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	fp := sha256.Sum256(leaf.Raw)
	return &agentKeyPair{version: version, cert: &cert, sha256: hex.EncodeToString(fp[:]),
		trust: api.AgentTrust{Pin: base64.StdEncoding.EncodeToString(pin[:]), CA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})}}, "", ""
}

// firstCertificatePEM is the first CERTIFICATE block in raw, which must be
// a CA's. (The internal CA's Secret holds one; a later spec that rotates
// the CA would hand agents a bundle.)
func firstCertificatePEM(raw []byte) (*x509.Certificate, error) {
	for {
		var block *pem.Block
		block, raw = pem.Decode(raw)
		if block == nil {
			return nil, errors.New("no PEM certificate in it")
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("its certificate doesn't parse: %w", err)
		}
		if !c.IsCA {
			return nil, errors.New("its certificate isn't a CA's")
		}
		return c, nil
	}
}

// sniffListener hands http.Server each connection as TLS or plain HTTP,
// by its first byte: the agent channel keeps answering agents that joined
// before spec 034 on its one port while they move to TLS. The API then
// serves plain HTTP only for their node routes (api.plainServed).
type sniffListener struct {
	net.Listener
	config  *tls.Config
	timeout time.Duration
	conns   chan net.Conn
	errs    chan error
	done    chan struct{}
	once    sync.Once
}

func newSniffListener(ln net.Listener, config *tls.Config, timeout time.Duration) *sniffListener {
	l := &sniffListener{Listener: ln, config: config, timeout: timeout, conns: make(chan net.Conn), errs: make(chan error), done: make(chan struct{})}
	go l.accept()
	return l
}

// accept takes connections until the listener closes; each is sniffed on
// its own goroutine, so a client that sends nothing holds up no other.
func (l *sniffListener) accept() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			select {
			case l.errs <- err:
			case <-l.done:
				return
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		go l.sniff(c)
	}
}

// sniff reads c's first byte (within l.timeout) and hands c on, as TLS
// when it's a handshake record.
func (l *sniffListener) sniff(c net.Conn) {
	var b [1]byte
	_ = c.SetReadDeadline(time.Now().Add(l.timeout))
	_, err := io.ReadFull(c, b[:])
	_ = c.SetReadDeadline(time.Time{})
	if err != nil {
		c.Close()
		return
	}
	var out net.Conn = &peekedConn{Conn: c, first: b[:]}
	if b[0] == tlsHandshakeRecord {
		out = tls.Server(out, l.config)
	}
	select {
	case l.conns <- out:
	case <-l.done:
		c.Close()
	}
}

// Accept is the next sniffed connection.
func (l *sniffListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case err := <-l.errs:
		return nil, err
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close closes the listener; connections still being sniffed are closed
// as they finish.
func (l *sniffListener) Close() error {
	var err error
	l.once.Do(func() {
		close(l.done)
		err = l.Listener.Close()
	})
	return err
}

// peekedConn gives back the byte sniff read before the rest.
type peekedConn struct {
	net.Conn
	first []byte
}

func (c *peekedConn) Read(p []byte) (int, error) {
	if len(c.first) > 0 {
		n := copy(p, c.first)
		c.first = c.first[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

// CloseWrite passes http.Server's half-close through, so a plain answer
// sent before the request's body was read ends cleanly, not with a reset.
func (c *peekedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}
