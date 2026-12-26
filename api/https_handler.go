package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/pem"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/httpscheck"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The platform's HTTPS setting (spec 034 plan decisions 1, 4, 12 and 13): one
// setting at "/", read by a Reader there, checked by a Contributor and
// changed by an Owner (T022: the domain says where sign-in sends its
// codes). A change is stored and answered 202; the HTTPS reconciler applies
// it. Secrets sent with it (the DNS provider's credentials) go to their
// Secret through reconcile.HTTPSSettings and are answered as
// resource.SecretSet, never their value. The check changes nothing. The
// internal CA's certificate is public: GET /v1/platform/https/ca answers
// without sign-in, on the outer mux.

// HTTPSOptions are what the HTTPS and certificates routes need.
type HTTPSOptions struct {
	// Settings changes the setting; nil is one over the store with no
	// Certificates provider (writes that carry a secret answer 503).
	Settings *reconcile.HTTPSSettings
	// Checker runs the check; a nil Resolver is this machine's.
	Checker httpscheck.Checker
	// CA is the internal CA's certificate, PEM; nil answers 503.
	CA func(ctx context.Context) ([]byte, error)
	// AddressNameZone is the wildcard DNS service whose names encode an
	// address (resource.AddressName); empty offers no address names.
	AddressNameZone string
	// ACMEDirectories are the ACME directories offered, the default first.
	ACMEDirectories []ACMEDirectoryOption
	// LocalAddresses are this machine's addresses, offered when the
	// primary Node's aren't known; nil is its interfaces'.
	LocalAddresses func() ([]netip.Addr, error)
	// ClusterRanges reads the cluster's own address ranges (its pod and
	// Service ranges; single addresses in it are the Nodes' and stay). The
	// addresses in a range are the cluster network's interfaces on the
	// machine, which no other machine reaches, so they're left out of the
	// addresses a record or an address name may use. Nil leaves none out.
	ClusterRanges func(context.Context) ([]netip.Prefix, error)
}

// WithHTTPS gives the HTTPS and certificates routes their parts.
func WithHTTPS(o HTTPSOptions) ServerOption {
	return func(so *serverOptions) { so.https = o }
}

// ACMEDirectoryOption is an ACME directory offered in the form.
type ACMEDirectoryOption struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	// Staging marks a CA's test directory: its certificates aren't trusted,
	// and its limits are wider (plan decision 2: try it first).
	Staging bool `json:"staging,omitempty"`
}

// HTTPSSpecBody is the setting's spec as the API takes and answers it.
type HTTPSSpecBody struct {
	DomainSource      resource.DomainSource      `json:"domainSource"`
	Domain            string                     `json:"domain,omitempty"`
	CertificateSource resource.CertificateSource `json:"certificateSource,omitempty"`
	ACME              *ACMEBody                  `json:"acme,omitempty"`
}

// ACMEBody is the ACME source's settings.
type ACMEBody struct {
	Directory string      `json:"directory"`
	Email     string      `json:"email,omitempty"`
	DNS       ACMEDNSBody `json:"dns"`
}

// ACMEDNSBody is the DNS provider that proves control of the domain.
// Credentials are its secret fields: their values in a request (where
// resource.SecretSet keeps the stored one), resource.SecretSet in an answer.
// Serendip names the Secret they're kept in.
type ACMEDNSBody struct {
	Provider    string            `json:"provider"`
	Settings    map[string]string `json:"settings,omitempty"`
	Credentials map[string]string `json:"credentials,omitempty"`
}

// HTTPSPut is PUT /v1/platform/https's body, and the check's.
type HTTPSPut struct {
	HTTPSSpecBody
	// Generation, when given, must be the stored one (409 otherwise).
	Generation *int64 `json:"generation,omitempty"`
}

// HTTPSView is GET /v1/platform/https's answer.
type HTTPSView struct {
	Spec       HTTPSSpecBody                 `json:"spec"`
	Generation int64                         `json:"generation"`
	UpdatedBy  string                        `json:"updatedBy,omitempty"`
	UpdatedAt  *time.Time                    `json:"updatedAt,omitempty"`
	Imported   *resource.ImportedCertificate `json:"imported,omitempty"`
	Status     resource.HTTPSStatus          `json:"status"`
	Options    HTTPSFormOptions              `json:"options"`
	// ClientUpdates are what people and machines must do after the change
	// just made: answered by PUT only, empty when nothing they use changed.
	ClientUpdates []reconcile.ClientUpdate `json:"clientUpdates,omitempty"`
}

