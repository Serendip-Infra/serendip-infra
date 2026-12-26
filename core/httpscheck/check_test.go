package httpscheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// fakeResolver answers from maps; a name in neither is NXDOMAIN.
type fakeResolver struct {
	addrs   map[string][]string
	addrErr map[string]error
	caa     map[string][]CAA
	caaErr  error
}

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if err := f.addrErr[host]; err != nil {
		return nil, err
	}
	a, ok := f.addrs[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var out []netip.Addr
	for _, s := range a {
		out = append(out, netip.MustParseAddr(s))
	}
	return out, nil
}

func (f fakeResolver) LookupCAA(_ context.Context, name string) ([]CAA, error) {
	if f.caaErr != nil {
		return nil, f.caaErr
	}
	return f.caa[name], nil
}

type fakeDNS struct{ err error }

func (fakeDNS) DNSProviders() []reconcile.DNSProviderInfo { return nil }
func (f fakeDNS) CheckDNSCredentials(context.Context, resource.ACMEDNS, map[string][]byte, string) error {
	return f.err
}

const domain = "lab.example.com"

// allResolve answers D, identity.D and the sample app name with addr.
func allResolve(addr string) map[string][]string {
	return map[string][]string{domain: {addr}, "identity." + domain: {addr}, "app." + domain: {addr}}
}

func directoryServer(t *testing.T, body string, status int) *httptest.Server {
	t.Helper()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/directory", http.StatusMovedPermanently)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s
}

const letsEncrypt = `{"newNonce":"https://ca/n","newAccount":"https://ca/a","newOrder":"https://ca/o","meta":{"caaIdentities":["letsencrypt.org"]}}`

func acmeSpec(dir string) resource.HTTPSSpec {
	return resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: domain, CertificateSource: resource.CertificateACME,
		ACME: &resource.ACMESettings{Directory: dir, DNS: resource.ACMEDNS{Provider: "cloudflare", CredentialsSecret: resource.CertificateDNSCredentials}}}
}

func find(r Report, name, target string) Check {
	for _, c := range r.Checks {
		if c.Name == name && (target == "" || c.Target == target) {
			return c
		}
	}
	return Check{}
}

