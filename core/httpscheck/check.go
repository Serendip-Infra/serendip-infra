// Package httpscheck checks a draft HTTPS setting before it's applied
// (spec 034 plan decision 1 and "Network safety"): the platform's names
// resolve to the primary Node, the ACME directory answers, the DNS
// provider's credentials work, the domain's CAA records let the CA issue,
// and an uploaded certificate covers the domain. It changes nothing.
package httpscheck

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Result is one check's outcome.
type Result string

const (
	// Passed: as it should be.
	Passed Result = "Passed"
	// Failed: applying the setting this way won't work.
	Failed Result = "Failed"
	// Warning: it works, but something should change (no CAA record).
	Warning Result = "Warning"
	// Unknown: it couldn't be told from here.
	Unknown Result = "Unknown"
)

// The checks' names.
const (
	CheckName                = "name"
	CheckCAA                 = "caa"
	CheckACMEDirectory       = "acmeDirectory"
	CheckDNSCredentials      = "dnsCredentials"
	CheckImportedCertificate = "importedCertificate"
)

// Check is one check's outcome. Message is for people.
type Check struct {
	Name string `json:"name"`
	// Target is what was checked: a name, or the directory's URL.
	Target  string `json:"target,omitempty"`
	Result  Result `json:"result"`
	Message string `json:"message"`
	// Addresses are what a name resolved to.
	Addresses []string `json:"addresses,omitempty"`
}

// Record is a DNS record for the operator to make: Name, of Type, with one
// of Values.
type Record struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Values []string `json:"values"`
}

// Report is the check's answer. OK is true when no check failed.
type Report struct {
	Domain string `json:"domain,omitempty"`
	OK     bool   `json:"ok"`
	// NodeAddresses are the primary Node's addresses the names may resolve
	// to.
	NodeAddresses []string `json:"nodeAddresses"`
	// Records are the records to make for an own domain.
	Records []Record `json:"records,omitempty"`
	// PublicAddresses are the primary Node's internet addresses (Public).
	// Records leave them out while it has another, since a record naming
	// one makes the platform reachable from the internet wherever the
	// network lets connections in.
	PublicAddresses []string `json:"publicAddresses,omitempty"`
	Checks          []Check  `json:"checks"`
}

// CAA is one CAA record (RFC 8659).
type CAA struct {
	Critical bool
	Tag      string
	Value    string
}

// ErrCAAUnsupported is a Resolver's answer when it can't look CAA records
// up on this machine.
var ErrCAAUnsupported = errors.New("CAA records can't be looked up on this machine")

// Resolver looks names up.
type Resolver interface {
	// LookupNetIP is net.Resolver's.
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
	// LookupCAA answers the CAA records at name itself (no climbing to
	// its parents); none is a nil answer.
	LookupCAA(ctx context.Context, name string) ([]CAA, error)
}

// Checker runs the checks.
type Checker struct {
	Resolver Resolver
	// HTTP fetches the ACME directory. It must not follow redirects
	// (NewHTTPClient).
	HTTP *http.Client
	// DNS checks the DNS provider's credentials; nil can't.
	DNS reconcile.DNSValidator
	Now func() time.Time
	// Timeout bounds the whole check; zero is 20 s.
	Timeout time.Duration
	// sample makes an app's name under the wildcard; nil is random.
	sample func() string
}

// ClientOption changes NewHTTPClient's client.
type ClientOption func(*clientOptions)

type clientOptions struct{ allowLoopback bool }

// AllowLoopback lets the directory be on this machine: a test CA's only
// (SERENDIP_ACME_CA_FILE, and tests).
func AllowLoopback() ClientOption { return func(o *clientOptions) { o.allowLoopback = true } }