// HTTPSFormOptions are the form's choices.
type HTTPSFormOptions struct {
	// Combinations are each domain source's certificate sources.
	Combinations    map[resource.DomainSource][]resource.CertificateSource `json:"combinations"`
	DNSProviders    []DNSProviderView                                      `json:"dnsProviders"`
	ACMEDirectories []ACMEDirectoryOption                                  `json:"acmeDirectories"`
	// Addresses are the primary Node's (or, AddressesFrom "thisMachine",
	// this machine's): what the records may point at.
	Addresses     []string `json:"addresses"`
	AddressesFrom string   `json:"addressesFrom"`
	// AddressNames are the address names for Addresses' IPv4 ones.
	AddressNames []string `json:"addressNames"`
	// Records are the records to make for the stored own domain.
	Records []httpscheck.Record `json:"records,omitempty"`
	// PublicAddresses are the Node's internet addresses, which Records
	// leave out while it has another (httpscheck.Report's).
	PublicAddresses []string `json:"publicAddresses,omitempty"`
}

// DNSProviderView is a DNS provider and its fields, for the form.
type DNSProviderView struct {
	Name   string         `json:"name"`
	Title  string         `json:"title"`
	Tested bool           `json:"tested"`
	Fields []DNSFieldView `json:"fields"`
}

// DNSFieldView is one setting or credential a DNS provider takes.
type DNSFieldView struct {
	Name        string `json:"name"`
	Secret      bool   `json:"secret,omitempty"`
	Required    bool   `json:"required,omitempty"`
	With        string `json:"with,omitempty"`
	Description string `json:"description,omitempty"`
}

// HTTPSCheckView is the check's answer.
type HTTPSCheckView struct {
	httpscheck.Report
	// AddressesFrom says whose addresses NodeAddresses are.
	AddressesFrom string `json:"addressesFrom"`
}

// CAView is GET /v1/platform/https/ca's answer: the internal CA's
// certificate, for clients to trust, and its fingerprint to compare.
type CAView struct {
	// Certificate is PEM.
	Certificate string `json:"certificate"`
	// SHA256 is the certificate's fingerprint, lower-case hex of its DER.
	SHA256 string `json:"sha256"`
}

// Where the addresses offered came from.
const (
	addressesPrimaryNode = "primaryNode"
	addressesThisMachine = "thisMachine"
)

type httpsHandler struct {
	o     HTTPSOptions
	nodes store.Store[resource.NodeSpec, resource.NodeStatus]
	// checks bounds the checks under way: each makes lookups for up to
	// 20 s, and the lowest tier is one small machine.
	checks chan struct{}
	caKept caCache
	// ranges keeps the cluster's ranges a minute: every read of the
	// setting would otherwise ask the cluster twice.
	rangesMu sync.Mutex
	ranges   []netip.Prefix
	rangesAt time.Time
}

const (
	// rangesKept is how long the cluster's ranges are kept.
	rangesKept = time.Minute
	// rangesTimeout bounds one read of them: the page is most needed when
	// the cluster is in trouble.
	rangesTimeout = 5 * time.Second
)

// maxChecks is how many checks run at once, the API's and setup's.
const maxChecks = 2

// caCache keeps the internal CA's answer a while: the route is public,
// and each read is a read of the cluster.
type caCache struct {
	mu    sync.Mutex
	view  *CAView
	until time.Time
}

// How long the CA's answer, or its failure, is kept, and how long one read
// of it may take.
const (
	caKeep        = time.Minute
	caKeepFailed  = 10 * time.Second
	caReadTimeout = 5 * time.Second
)

// newHTTPSHandler is the HTTPS routes' handler, with o's gaps filled.
func newHTTPSHandler(db *sql.DB, o HTTPSOptions) *httpsHandler {
	if o.Settings == nil {
		o.Settings = reconcile.NewHTTPSSettings(reconcile.HTTPSSettingsOptions{Store: sqlite.NewHTTPS(db)})
	}
	if o.Checker.Resolver == nil {
		o.Checker.Resolver = httpscheck.SystemResolver{}
	}
	if o.Checker.HTTP == nil {
		o.Checker.HTTP = httpscheck.NewHTTPClient(nil)
	}
	if o.LocalAddresses == nil {
		o.LocalAddresses = interfaceAddresses
	}
	return &httpsHandler{o: o, nodes: sqlite.NewStore[resource.NodeSpec, resource.NodeStatus](db, resource.KindNode), checks: make(chan struct{}, maxChecks)}
}

