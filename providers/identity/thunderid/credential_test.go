package thunderid

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

type credentialBed struct {
	th   *fakeThunder
	srv  *httptest.Server
	kube *fakeAPI
	cred *Credential
	made int
	// began counts the notes before; beginErr fails them.
	began    int
	beginErr error
	now      time.Time
}

// newCredentialBed is a ThunderID whose administrator has the install's
// password, and no credential yet.
func newCredentialBed(t *testing.T) *credentialBed {
	t.Helper()
	b := &credentialBed{}
	b.th, b.srv = newFakeThunder(t, nil, nil)
	kube, client := newFake(t)
	b.kube = kube
	b.setSecret(adminSecretPath, AdminSecretKey, b.th.password)
	d := &Deployer{client: client}
	b.cred = d.Credential()
	d.RecordCredential(func(ctx context.Context, done bool) error {
		if done {
			b.made++
			return ctx.Err()
		}
		b.began++
		return b.beginErr
	})
	b.now = time.Unix(1_800_000_000, 0)
	b.cred.now = func() time.Time { return b.now }
	return b
}

func (b *credentialBed) setSecret(path, key, value string) {
	data, _ := json.Marshal(map[string][]byte{key: []byte(value)})
	b.kube.objects[path] = kubernetes.Object{APIVersion: "v1", Kind: "Secret", Data: data}
}

func (b *credentialBed) token(t *testing.T) (string, error) {
	tok, _, err := b.cred.token(t.Context(), b.srv.URL, b.srv.Client(), []string{installIssuer})
	return tok, err
}

func TestCredential_MadeOnceThenThePasswordIsNotUsed(t *testing.T) {
	b := newCredentialBed(t)
	for range 3 {
		if tok, err := b.token(t); err != nil || tok != "mgmt-token" {
			t.Fatalf("token = %q, %v", tok, err)
		}
	}
	if b.th.adminLogins != 1 || b.made != 1 {
		t.Errorf("%d administrator sign-ins and %d notices, want 1 and 1", b.th.adminLogins, b.made)
	}
	if got, _ := b.cred.read(t.Context()); got == "" || got != b.th.secret {
		t.Errorf("the Secret and ThunderID differ")
	}
	// The administrator changes their password.
	b.th.password = "another"
	if _, err := b.token(t); err != nil {
		t.Errorf("after the password changed: %v", err)
	}
}

// Whatever part is missing, it's put right with the secret that's stored.
func TestCredential_Repairs(t *testing.T) {
	for name, breakIt := range map[string]func(b *credentialBed){
		"a crash before ThunderID was told": func(b *credentialBed) { b.th.secret, b.th.role = "", false },
		"a crash before the role":           func(b *credentialBed) { b.th.role = false },
		"another secret in ThunderID":       func(b *credentialBed) { b.th.secret = "other" },
		"the Secret is gone (a restore)":    func(b *credentialBed) { delete(b.kube.objects, credentialSecretPath) },
	} {
		t.Run(name, func(t *testing.T) {
			b := newCredentialBed(t)
			if _, err := b.token(t); err != nil {
				t.Fatal(err)
			}
			breakIt(b)
			if _, err := b.token(t); err != nil {
				t.Fatalf("not repaired: %v", err)
			}
			if got, _ := b.cred.read(t.Context()); got != b.th.secret || !b.th.role || b.made != 2 {
				t.Errorf("same secret %t, role %t, made %d", got == b.th.secret, b.th.role, b.made)
			}
		})
	}
}

// With a password changed before the credential was made, the error names
// the command that helps, and the command's way works.
func TestCredential_PasswordChangedBefore(t *testing.T) {
	b := newCredentialBed(t)
	b.th.password = "changed-since"
	_, err := b.token(t)
	if !errors.Is(err, ErrAdminPassword) || !strings.Contains(err.Error(), "break-glass identity-credential") || strings.Contains(err.Error(), "pw-secret") {
		t.Fatalf("err = %v", err)
	}
	if _, ok := b.kube.objects[credentialSecretPath]; ok {
		t.Error("a Secret was written for a credential that wasn't made")
	}
	// The old password isn't tried again at every call.
	b.th.password = "pw-secret"
	if _, err := b.token(t); !errors.Is(err, ErrAdminPassword) || b.th.adminLogins != 0 {
		t.Errorf("tried again at once: %v, %d sign-ins", err, b.th.adminLogins)
	}
	b.th.password = "changed-since"
	renew := func(password string) (bool, error) {
		return b.cred.renew(t.Context(), b.srv.URL, b.srv.Client(), installIssuer, AdminUsername, password)
	}
	if _, err := renew("wrong"); !errors.Is(err, ErrAdminPassword) {
		t.Errorf("a wrong password: %v", err)
	}
	if made, err := renew("changed-since"); err != nil || !made {
		t.Fatalf("made = %t, %v", made, err)
	}
	if made, err := renew("whatever"); err != nil || made {
		t.Errorf("a working credential was made again: %t, %v", made, err)
	}
	if _, err := b.token(t); err != nil {
		t.Error(err)
	}
}

// ThunderID not answering says nothing about the credential: the
// administrator's password isn't tried.
func TestCredential_AnOutageIsNotARefusal(t *testing.T) {
	b := newCredentialBed(t)
	b.setSecret(credentialSecretPath, CredentialSecretKey, "s")
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth2/token" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer down.Close()
	_, _, err := b.cred.token(t.Context(), down.URL, down.Client(), []string{installIssuer})
	if err == nil || errors.Is(err, errCredentialRefused) || errors.Is(err, ErrAdminPassword) {
		t.Errorf("err = %v", err)
	}
}