func TestRun(t *testing.T) {
	node := []netip.Addr{netip.MustParseAddr("192.168.1.22"), netip.MustParseAddr("100.80.135.53"), netip.MustParseAddr("127.0.0.1")}
	dir := directoryServer(t, letsEncrypt, http.StatusOK)
	notDir := directoryServer(t, `{"hello":"world"}`, http.StatusOK)
	down := directoryServer(t, ``, http.StatusServiceUnavailable)
	allowLE := map[string][]CAA{"example.com": {{Tag: "issue", Value: "letsencrypt.org"}}}
	now := time.Now()

	tests := []struct {
		name     string
		spec     resource.HTTPSSpec
		resolver fakeResolver
		dns      reconcile.DNSValidator
		nodes    []netip.Addr
		imported *resource.ImportedCertificate
		wantOK   bool
		// want maps "check name/target" to its result and a part of its
		// message.
		want map[string][2]string
	}{
		{name: "all well over the tailnet address", spec: acmeSpec(dir.URL + "/directory"),
			resolver: fakeResolver{addrs: allResolve("100.80.135.53"), caa: allowLE}, dns: fakeDNS{}, nodes: node, wantOK: true,
			want: map[string][2]string{
				"name/" + domain: {"Passed", "the primary Node"}, "name/identity." + domain: {"Passed", ""}, "name/app." + domain: {"Passed", ""},
				"acmeDirectory/": {"Passed", ""}, "caa/": {"Passed", "allow letsencrypt.org"},
				"dnsCredentials/": {"Passed", "whether they may write its records shows at the first issue"}}},
		{name: "a record naming the Node's public address: a warning, not a failure", spec: acmeSpec(dir.URL + "/directory"),
			resolver: fakeResolver{addrs: allResolve("2606:4700::6810:1"), caa: allowLE}, dns: fakeDNS{},
			nodes: append(slices.Clone(node), netip.MustParseAddr("2606:4700::6810:1")), wantOK: true,
			want: map[string][2]string{"name/" + domain: {"Warning", "2606:4700::6810:1 is a public address"}}},
		{name: "a missing record", spec: acmeSpec(dir.URL + "/directory"),
			resolver: fakeResolver{addrs: map[string][]string{domain: {"192.168.1.22"}}, caa: allowLE}, dns: fakeDNS{}, nodes: node,
			want: map[string][2]string{
				"name/" + domain: {"Passed", ""}, "name/identity." + domain: {"Failed", "doesn't resolve. Make the record"},
				"name/app." + domain: {"Failed", "DNS-rebinding protection"}}},
		{name: "a record to another address", spec: acmeSpec(dir.URL + "/directory"),
			resolver: fakeResolver{addrs: allResolve("203.0.113.9"), caa: allowLE}, dns: fakeDNS{}, nodes: node,
			want: map[string][2]string{"name/" + domain: {"Failed", "203.0.113.9, which isn't an address of the primary Node (192.168.1.22, 100.80.135.53)"}}},
		{name: "no CAA record anywhere warns", spec: acmeSpec(dir.URL + "/directory"),
			resolver: fakeResolver{addrs: allResolve("192.168.1.22")}, dns: fakeDNS{}, nodes: node, wantOK: true,
			want: map[string][2]string{"caa/": {"Warning", "no CAA record, so any CA may issue"}}},
		{name: "a CAA record for another CA fails", spec: acmeSpec(dir.URL + "/directory"),
			resolver: fakeResolver{addrs: allResolve("192.168.1.22"), caa: map[string][]CAA{domain: {{Tag: "issue", Value: "pki.goog"}}}}, dns: fakeDNS{}, nodes: node,
			want: map[string][2]string{"caa/": {"Failed", "don't let letsencrypt.org issue for " + domain + " (issue allows pki.goog)"}}},
		{name: "issuewild for another CA fails the wildcard", spec: acmeSpec(dir.URL + "/directory"),
			resolver: fakeResolver{addrs: allResolve("192.168.1.22"), caa: map[string][]CAA{"example.com": {
				{Tag: "issue", Value: "letsencrypt.org"}, {Tag: "issuewild", Value: ";"}}}}, dns: fakeDNS{}, nodes: node,
			want: map[string][2]string{"caa/": {"Failed", "for *." + domain}}},
		{name: "a critical unknown tag fails", spec: acmeSpec(dir.URL + "/directory"),
			resolver: fakeResolver{addrs: allResolve("192.168.1.22"), caa: map[string][]CAA{domain: {
				{Tag: "issue", Value: "letsencrypt.org; validationmethods=dns-01"}, {Critical: true, Tag: "tbs", Value: "x"}}}}, dns: fakeDNS{}, nodes: node,
			want: map[string][2]string{"caa/": {"Failed", `unknown tag "tbs"`}}},
		{name: "CAA can't be looked up here", spec: acmeSpec(dir.URL + "/directory"),
			resolver: fakeResolver{addrs: allResolve("192.168.1.22"), caaErr: ErrCAAUnsupported}, dns: fakeDNS{}, nodes: node, wantOK: true,
			want: map[string][2]string{"caa/": {"Unknown", "can't be looked up on this machine"}}},
		{name: "not a directory, a wrong token", spec: acmeSpec(notDir.URL + "/directory"),
			resolver: fakeResolver{addrs: allResolve("192.168.1.22")}, dns: fakeDNS{err: errors.New("the token sees no Cloudflare zone that holds lab.example.com")}, nodes: node,
			want: map[string][2]string{"acmeDirectory/": {"Failed", "not with an ACME directory"}, "dnsCredentials/": {"Failed", "sees no Cloudflare zone"},
				"caa/": {"Warning", "your CA's domain"}}},
		{name: "a directory that's down", spec: acmeSpec(down.URL + "/directory"),
			resolver: fakeResolver{addrs: allResolve("192.168.1.22")}, dns: fakeDNS{err: reconcile.ErrDNSCheckUnsupported}, nodes: node,
			want: map[string][2]string{"acmeDirectory/": {"Failed", "HTTP 503"}, "dnsCredentials/": {"Unknown", "can't be checked before issuing"}}},
		{name: "a redirect isn't followed", spec: acmeSpec(dir.URL + "/moved"),
			resolver: fakeResolver{addrs: allResolve("192.168.1.22")}, dns: fakeDNS{}, nodes: node,
			want: map[string][2]string{"acmeDirectory/": {"Failed", "HTTP 301"}}},
		{name: "an address name that doesn't resolve", spec: resource.HTTPSSpec{DomainSource: resource.DomainAddressName, Domain: "192-168-1-22.sslip.io", CertificateSource: resource.CertificateInternalCA},
			resolver: fakeResolver{}, nodes: node,
			want: map[string][2]string{"name/192-168-1-22.sslip.io": {"Failed", "the address name service didn't answer"}}},
		{name: "the Node's addresses unknown", spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: domain, CertificateSource: resource.CertificateInternalCA},
			resolver: fakeResolver{addrs: allResolve("192.168.1.22")}, wantOK: true,
			want: map[string][2]string{"name/" + domain: {"Unknown", "addresses aren't known"}}},
		{name: "an uploaded certificate that covers the domain", spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: domain, CertificateSource: resource.CertificateImported},
			resolver: fakeResolver{addrs: allResolve("192.168.1.22")}, nodes: node, wantOK: true,
			imported: &resource.ImportedCertificate{Names: []string{domain, "*." + domain}, NotAfter: now.Add(90 * 24 * time.Hour)},
			want:     map[string][2]string{"importedCertificate/": {"Passed", "names " + domain}}},
		{name: "an uploaded certificate for another name", spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: domain, CertificateSource: resource.CertificateImported},
			resolver: fakeResolver{addrs: allResolve("192.168.1.22")}, nodes: node,
			imported: &resource.ImportedCertificate{Names: []string{domain}, NotAfter: now.Add(90 * 24 * time.Hour)},
			want:     map[string][2]string{"importedCertificate/": {"Failed", "doesn't name *." + domain}}},
		{name: "an uploaded certificate ending soon", spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: domain, CertificateSource: resource.CertificateImported},
			resolver: fakeResolver{addrs: allResolve("192.168.1.22")}, nodes: node, wantOK: true,
			imported: &resource.ImportedCertificate{Names: []string{domain, "*." + domain}, NotAfter: now.Add(5 * 24 * time.Hour)},
			want:     map[string][2]string{"importedCertificate/": {"Warning", "upload its renewal soon"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := Checker{Resolver: tt.resolver, HTTP: NewHTTPClient(dir.Client().Transport.(*http.Transport), AllowLoopback()), DNS: tt.dns,
				Now: func() time.Time { return now }, sample: func() string { return "app" }}
			// One client trusting every test server's certificate: they
			// share httptest's.
			r := c.Run(t.Context(), Input{Spec: tt.spec, NodeAddresses: tt.nodes, Imported: tt.imported})
			if r.OK != tt.wantOK {
				t.Errorf("OK = %v, want %v: %+v", r.OK, tt.wantOK, r.Checks)
			}
			for key, want := range tt.want {
				name, target, _ := strings.Cut(key, "/")
				got := find(r, name, target)
				if string(got.Result) != want[0] || !strings.Contains(got.Message, want[1]) {
					t.Errorf("%s = %s %q, want %s containing %q", key, got.Result, got.Message, want[0], want[1])
				}
			}
		})
	}
}