// NewHTTPClient is a client for the ACME directory, a URL the caller
// chooses (RP-312). It never follows a redirect (an answer is the
// directory or isn't); it connects directly, never through a proxy; and
// it refuses, as it dials, so a name can't rebind round it: loopback
// (unless AllowLoopback), link-local (cloud metadata), unspecified,
// "this network" and multicast addresses. Private addresses are allowed:
// a LAN CA's ACME server is a real use. t's roots are kept (a test CA);
// nil is the system's.
func NewHTTPClient(t *http.Transport, opts ...ClientOption) *http.Client {
	var o clientOptions
	for _, opt := range opts {
		opt(&o)
	}
	if t == nil {
		t = http.DefaultTransport.(*http.Transport)
	}
	t = t.Clone()
	t.Proxy = nil
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return &blockedError{}
		}
		ip, err := netip.ParseAddr(host)
		if err != nil || refused(ip.Unmap(), o.allowLoopback) {
			return &blockedError{}
		}
		return nil
	}}
	t.DialContext = dialer.DialContext
	return &http.Client{
		Transport:     t,
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// blockedError is a dial NewHTTPClient's client refused.
type blockedError struct{}

func (*blockedError) Error() string { return "an address the check doesn't connect to" }

// refused says whether the directory's client won't connect to ip.
func refused(ip netip.Addr, allowLoopback bool) bool {
	switch {
	case ip.IsLoopback():
		return !allowLoopback
	case ip.IsLinkLocalUnicast(), ip.IsUnspecified(), ip.IsMulticast(), ip.IsLinkLocalMulticast(), ip.IsInterfaceLocalMulticast():
		return true
	case ip.Is4() && ip.As4()[0] == 0: // "this network", 0.0.0.0/8
		return true
	}
	return false
}

// dialFailure is what a failed request to the directory is answered as: a
// category, never the dialer's or TLS stack's text, so the check can't be
// read as a map of what answers inside the network (RP-312).
func dialFailure(err error) string {
	var blocked *blockedError
	var dnsErr *net.DNSError
	var unknownCA x509.UnknownAuthorityError
	var verify *tls.CertificateVerificationError
	var hostname x509.HostnameError
	var netErr net.Error
	switch {
	case errors.As(err, &blocked):
		return "the directory's host is on this machine, link-local, multicast or unspecified, which the check doesn't connect to"
	case errors.As(err, &dnsErr):
		return "the directory's host doesn't resolve"
	case errors.As(err, &unknownCA), errors.As(err, &verify), errors.As(err, &hostname):
		return "the directory's TLS certificate isn't trusted here (a private CA's root must be trusted by this machine)"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "the directory didn't answer in time"
	}
	return "the directory couldn't be reached"
}

// Input is what's checked.
type Input struct {
	// Spec is the draft, prepared (reconcile.HTTPSSettings.Prepare).
	Spec resource.HTTPSSpec
	// Credentials are new DNS credentials; nil checks the stored ones.
	Credentials map[string][]byte
	// NodeAddresses are the primary Node's addresses.
	NodeAddresses []netip.Addr
	// Imported is the stored uploaded certificate, if any.
	Imported *resource.ImportedCertificate
}

// Run checks in. Lookups run side by side, bounded by c.Timeout.
func (c Checker) Run(ctx context.Context, in Input) Report {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	nodes := Usable(in.NodeAddresses)
	out := Report{Domain: in.Spec.Domain, NodeAddresses: addrStrings(nodes), Checks: []Check{}}
	if !in.Spec.On() {
		out.OK = true
		return out
	}
	d := in.Spec.Domain
	console, identity, _ := resource.PlatformNames(d)
	if in.Spec.DomainSource == resource.DomainOwn {
		out.Records = Records(d, nodes)
		out.PublicAddresses = PublicOnes(nodes)
	}

	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		named  = make([]Check, 3)
		others []Check
	)
	add := func(ch Check) {
		mu.Lock()
		defer mu.Unlock()
		others = append(others, ch)
	}
	sample := c.sample
	if sample == nil {
		sample = randomLabel
	}
	for i, n := range []struct{ name, what string }{
		{console, "the console"}, {identity, "sign-in"}, {sample() + "." + d, "an app's name (*." + d + ")"},
	} {
		wg.Go(func() { named[i] = c.name(ctx, in.Spec, n.name, n.what, nodes) })
	}
	switch in.Spec.CertificateSource {
	case resource.CertificateACME:
		if in.Spec.ACME == nil { // Prepare refuses it; Run is exported
			add(Check{Name: CheckACMEDirectory, Result: Failed, Message: "the acme source needs its settings."})
			break
		}
		a := *in.Spec.ACME
		wg.Go(func() {
			dir, identities := c.directory(ctx, a.Directory)
			add(dir)
			caa, rec := c.caa(ctx, d, identities)
			add(caa)
			if rec != nil {
				mu.Lock()
				out.Records = append(out.Records, *rec)
				mu.Unlock()
			}
		})
		wg.Go(func() { add(c.credentials(ctx, a.DNS, in.Credentials, d)) })
	case resource.CertificateImported:
		add(c.imported(in.Imported, d))
	}
	wg.Wait()
	out.Checks = append(named, others...)
	// The order doesn't depend on which goroutine finished first.
	slices.SortStableFunc(out.Checks[len(named):], func(a, b Check) int { return checkOrder(a.Name) - checkOrder(b.Name) })
	out.OK = !slices.ContainsFunc(out.Checks, func(ch Check) bool { return ch.Result == Failed })
	return out
}