// A connection kept from before ThunderID restarted fails on its next use:
// the sign-in is sent again on a new one.
func TestCredential_SurvivesARestartedServer(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked++; asked == 2 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			conn.Close()
			return
		}
		if len(r.Header.Values("Idempotency-Key")) != 0 {
			t.Error("the key was sent")
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "t", "scope": systemPermission})
	}))
	defer srv.Close()
	for range 2 {
		if _, _, err := credentialToken(t.Context(), srv.URL, srv.Client(), "s"); err != nil {
			t.Fatal(err)
		}
	}
	if asked != 3 {
		t.Errorf("asked %d times, want 3", asked)
	}
}

// Nothing is made that Activity doesn't know of, and a try cut short shows.
func TestCredential_RecordedBeforeItIsMade(t *testing.T) {
	b := newCredentialBed(t)
	b.beginErr = errors.New("the store is full")
	if _, err := b.token(t); !errors.Is(err, b.beginErr) || errors.Is(err, ErrAdminPassword) {
		t.Errorf("err = %v", err)
	}
	if _, ok := b.kube.objects[credentialSecretPath]; ok || b.th.secret != "" || b.made != 0 {
		t.Error("made without a record")
	}
	b.beginErr = nil
	if _, err := b.token(t); err != nil || b.began != 2 || b.made != 1 {
		t.Errorf("then: %v, began %d, made %d", err, b.began, b.made)
	}
}

// The cluster not answering isn't a missing password.
func TestCredential_AClusterOutageDoesNotBlameThePassword(t *testing.T) {
	b := newCredentialBed(t)
	down := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer down.Close()
	client, err := kubernetes.NewClient(kubernetes.Config{Host: down.URL,
		CAData: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: down.Certificate().Raw})})
	if err != nil {
		t.Fatal(err)
	}
	b.cred.client = client
	if _, err := b.token(t); err == nil || errors.Is(err, ErrAdminPassword) {
		t.Errorf("err = %v", err)
	}
	if _, err := AdminPassword(t.Context(), client); err == nil || errors.Is(err, kubernetes.ErrNotFound) || errors.Is(err, errNoPassword) {
		t.Errorf("reading the password: %v", err)
	}
}

// After a minute the password is tried again: someone may have put the
// right one in the Secret.
func TestCredential_TriesThePasswordAgainLater(t *testing.T) {
	b := newCredentialBed(t)
	b.setSecret(adminSecretPath, AdminSecretKey, "stale")
	if _, err := b.token(t); !errors.Is(err, ErrAdminPassword) {
		t.Fatal(err)
	}
	b.setSecret(adminSecretPath, AdminSecretKey, b.th.password)
	b.now = b.now.Add(refusedFor)
	if _, err := b.token(t); err != nil {
		t.Error(err)
	}
}

func (b *credentialBed) working(t *testing.T) (string, error) {
	return b.cred.working(t.Context(), b.srv.URL, b.srv.Client(), []string{installIssuer})
}

// What a platform backup gets always works: a refused one is made again, one
// that can't be is none at all, and no answer is an error.
func TestWorkingCredential(t *testing.T) {
	b := newCredentialBed(t)
	b.setSecret(credentialSecretPath, CredentialSecretKey, "never-told-to-ThunderID")
	if got, err := b.working(t); err != nil || got == "" || got != b.th.secret {
		t.Fatalf("a refused one isn't made again: %v", err)
	}
	b.setSecret(credentialSecretPath, CredentialSecretKey, "refused")
	b.setSecret(adminSecretPath, AdminSecretKey, "changed since")
	if got, err := b.working(t); got != "" || err != nil {
		t.Errorf("refused, and the password was changed: %v, %v", got != "", err)
	}
	b.srv.Close()
	b.now = b.now.Add(refusedFor)
	if got, err := b.working(t); got != "" || err == nil {
		t.Errorf("ThunderID is down: %v, %v", got != "", err)
	}
}

// A credential restored from a platform backup works at once: nobody signs
// in as the administrator, whose install password is no longer theirs.
func TestRestoreCredential(t *testing.T) {
	b := newCredentialBed(t)
	if _, err := b.token(t); err != nil {
		t.Fatal(err)
	}
	saved, err := b.working(t)
	if err != nil || saved == "" {
		t.Fatalf("read: %v", err)
	}
	// The new cluster, where an install was tried before.
	delete(b.kube.objects, credentialSecretPath)
	if got, err := b.cred.read(t.Context()); got != "" || err != nil {
		t.Fatalf("a missing one = %v, %v", got != "", err)
	}
	if err := RestoreCredential(t.Context(), b.cred.client, []byte(saved)); err != nil {
		t.Fatal(err)
	}
	if pw, err := AdminPassword(t.Context(), b.cred.client); err != nil || string(pw) == b.th.password || len(pw) < 12 {
		t.Errorf("the setup job's password: %v", err)
	}
	if tok, err := b.token(t); err != nil || tok != "mgmt-token" || b.th.adminLogins != 1 {
		t.Errorf("token = %q, %v, after %d administrator sign-ins", tok, err, b.th.adminLogins)
	}
	if err := RestoreCredential(t.Context(), b.cred.client, nil); err == nil {
		t.Error("an empty one was restored")
	}
}