// The records name the Node's private and VPN addresses and leave its
// public ones out, which the report lists apart; a Node with only public
// addresses gets those.
func TestRecords_PublicAddresses(t *testing.T) {
	addrs := func(ss ...string) []netip.Addr {
		var out []netip.Addr
		for _, s := range ss {
			out = append(out, netip.MustParseAddr(s))
		}
		return out
	}
	values := func(rs []Record) string {
		var out []string
		for _, r := range rs {
			if r.Name == domain {
				out = append(out, r.Type+" "+strings.Join(r.Values, "|"))
			}
		}
		return strings.Join(out, "; ")
	}
	lan := addrs("192.168.1.22", "2606:4700::6810:1", "100.64.0.53", "fd7a:115c:a1e0::53", "1.1.1.1")
	if got := values(Records(domain, lan)); got != "A 192.168.1.22|100.64.0.53; AAAA fd7a:115c:a1e0::53" {
		t.Errorf("records = %q, want the LAN, VPN and unique local addresses only", got)
	}
	if got := strings.Join(PublicOnes(lan), ","); got != "2606:4700::6810:1,1.1.1.1" {
		t.Errorf("PublicOnes = %q", got)
	}
	c := Checker{Resolver: fakeResolver{addrs: allResolve("203.0.113.9")}}
	if ch := c.name(t.Context(), resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: domain}, domain, "the console", lan); ch.Result != Failed ||
		strings.Contains(ch.Message, "1.1.1.1") || !strings.Contains(ch.Message, "192.168.1.22") {
		t.Errorf("wrong address: %s %q, want the record's choices without the public ones", ch.Result, ch.Message)
	}
	if got := values(Records(domain, addrs("1.1.1.1"))); got != "A 1.1.1.1" {
		t.Errorf("only a public address: records = %q, want it", got)
	}
	for a, want := range map[string]bool{"10.0.0.1": false, "172.16.5.4": false, "100.64.0.1": false, "100.127.255.254": false, "100.128.0.1": true,
		"192.0.2.53": false, "2001:db8::1": false, "fd00::1": false, "8.8.8.8": true, "::ffff:8.8.8.8": true, "127.0.0.1": false, "fe80::1": false} {
		if got := Public(netip.MustParseAddr(a)); got != want {
			t.Errorf("Public(%s) = %v, want %v", a, got, want)
		}
	}
}