func checkOrder(name string) int {
	return slices.Index([]string{CheckACMEDirectory, CheckCAA, CheckDNSCredentials, CheckImportedCertificate}, name)
}

// name checks that name resolves to the primary Node only.
func (c Checker) name(ctx context.Context, spec resource.HTTPSSpec, name, what string, nodes []netip.Addr) Check {
	ch := Check{Name: CheckName, Target: name}
	got, err := c.Resolver.LookupNetIP(ctx, "ip", name)
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		ch.Result = Failed
		if spec.DomainSource == resource.DomainAddressName {
			ch.Message = fmt.Sprintf("%s (%s) doesn't resolve: the address name service didn't answer for it, or a router or resolver with "+
				"DNS-rebinding protection drops public names that resolve to private addresses (allow %s there), or this machine "+
				"can't reach public DNS.", name, what, spec.Domain)
		} else {
			ch.Message = fmt.Sprintf("%s (%s) doesn't resolve. Make the record (below); if it's made, a router or resolver with "+
				"DNS-rebinding protection may drop public names that resolve to private addresses: allow %s there.", name, what, spec.Domain)
		}
		return ch
	case err != nil:
		ch.Result, ch.Message = Unknown, fmt.Sprintf("%s (%s) couldn't be looked up: %v", name, what, err)
		return ch
	}
	// A copy: the resolver's answer may be shared with other lookups.
	unmapped := make([]netip.Addr, len(got))
	for i, a := range got {
		unmapped[i] = a.Unmap()
	}
	got = unmapped
	ch.Addresses = addrStrings(got)
	if len(nodes) == 0 {
		ch.Result = Unknown
		ch.Message = fmt.Sprintf("%s (%s) resolves to %s, but the primary Node's addresses aren't known here.", name, what, strings.Join(ch.Addresses, ", "))
		return ch
	}
	var elsewhere []string
	for _, a := range got {
		if !slices.Contains(nodes, a) {
			elsewhere = append(elsewhere, a.String())
		}
	}
	if len(elsewhere) > 0 {
		ch.Result = Failed
		ch.Message = fmt.Sprintf("%s (%s) resolves to %s, which isn't an address of the primary Node (%s): change the record to one of them.",
			name, what, strings.Join(elsewhere, ", "), strings.Join(addrStrings(ForRecords(nodes)), ", "))
		return ch
	}
	if public := PublicOnes(got); len(public) > 0 {
		ch.Result = Warning
		ch.Message = fmt.Sprintf("%s (%s) resolves to %s, the primary Node, but %s is a public address: wherever the network lets "+
			"connections in, the platform is reachable from the internet there. Serendip expects nothing inbound; a private or VPN "+
			"address keeps it so.", name, what, strings.Join(ch.Addresses, ", "), strings.Join(public, ", "))
		return ch
	}
	ch.Result = Passed
	ch.Message = fmt.Sprintf("%s (%s) resolves to %s, the primary Node.", name, what, strings.Join(ch.Addresses, ", "))
	return ch
}