// httpsRoutes are the routes' rules, all decided at "/". Removing the
// uploaded certificate is decided at it, and records an Approval naming it
// (targetSingleton).
func httpsRoutes() map[string]rule {
	return map[string]rule{
		"GET /v1/platform/https":                    {action: policy.Action{Name: policy.ActionHTTPSRead}, target: targetRoot, kind: resource.KindHTTPS},
		"PUT /v1/platform/https":                    {action: policy.Action{Name: policy.ActionHTTPSWrite}, target: targetRoot, kind: resource.KindHTTPS},
		"POST /v1/platform/https/check":             {action: policy.Action{Name: policy.ActionHTTPSCheck}, target: targetRoot, kind: resource.KindHTTPS},
		"GET /v1/platform/certificates":             {action: policy.Action{Name: policy.ActionCertificatesRead}, target: targetRoot, kind: resource.KindImportedCertificate},
		"PUT /v1/platform/certificates/imported":    {action: policy.Action{Name: policy.ActionCertificatesWrite}, target: targetRoot, kind: resource.KindImportedCertificate},
		"DELETE /v1/platform/certificates/imported": {action: policy.Action{Name: policy.ActionCertificatesDelete}, target: targetSingleton, kind: resource.KindImportedCertificate},
	}
}

func (h *httpsHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/platform/https", h.get)
	mux.HandleFunc("PUT /v1/platform/https", h.put)
	mux.HandleFunc("POST /v1/platform/https/check", h.check)
	mux.HandleFunc("GET /v1/platform/certificates", h.certificates)
	mux.HandleFunc("PUT /v1/platform/certificates/imported", h.importCertificate)
	mux.HandleFunc("DELETE /v1/platform/certificates/imported", h.removeImported)
}

func (h *httpsHandler) get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, err := h.o.Settings.Get(ctx)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.view(ctx, s))
}

func (h *httpsHandler) put(w http.ResponseWriter, r *http.Request) {
	var body HTTPSPut
	if !decodeStrict(w, r, &body) {
		return
	}
	ctx := r.Context()
	s, before, err := h.o.Settings.Put(ctx, changeOf(body))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	v := h.view(ctx, s)
	fp := ""
	if s.Spec.CertificateSource == resource.CertificateInternalCA {
		if ca := h.caView(ctx, audit.RequestIDFrom(ctx)); ca != nil {
			fp = ca.SHA256
		}
	}
	v.ClientUpdates = reconcile.ClientUpdates(before, s.Spec, fp)
	writeJSON(w, http.StatusAccepted, v)
}

// check checks a draft against the stored setting and writes nothing.
func (h *httpsHandler) check(w http.ResponseWriter, r *http.Request) {
	var body HTTPSPut
	if !decodeStrict(w, r, &body) {
		return
	}
	ctx := r.Context()
	cur, err := h.o.Settings.Get(ctx)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	h.writeCheck(w, r, cur, changeOf(body))
}

// writeCheck prepares c against cur and answers the check's report: the
// API's route and setup's share it. At most maxChecks run at once; another
// is answered 429.
func (h *httpsHandler) writeCheck(w http.ResponseWriter, r *http.Request, cur resource.HTTPSSetting, c reconcile.HTTPSChange) {
	p, err := h.o.Settings.Prepare(c, cur)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	select {
	case h.checks <- struct{}{}:
		defer func() { <-h.checks }()
	default:
		w.Header().Set("Retry-After", "5")
		WriteProblem(w, http.StatusTooManyRequests, "checks under way", "another check is running; try again in a few seconds", audit.RequestIDFrom(r.Context()))
		return
	}
	var creds map[string][]byte
	if len(p.Credentials) > 0 {
		creds = p.Credentials
	}
	addrs, from := h.addresses(r.Context())
	rep := h.o.Checker.Run(r.Context(), httpscheck.Input{Spec: p.Spec, Credentials: creds, NodeAddresses: addrs, Imported: cur.Imported})
	writeJSON(w, http.StatusOK, HTTPSCheckView{Report: rep, AddressesFrom: from})
}