// The report lists the records to make for an own domain (and the CAA
// record that allows the CA), and leaves loopback out of the Node's
// addresses.
func TestRun_RecordsAndAddresses(t *testing.T) {
	dir := directoryServer(t, letsEncrypt, http.StatusOK)
	c := Checker{Resolver: fakeResolver{addrs: allResolve("192.168.1.22")}, HTTP: NewHTTPClient(dir.Client().Transport.(*http.Transport), AllowLoopback()),
		DNS: fakeDNS{}, sample: func() string { return "app" }}
	nodes := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.168.1.22"), netip.MustParseAddr("fe80::1"),
		netip.MustParseAddr("2001:db8::22"), netip.MustParseAddr("192.168.1.22")}
	r := c.Run(t.Context(), Input{Spec: acmeSpec(dir.URL + "/directory"), NodeAddresses: nodes})
	if strings.Join(r.NodeAddresses, ",") != "192.168.1.22,2001:db8::22" {
		t.Errorf("node addresses = %v", r.NodeAddresses)
	}
	var got []string
	for _, rec := range r.Records {
		got = append(got, rec.Name+" "+rec.Type+" "+strings.Join(rec.Values, "|"))
	}
	want := []string{domain + " A 192.168.1.22", domain + " AAAA 2001:db8::22", "*." + domain + " A 192.168.1.22", "*." + domain + " AAAA 2001:db8::22",
		domain + ` CAA 0 issue "letsencrypt.org"`}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("records =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Checks come in a fixed order: the names, then the rest.
	var order []string
	for _, ch := range r.Checks {
		order = append(order, ch.Name)
	}
	if strings.Join(order, ",") != "name,name,name,acmeDirectory,caa,dnsCredentials" {
		t.Errorf("order = %v", order)
	}
}

// localhost has nothing to check.
func TestRun_Localhost(t *testing.T) {
	r := Checker{Resolver: fakeResolver{}}.Run(t.Context(), Input{Spec: resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}})
	if !r.OK || len(r.Checks) != 0 || len(r.Records) != 0 {
		t.Fatalf("report = %+v", r)
	}
}