// maxDirectory bounds an ACME directory's answer.
const maxDirectory = 64 << 10

// directory checks that url answers as an ACME directory (RFC 8555 7.1.1),
// and answers the names the CA goes by in CAA records, when it says. Only
// whether it's a directory is reported, never what the URL answered.
func (c Checker) directory(ctx context.Context, url string) (Check, []string) {
	ch := Check{Name: CheckACMEDirectory, Target: url}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		ch.Result, ch.Message = Failed, fmt.Sprintf("the ACME directory's URL can't be asked: %v", err)
		return ch, nil
	}
	req.Header.Set("Accept", "application/json")
	client := c.HTTP
	if client == nil {
		client = NewHTTPClient(nil)
	}
	resp, err := client.Do(req)
	if err != nil {
		ch.Result, ch.Message = Failed, dialFailure(err)+"."
		return ch, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		ch.Result, ch.Message = Failed, fmt.Sprintf("the ACME directory answered HTTP %d, not the directory", resp.StatusCode)
		return ch, nil
	}
	var dir struct {
		NewNonce   string `json:"newNonce"`
		NewAccount string `json:"newAccount"`
		NewOrder   string `json:"newOrder"`
		Meta       struct {
			CAAIdentities []string `json:"caaIdentities"`
		} `json:"meta"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxDirectory)).Decode(&dir); err != nil || dir.NewNonce == "" || dir.NewAccount == "" || dir.NewOrder == "" {
		ch.Result, ch.Message = Failed, "the URL answers, but not with an ACME directory (newNonce, newAccount and newOrder)"
		return ch, nil
	}
	ch.Result, ch.Message = Passed, "the ACME directory answers."
	var ids []string
	for _, id := range dir.Meta.CAAIdentities {
		if id = strings.ToLower(strings.TrimSpace(id)); id != "" {
			ids = append(ids, id)
		}
	}
	return ch, ids
}

// caa finds d's relevant CAA set (RFC 8659 section 3: d's own, else its
// nearest parent's) and checks that it lets the CA, by identities, issue
// for d and *.d. The record it suggests is answered too.
func (c Checker) caa(ctx context.Context, d string, identities []string) (Check, *Record) {
	ch := Check{Name: CheckCAA, Target: d}
	var rec *Record
	if len(identities) > 0 {
		rec = &Record{Name: d, Type: "CAA", Values: []string{fmt.Sprintf("0 issue %q", identities[0])}}
	}
	ca := "your CA's domain"
	if len(identities) > 0 {
		ca = identities[0]
	}
	var set []CAA
	at := ""
	for name := d; name != ""; name = parent(name) {
		got, err := c.Resolver.LookupCAA(ctx, name)
		if errors.Is(err, ErrCAAUnsupported) {
			ch.Result = Unknown
			ch.Message = fmt.Sprintf("%v: check that %s's CAA records, if any, allow %s.", err, d, ca)
			return ch, rec
		}
		if err != nil {
			ch.Result = Unknown
			ch.Message = fmt.Sprintf("%s's CAA records couldn't be looked up (%v); a CA refuses to issue while that lookup fails for it.", name, err)
			return ch, rec
		}
		if len(got) > 0 {
			set, at = got, name
			break
		}
	}
	if len(set) == 0 {
		ch.Result = Warning
		ch.Message = fmt.Sprintf("%s has no CAA record, so any CA may issue certificates for it: add one that allows only %s.", d, ca)
		return ch, rec
	}
	if len(identities) == 0 {
		ch.Result = Unknown
		ch.Message = fmt.Sprintf("%s has CAA records (at %s), but the ACME directory doesn't say which names its CA goes by: check that they allow it.", d, at)
		return ch, rec
	}
	for _, wildcard := range []bool{false, true} {
		if ok, why := allows(set, identities, wildcard); !ok {
			name := d
			if wildcard {
				name = "*." + d
			}
			ch.Result = Failed
			ch.Message = fmt.Sprintf("the CAA records at %s don't let %s issue for %s (%s), so issuance would fail: add the record below.", at, ca, name, why)
			return ch, rec
		}
	}
	ch.Result, ch.Message = Passed, fmt.Sprintf("the CAA records at %s allow %s.", at, ca)
	return ch, rec
}

// knownCAATags are the property tags a CA understands (RFC 8659, RFC 8657,
// RFC 9495, the CA/Browser Forum's contact tags): a critical record with
// any other tag stops every CA.
var knownCAATags = []string{"issue", "issuewild", "iodef", "issuemail", "issuevmc", "contactemail", "contactphone"}

// allows says whether set lets a CA going by one of identities issue,
// for a wildcard name or not, and why not.
func allows(set []CAA, identities []string, wildcard bool) (bool, string) {
	for _, r := range set {
		if r.Critical && !slices.Contains(knownCAATags, strings.ToLower(r.Tag)) {
			return false, fmt.Sprintf("a critical record with the unknown tag %q", r.Tag)
		}
	}
	tag := "issue"
	if wildcard && slices.ContainsFunc(set, func(r CAA) bool { return strings.EqualFold(r.Tag, "issuewild") }) {
		tag = "issuewild"
	}
	var named []string
	for _, r := range set {
		if !strings.EqualFold(r.Tag, tag) {
			continue
		}
		domain, _, _ := strings.Cut(r.Value, ";")
		domain = strings.ToLower(strings.TrimSpace(domain))
		if slices.Contains(identities, domain) {
			return true, ""
		}
		if domain == "" {
			domain = `"" (no CA)`
		}
		named = append(named, domain)
	}
	if named == nil {
		// No record of the tag: it doesn't restrict issuing.
		return true, ""
	}
	return false, fmt.Sprintf("%s allows %s", tag, strings.Join(named, ", "))
}

// credentials checks the DNS provider's credentials without issuing.
func (c Checker) credentials(ctx context.Context, dns resource.ACMEDNS, creds map[string][]byte, d string) Check {
	ch := Check{Name: CheckDNSCredentials, Target: dns.Provider}
	if c.DNS == nil {
		ch.Result, ch.Message = Unknown, "the Certificates provider isn't set up here, so the DNS credentials can't be checked."
		return ch
	}
	err := c.DNS.CheckDNSCredentials(ctx, dns, creds, d)
	switch {
	case errors.Is(err, reconcile.ErrDNSCheckUnsupported):
		ch.Result = Unknown
		ch.Message = fmt.Sprintf("%s's credentials can't be checked before issuing; a wrong one shows as a challenge that stays pending.", dns.Provider)
	case err != nil:
		// The provider's reason, without any credential it was given.
		msg := err.Error()
		for _, v := range creds {
			if len(v) >= 4 {
				msg = strings.ReplaceAll(msg, string(v), resource.SecretSet)
			}
		}
		ch.Result, ch.Message = Failed, msg
	default:
		// RP-311: a check that reads can't tell whether they may write.
		ch.Result = Passed
		ch.Message = fmt.Sprintf("%s accepted the credentials for the zone that holds %s; whether they may write its records shows at the first issue.", dns.Provider, d)
	}
	return ch
}

// imported checks the stored uploaded certificate against d.
func (c Checker) imported(rec *resource.ImportedCertificate, d string) Check {
	ch := Check{Name: CheckImportedCertificate, Target: d}
	if rec == nil {
		ch.Result, ch.Message = Failed, fmt.Sprintf("no certificate is uploaded: upload one that names %s and *.%s.", d, d)
		return ch
	}
	if err := rec.Covers(d); err != nil {
		ch.Result, ch.Message = Failed, strings.TrimPrefix(err.Error(), resource.ErrValidation.Error()+": ")
		return ch
	}
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	switch left := rec.NotAfter.Sub(now); {
	case left <= 0:
		ch.Result, ch.Message = Failed, fmt.Sprintf("the uploaded certificate ended %s.", rec.NotAfter.Format(time.RFC3339))
	case left < resource.CertificateExpiringWithin:
		ch.Result, ch.Message = Warning, fmt.Sprintf("the uploaded certificate ends %s: upload its renewal soon.", rec.NotAfter.Format(time.RFC3339))
	default:
		ch.Result, ch.Message = Passed, fmt.Sprintf("the uploaded certificate names %s and *.%s, until %s.", d, d, rec.NotAfter.Format(time.RFC3339))
	}
	return ch
}

// Records are an own domain's records: D and *.D to one of the primary
// Node's addresses, leaving its public ones out while it has another (a
// machine with only public addresses gets those).
func Records(d string, nodes []netip.Addr) []Record {
	var v4, v6 []string
	for _, a := range ForRecords(nodes) {
		if a.Is4() {
			v4 = append(v4, a.String())
		} else {
			v6 = append(v6, a.String())
		}
	}
	var out []Record
	for _, name := range []string{d, "*." + d} {
		if len(v4) > 0 {
			out = append(out, Record{Name: name, Type: "A", Values: v4})
		}
		if len(v6) > 0 {
			out = append(out, Record{Name: name, Type: "AAAA", Values: v6})
		}
	}
	return out
}

// notPublic are the global unicast ranges that aren't the internet's:
// shared address space (RFC 6598), which VPN overlays give their machines,
// and the documentation ranges (RFC 5737, RFC 3849), never routed.
// net/netip's IsPrivate covers RFC 1918 and unique local addresses.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("2001:db8::/32"),
}

// Public says whether a is an internet address: global unicast, and not
// private, shared or for documentation.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	return !slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(a) })
}

// ForRecords are the addresses a record should name: addrs without their
// Public ones while another is left, or all of addrs. Any address that
// isn't public is preferred, so a public machine with another interface
// (a container bridge) is offered that one, with the public one listed
// apart (Report.PublicAddresses; RP-334).
func ForRecords(addrs []netip.Addr) []netip.Addr {
	if pick := slices.DeleteFunc(slices.Clone(addrs), Public); len(pick) > 0 {
		return pick
	}
	return addrs
}

// PublicOnes are addrs' Public addresses, as strings, in order.
func PublicOnes(addrs []netip.Addr) []string {
	var out []string
	for _, a := range addrs {
		if Public(a) {
			out = append(out, a.Unmap().String())
		}
	}
	return out
}

// Usable are addrs a record may point at: no loopback, link-local or
// unspecified address, each once, in order.
func Usable(addrs []netip.Addr) []netip.Addr {
	var out []netip.Addr
	for _, a := range addrs {
		a = a.Unmap()
		if !a.IsValid() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast() || slices.Contains(out, a) {
			continue
		}
		out = append(out, a)
	}
	return out
}

func addrStrings(addrs []netip.Addr) []string {
	out := make([]string, len(addrs))
	for i, a := range addrs {
		out[i] = a.String()
	}
	return out
}

// parent is name without its first label; "" for the last one.
func parent(name string) string {
	_, rest, _ := strings.Cut(name, ".")
	return rest
}

// randomLabel is a name under the wildcard no one has asked for, so no
// resolver has cached its absence.
func randomLabel() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "serendip-check-" + hex.EncodeToString(b)
}