// changeOf is body as a change; credentials as bytes.
func changeOf(body HTTPSPut) reconcile.HTTPSChange {
	c := reconcile.HTTPSChange{Spec: specOf(body.HTTPSSpecBody), Generation: body.Generation}
	if body.ACME != nil && len(body.ACME.DNS.Credentials) > 0 {
		c.Credentials = make(map[string][]byte, len(body.ACME.DNS.Credentials))
		for k, v := range body.ACME.DNS.Credentials {
			c.Credentials[k] = []byte(v)
		}
	}
	return c
}

// specOf is b's spec, without its credentials.
func specOf(b HTTPSSpecBody) resource.HTTPSSpec {
	s := resource.HTTPSSpec{DomainSource: b.DomainSource, Domain: b.Domain, CertificateSource: b.CertificateSource}
	if b.ACME != nil {
		s.ACME = &resource.ACMESettings{Directory: b.ACME.Directory, Email: b.ACME.Email,
			DNS: resource.ACMEDNS{Provider: b.ACME.DNS.Provider, Settings: b.ACME.DNS.Settings}}
	}
	return s
}

// specBody is spec as answered: credentials as resource.SecretSet.
func specBody(spec resource.HTTPSSpec, settings *reconcile.HTTPSSettings) HTTPSSpecBody {
	b := HTTPSSpecBody{DomainSource: spec.DomainSource, Domain: spec.Domain, CertificateSource: spec.CertificateSource}
	if a := spec.ACME; a != nil {
		b.ACME = &ACMEBody{Directory: a.Directory, Email: a.Email,
			DNS: ACMEDNSBody{Provider: a.DNS.Provider, Settings: a.DNS.Settings, Credentials: settings.CredentialsView(spec)}}
	}
	return b
}

// view is s as GET answers it, with the form's options.
func (h *httpsHandler) view(ctx context.Context, s resource.HTTPSSetting) HTTPSView {
	v := HTTPSView{Spec: specBody(s.Spec, h.o.Settings), Generation: s.Generation, UpdatedBy: s.UpdatedBy, Imported: s.Imported, Status: s.Status}
	if !s.UpdatedAt.IsZero() {
		v.UpdatedAt = &s.UpdatedAt
	}
	if v.Status.Conditions == nil {
		v.Status.Conditions = []resource.Condition{}
	}
	addrs, from := h.addresses(ctx)
	v.Options = formOptions(h.o, addrs, from)
	if s.Spec.DomainSource == resource.DomainOwn {
		usable := httpscheck.Usable(addrs)
		v.Options.Records = httpscheck.Records(s.Spec.Domain, usable)
		v.Options.PublicAddresses = httpscheck.PublicOnes(usable)
	}
	return v
}

// formOptions are the form's choices for addrs.
func formOptions(o HTTPSOptions, addrs []netip.Addr, from string) HTTPSFormOptions {
	usable := httpscheck.Usable(addrs)
	out := HTTPSFormOptions{Combinations: resource.HTTPSCombinations(), DNSProviders: []DNSProviderView{},
		ACMEDirectories: o.ACMEDirectories, Addresses: []string{}, AddressesFrom: from, AddressNames: []string{}}
	if out.ACMEDirectories == nil {
		out.ACMEDirectories = []ACMEDirectoryOption{}
	}
	for _, p := range o.Settings.DNSProviders() {
		pv := DNSProviderView{Name: p.Name, Title: p.Title, Tested: p.Tested, Fields: []DNSFieldView{}}
		for _, f := range p.Fields {
			pv.Fields = append(pv.Fields, DNSFieldView{Name: f.Name, Secret: f.Secret, Required: f.Required, With: f.With, Description: f.Description})
		}
		out.DNSProviders = append(out.DNSProviders, pv)
	}
	for _, a := range usable {
		out.Addresses = append(out.Addresses, a.String())
	}
	// Address names leave public addresses out while another IPv4 address
	// is left, as records do: the wizard recommends the first.
	var v4 []netip.Addr
	for _, a := range usable {
		if a.Is4() {
			v4 = append(v4, a)
		}
	}
	for _, a := range httpscheck.ForRecords(v4) {
		if o.AddressNameZone == "" {
			break
		}
		if name, err := resource.AddressName(a, o.AddressNameZone); err == nil {
			out.AddressNames = append(out.AddressNames, name)
		}
	}
	return out
}