// The directory's client refuses addresses inside this machine and
// link-local ones as it dials, and says only which kind of failure it was
// (RP-312).
func TestDirectoryGuard(t *testing.T) {
	dir := directoryServer(t, `{"newNonce":"n","newAccount":"a","newOrder":"o"}`, http.StatusOK)
	guarded := NewHTTPClient(dir.Client().Transport.(*http.Transport))
	for _, tt := range []struct{ name, url, want string }{
		{"loopback", dir.URL + "/directory", "on this machine, link-local, multicast or unspecified"},
		{"cloud metadata", "https://169.254.169.254/latest", "on this machine, link-local, multicast or unspecified"},
		{"unspecified", "https://0.0.0.0:443/dir", "on this machine, link-local, multicast or unspecified"},
		{"this network", "https://0.1.2.3/dir", "on this machine, link-local, multicast or unspecified"},
		{"IPv6 loopback", "https://[::1]:8443/dir", "on this machine, link-local, multicast or unspecified"},
		{"mapped loopback", "https://[::ffff:127.0.0.1]:8443/dir", "on this machine, link-local, multicast or unspecified"},
	} {
		c := Checker{HTTP: guarded}
		ch, _ := c.directory(context.Background(), tt.url)
		if ch.Result != Failed || !strings.Contains(ch.Message, tt.want) {
			t.Errorf("%s: %+v, want %q", tt.name, ch, tt.want)
		}
		if strings.Contains(ch.Message, "dial") || strings.Contains(ch.Message, "127.0.0.1") {
			t.Errorf("%s: the dialer's text is answered: %q", tt.name, ch.Message)
		}
	}
	// A CA the machine doesn't trust: the system's roots, not the test's.
	c := Checker{HTTP: NewHTTPClient(nil, AllowLoopback())}
	if ch, _ := c.directory(context.Background(), dir.URL+"/directory"); ch.Result != Failed || !strings.Contains(ch.Message, "isn't trusted") {
		t.Errorf("an untrusted CA: %+v", ch)
	}
	for _, ip := range []string{"10.0.0.5", "192.168.1.22", "172.16.0.1", "203.0.113.9", "fd00::1"} {
		if refused(netip.MustParseAddr(ip), false) {
			t.Errorf("%s is refused; private and public addresses are allowed", ip)
		}
	}
}

// A provider's error never answers the credentials it was given.
func TestCredentialsScrubbed(t *testing.T) {
	c := Checker{DNS: fakeDNS{err: errors.New("token secret-token-123 is invalid")}}
	ch := c.credentials(context.Background(), resource.ACMEDNS{Provider: "cloudflare"}, map[string][]byte{"apiToken": []byte("secret-token-123")}, "lab.example.com")
	if ch.Result != Failed || strings.Contains(ch.Message, "secret-token-123") || !strings.Contains(ch.Message, resource.SecretSet) {
		t.Errorf("message = %q", ch.Message)
	}
}

// A failed request is answered by its kind, never its text.
func TestDialFailure(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want string
	}{
		{&url.Error{Op: "Get", URL: "https://acme.test", Err: &net.OpError{Op: "dial", Err: &blockedError{}}}, "doesn't connect to"},
		{&url.Error{Op: "Get", URL: "https://acme.test", Err: &net.DNSError{Err: "no such host", Name: "acme.test", IsNotFound: true}}, "doesn't resolve"},
		{&url.Error{Op: "Get", URL: "https://acme.test", Err: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}}, "isn't trusted"},
		{&url.Error{Op: "Get", URL: "https://acme.test", Err: x509.HostnameError{Certificate: &x509.Certificate{}, Host: "acme.test"}}, "isn't trusted"},
		{&url.Error{Op: "Get", URL: "https://acme.test", Err: context.DeadlineExceeded}, "in time"},
		{&url.Error{Op: "Get", URL: "https://10.0.0.5:8443", Err: &net.OpError{Op: "dial", Err: errors.New("connectex: connection refused")}}, "couldn't be reached"},
	} {
		if got := dialFailure(tt.err); !strings.Contains(got, tt.want) || strings.Contains(got, "10.0.0.5") || strings.Contains(got, "connectex") {
			t.Errorf("%v: %q, want %q", tt.err, got, tt.want)
		}
	}
}
