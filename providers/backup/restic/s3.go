package restic

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/notify"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	defaultRegion = "us-east-1"
	// maxAnswer caps what's read back from the store.
	maxAnswer = 64 << 10
	// cleanupTimeout is the test object's delete, when the check itself
	// ran out of time.
	cleanupTimeout = 2 * time.Second
)

// Provider checks vaults. It never logs, and its errors name no credential
// and quote nothing the store says except a short error code: an S3 error's
// text can repeat the access key.
type Provider struct {
	// transport dials through the address check that keeps requests off
	// the cluster's own addresses.
	transport func(roots *x509.CertPool) *http.Transport
	// located says whether the cluster's own addresses are known yet.
	located func() bool
	now     func() time.Time
	// cluster is where backups run; nil without one.
	cluster *kubernetes.Client
}

var _ reconcile.BackupProvider = (*Provider)(nil)

// NewProvider returns a Provider that connects through client's address
// check.
func NewProvider(client *notify.Client) *Provider {
	return &Provider{transport: client.CheckedTransport, located: client.Check.Known, now: time.Now}
}

func fail(reason, format string, args ...any) error {
	return &reconcile.VaultError{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// CheckVault writes, reads, lists and deletes a small object under the
// vault's prefix. Its name is the vault's own, so a check that was cut
// short leaves one object at most, and the next check removes it.
func (p *Provider) CheckVault(ctx context.Context, a reconcile.BackupAccess) error {
	c, done, err := p.client(a)
	if err != nil {
		return err
	}
	defer done()

	body := make([]byte, 32)
	_, _ = rand.Read(body) // never fails (crypto/rand)
	body = []byte(hex.EncodeToString(body))
	key := strings.TrimPrefix(a.Prefix+"/.serendip-check-"+a.VaultID, "/")

	if _, err := c.do(ctx, "write to", http.MethodPut, key, nil, body); err != nil {
		return err
	}
	err = c.readBack(ctx, key, body, a.Prefix)
	// Deleted whatever the read said, and even if the time ran out.
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	if ctx.Err() == nil {
		cancel()
		dctx, cancel = context.WithCancel(ctx)
	}
	defer cancel()
	_, derr := c.do(dctx, "delete from", http.MethodDelete, key, nil, nil)
	if err != nil {
		return err
	}
	return derr
}

// client connects to a's store. done closes its connections.
func (p *Provider) client(a reconcile.BackupAccess) (c *s3Client, done func(), err error) {
	if !p.located() {
		return nil, nil, fail(reconcile.ReasonLocationUnknown, "the cluster's own addresses aren't known yet, so Serendip can't tell whether the store is on this cluster")
	}
	var roots *x509.CertPool
	if a.CACertificate != "" {
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM([]byte(a.CACertificate)) {
			return nil, nil, fail(reconcile.ReasonBadCertificate, "caCertificate holds no certificate that can be read")
		}
	}
	base, err := url.Parse(a.Endpoint)
	if err != nil || base.Host == "" {
		return nil, nil, fail(reconcile.ReasonUnreachable, "the endpoint isn't a URL")
	}
	tr := p.transport(roots)
	return &s3Client{base: base, access: a, now: p.now, http: &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, tr.CloseIdleConnections, nil
}

// readBack reads the object and lists the prefix: a backup needs both.
func (c *s3Client) readBack(ctx context.Context, key string, want []byte, prefix string) error {
	got, err := c.do(ctx, "read from", http.MethodGet, key, nil, nil)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return fail(reconcile.ReasonUnexpectedAnswer, "the test object came back different from what was written")
	}
	if prefix != "" {
		prefix += "/"
	}
	_, err = c.do(ctx, "list", http.MethodGet, "", url.Values{"list-type": {"2"}, "max-keys": {"1"}, "prefix": {prefix}}, nil)
	return err
}

// s3Client makes signed requests to one bucket.
type s3Client struct {
	base   *url.URL
	access reconcile.BackupAccess
	http   *http.Client
	now    func() time.Time
	// wrote is set once a write passed: the credentials are good, so a
	// later refusal is about permissions.
	wrote bool
}

// do sends one request. what completes "may not ... the bucket".
func (c *s3Client) do(ctx context.Context, what, method, key string, query url.Values, body []byte) ([]byte, error) {
	path := "/" + c.access.Bucket
	if key != "" {
		path += "/" + key
	}
	// Bucket, key and prefix hold no character that needs escaping
	// (resource.ValidateBackupVault), so the path signed is the path sent.
	u := url.URL{Scheme: c.base.Scheme, Host: c.base.Host, Path: path, RawQuery: canonicalQuery(query)}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(string(body)))
	if err != nil {
		return nil, fail(reconcile.ReasonUnreachable, "the endpoint isn't a URL")
	}
	sign(req, body, c.access, c.now())
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.connectError(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, c.connectError(err)
	}
	if resp.StatusCode/100 == 2 {
		c.wrote = c.wrote || method == http.MethodPut
		return answer, nil
	}
	return nil, c.refusal(what, resp.StatusCode, answer)
}

// errNoObject is the answer for an object that isn't there.
var errNoObject = fail(reconcile.ReasonUnexpectedAnswer, "the store has no such object")

var codeRE = regexp.MustCompile(`^[A-Za-z]{1,64}$`)

// refusal turns the store's answer into a reason. Only its code is shown.
func (c *s3Client) refusal(what string, status int, answer []byte) error {
	var e struct {
		Code   string `xml:"Code"`
		Region string `xml:"Region"`
	}
	_ = xml.Unmarshal(answer, &e) // not every answer is an S3 error
	code := e.Code
	if !codeRE.MatchString(code) || code == c.access.AccessKey || code == c.access.SecretKey {
		code = "no S3 error code"
	}
	said := fmt.Sprintf("HTTP %d, %s", status, code)
	bucket := c.access.Bucket
	switch {
	case code == "NoSuchBucket":
		return fail(reconcile.ReasonNoSuchBucket, "the store has no bucket %q", bucket)
	case code == "NoSuchKey":
		return errNoObject
	case code == "RequestTimeTooSkewed":
		return fail(reconcile.ReasonClockSkew, "this machine's clock and the store's differ too much for a signed request")
	case code == "AuthorizationHeaderMalformed" || code == "PermanentRedirect" || code == "TemporaryRedirect" || code == "AuthorizationQueryParametersError":
		return fail(reconcile.ReasonWrongRegion, "the store doesn't serve bucket %q in region %q (%s); set the region it expects", bucket, regionOf(c.access), said)
	case (status == http.StatusUnauthorized || status == http.StatusForbidden) && c.wrote:
		return fail(reconcile.ReasonMissingPermission, "the credentials may write to bucket %q but not %s it (%s); backups need to write, read, list and delete", bucket, what, said)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fail(reconcile.ReasonBadCredentials, "the store refused the credentials: the access key or secret key is wrong, or they may not write to bucket %q (%s)", bucket, said)
	case status >= 500 || status == http.StatusTooManyRequests:
		return fail(reconcile.ReasonUnreachable, "the store answered but can't serve requests now (%s)", said)
	}
	return fail(reconcile.ReasonUnexpectedAnswer, "the store refused to %s bucket %q (%s); check that the endpoint is an S3 one", what, bucket, said)
}

// connectError says why no answer came back, naming only the host.
func (c *s3Client) connectError(err error) error {
	host := c.base.Host
	var (
		unknownCA x509.UnknownAuthorityError
		hostname  x509.HostnameError
		invalid   x509.CertificateInvalidError
		verify    *tls.CertificateVerificationError
		record    tls.RecordHeaderError
		ne        net.Error
	)
	switch {
	case errors.Is(err, notify.ErrClusterAddress):
		return fail(reconcile.ReasonOnThisCluster, "%s is an address of this cluster; a backup there is lost together with the cluster", host)
	case errors.Is(err, notify.ErrRefusedAddress):
		return fail(reconcile.ReasonAddressRefused, "%s leads to a loopback, link-local or reserved address, which backups never use", host)
	case errors.As(err, &hostname):
		return fail(reconcile.ReasonBadCertificate, "%s's certificate is for another name", host)
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return fail(reconcile.ReasonBadCertificate, "%s's certificate has expired or isn't valid yet", host)
	case errors.As(err, &unknownCA), errors.As(err, &invalid), errors.As(err, &verify):
		return fail(reconcile.ReasonBadCertificate, "%s's certificate isn't signed by an authority Serendip trusts; set caCertificate to its authority's", host)
	case errors.As(err, &record), strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
		return fail(reconcile.ReasonUnreachable, "%s doesn't speak HTTPS on that port", host)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return fail(reconcile.ReasonUnreachable, "%s didn't answer in time", host)
	case strings.Contains(err.Error(), "no such host"):
		return fail(reconcile.ReasonUnreachable, "there's no host named %s", c.base.Hostname())
	}
	return fail(reconcile.ReasonUnreachable, "can't connect to %s", host)
}

func regionOf(a reconcile.BackupAccess) string {
	if a.Region == "" {
		return defaultRegion
	}
	return a.Region
}

// canonicalQuery is q encoded as a signature needs it: sorted, with a
// space as %20.
func canonicalQuery(q url.Values) string { return strings.ReplaceAll(q.Encode(), "+", "%20") }

// sign adds AWS Signature Version 4 headers for S3.
func sign(req *http.Request, body []byte, a reconcile.BackupAccess, now time.Time) {
	now = now.UTC()
	stamp, day := now.Format("20060102T150405Z"), now.Format("20060102")
	sum := sha256.Sum256(body)
	payload := hex.EncodeToString(sum[:])
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", payload)

	const signed = "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), req.URL.RawQuery,
		"host:" + req.URL.Host, "x-amz-content-sha256:" + payload, "x-amz-date:" + stamp, "", signed, payload}, "\n")
	scope := day + "/" + regionOf(a) + "/s3/aws4_request"
	csum := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(csum[:])

	k := []byte("AWS4" + a.SecretKey)
	for _, part := range []string{day, regionOf(a), "s3", "aws4_request", toSign} {
		h := hmac.New(sha256.New, k)
		h.Write([]byte(part))
		k = h.Sum(nil)
	}
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+a.AccessKey+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(k))
}