// addresses are the primary Node's addresses, from its agent's report; or,
// when no primary Node has reported, this machine's, where serendipd runs.
func (h *httpsHandler) addresses(ctx context.Context) ([]netip.Addr, string) {
	nodes, err := h.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		log.Printf("api: https: read the Nodes: %v", err)
	}
	for _, n := range nodes {
		if !n.Status.Primary || n.Status.Report == nil {
			continue
		}
		var out []netip.Addr
		for _, s := range n.Status.Report.Addresses {
			if p, err := netip.ParsePrefix(s); err == nil {
				out = append(out, p.Addr())
			} else if a, err := netip.ParseAddr(s); err == nil {
				out = append(out, a)
			}
		}
		if len(out) > 0 {
			return h.outsideCluster(ctx, out), addressesPrimaryNode
		}
	}
	local, err := h.o.LocalAddresses()
	if err != nil {
		log.Printf("api: https: read this machine's addresses: %v", err)
	}
	return h.outsideCluster(ctx, local), addressesThisMachine
}

// outsideCluster is addrs without those in the cluster's own ranges (a
// pod network's interface on the machine, found live on spec 034 T019's
// node). What could be read of the ranges counts; with none, addrs stay.
func (h *httpsHandler) outsideCluster(ctx context.Context, addrs []netip.Addr) []netip.Addr {
	if h.o.ClusterRanges == nil || len(addrs) == 0 {
		return addrs
	}
	h.rangesMu.Lock()
	ranges, fresh := h.ranges, !h.rangesAt.IsZero() && time.Since(h.rangesAt) <= rangesKept
	h.rangesMu.Unlock()
	if !fresh {
		rctx, cancel := context.WithTimeout(ctx, rangesTimeout)
		read, err := h.o.ClusterRanges(rctx)
		cancel()
		h.rangesMu.Lock()
		switch {
		case err == nil:
			h.ranges, h.rangesAt = read, time.Now()
		case len(read) > 0:
			// Part read: added to what was known, so a range whose read
			// failed this time isn't dropped.
			log.Printf("api: https: read the cluster's ranges (what was read is added): %v", err)
			for _, p := range read {
				if !slices.Contains(h.ranges, p) {
					h.ranges = append(h.ranges, p)
				}
			}
			h.rangesAt = time.Now()
		default:
			log.Printf("api: https: read the cluster's ranges (the last ones are used): %v", err)
		}
		ranges = h.ranges
		h.rangesMu.Unlock()
	}
	var out []netip.Addr
	for _, a := range addrs {
		a = a.Unmap()
		if !slices.ContainsFunc(ranges, func(p netip.Prefix) bool { return p.Bits() < p.Addr().BitLen() && p.Contains(a) }) {
			out = append(out, a)
		}
	}
	return out
}

// interfaceAddresses are this machine's interfaces' addresses.
func interfaceAddresses() ([]netip.Addr, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr())
		}
	}
	return out, nil
}

// ca is GET /v1/platform/https/ca, without sign-in: the internal CA's
// certificate is what clients are asked to trust (plan decision 12). The
// answer, or its failure, is kept a while (caKeep, caKeepFailed), one read
// at a time.
func (h *httpsHandler) ca(w http.ResponseWriter, r *http.Request) {
	reqID := audit.RequestIDFrom(r.Context())
	view := h.caView(r.Context(), reqID)
	if view == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "capability not ready", "the internal CA isn't available yet; retry later", reqID)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// caView is the CA's answer, from the cache or read now; nil when it isn't
// available.
func (h *httpsHandler) caView(ctx context.Context, reqID string) *CAView {
	c := &h.caKept
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if now.Before(c.until) {
		return c.view
	}
	c.view, c.until = nil, now.Add(caKeepFailed)
	if h.o.CA == nil {
		return nil
	}
	// Its own bound, not the caller's: the read holds the lock every other
	// caller waits on, and one caller hanging up mustn't make everyone's
	// answer a failure for caKeepFailed (T022's review).
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), caReadTimeout)
	defer cancel()
	certPEM, err := h.o.CA(rctx)
	if err != nil {
		log.Printf("api: https: read the internal CA (request %s): %v", reqID, err)
		return nil
	}
	block, _ := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		log.Printf("api: https: the internal CA isn't a PEM certificate (request %s)", reqID)
		return nil
	}
	sum := sha256.Sum256(block.Bytes)
	c.view = &CAView{Certificate: string(pem.EncodeToMemory(block)), SHA256: hex.EncodeToString(sum[:])}
	c.until = now.Add(caKeep)
	return c.view
}
