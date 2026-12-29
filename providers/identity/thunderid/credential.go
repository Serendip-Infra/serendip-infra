package thunderid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	// credentialClientID names Serendip's own application in ThunderID, and
	// the role that lets it manage ThunderID (spec 040 plan decision 1).
	credentialClientID = "serendipd"
	// CredentialSecretName is the Secret with its client secret, in
	// Namespace, under CredentialSecretKey.
	CredentialSecretName = "serendip-identity-client"
	CredentialSecretKey  = "clientSecret"

	credentialSecretPath = "/api/v1/namespaces/" + Namespace + "/secrets/" + CredentialSecretName
	// systemResourceServerID is ThunderID's own resource server, whose
	// "system" permission is all of its management API.
	systemResourceServerID = "01900000-0000-7000-8000-000000000020"
	systemPermission       = "system"
)

// ErrAdminPassword says that Serendip has no working credential of its own
// in ThunderID, and couldn't sign in as the administrator to make one:
// usually because their password was changed since the install.
var ErrAdminPassword = errors.New("thunderid: Serendip needs the administrator's current password once: run `serendipd break-glass identity-credential` on the server (docs/architecture/identity.md has the whole line)")

// errCredentialRefused is ThunderID refusing Serendip's credential, or
// giving it no permission: it has to be made, or made again.
var errCredentialRefused = errors.New("ThunderID refused Serendip's credential")

// Credential is how serendipd signs in to ThunderID's management API: as an
// application of its own, with a secret in the cluster, not as a person.
//
// The administrator's password makes it, once: on a fresh install, and on
// one from before it existed. The Secret is written before ThunderID is
// told, so whatever a crash leaves behind, the next try finishes. After
// that the password can change without serendipd noticing.
//
// Safe for concurrent use.
type Credential struct {
	client   *kubernetes.Client
	username func() string
	// turn (a one-slot semaphore, so a wait honours its context) keeps two
	// callers from making the credential at once.
	turn chan struct{}
	// record notes that the credential is about to be made (or made again),
	// then that it was. Nothing is written unless the first is noted.
	record CredentialRecorder
	// refusedAt is when the administrator's password was last refused:
	// it isn't tried again for refusedFor.
	refusedAt time.Time
	now       func() time.Time
}

// CredentialRecorder writes to the audit log that serendipd's credential is
// being made, and with done that it was.
type CredentialRecorder func(ctx context.Context, done bool) error

const (
	refusedFor = time.Minute
	// recordTimeout bounds the second note, which outlives its caller.
	recordTimeout = 10 * time.Second
)

func newCredential(client *kubernetes.Client, username func() string) *Credential {
	return &Credential{client: client, username: username, turn: make(chan struct{}, 1), now: time.Now}
}

// token signs in and answers a management token and how long it lasts.
// base and hc must keep the Authorization header (ADR 0015). issuers are
// where the administrator can sign in, tried in turn, should the credential
// have to be made.
func (c *Credential) token(ctx context.Context, base string, hc *http.Client, issuers []string) (string, time.Duration, error) {
	if err := c.take(ctx); err != nil {
		return "", 0, err
	}
	defer c.release()
	secret, err := c.read(ctx)
	if err != nil {
		return "", 0, err
	}
	if secret != "" {
		tok, life, err := credentialToken(ctx, base, hc, secret)
		if !errors.Is(err, errCredentialRefused) {
			return tok, life, err
		}
	}
	if !c.refusedAt.IsZero() && c.now().Sub(c.refusedAt) < refusedFor {
		return "", 0, ErrAdminPassword
	}
	password, err := AdminPassword(ctx, c.client)
	if errors.Is(err, kubernetes.ErrNotFound) || errors.Is(err, errNoPassword) {
		return "", 0, errors.Join(ErrAdminPassword, err)
	}
	if err != nil {
		return "", 0, err
	}
	tok, life, err := c.make(ctx, base, hc, issuers, c.username(), string(password), secret)
	c.refusedAt = time.Time{}
	if errors.Is(err, ErrAdminPassword) {
		c.refusedAt = c.now()
	}
	return tok, life, err
}

// MakeCredential makes the credential, or makes it work again, signing in as username
// with password: for an administrator whose password isn't the install's
// any more. A credential that works is left as it is, and made is false.
func (d *Deployer) MakeCredential(ctx context.Context, username, password string) (made bool, err error) {
	issuer, err := d.InstalledIssuer(ctx)
	if err != nil {
		return false, err
	}
	if issuer == "" {
		return false, errors.New("thunderid: it isn't installed yet")
	}
	return d.Credential().renew(ctx, tunnelBase, managementClient(d.client), issuer, username, password)
}

func (c *Credential) renew(ctx context.Context, base string, hc *http.Client, issuer, username, password string) (made bool, err error) {
	if err := c.take(ctx); err != nil {
		return false, err
	}
	defer c.release()
	secret, err := c.read(ctx)
	if err != nil {
		return false, err
	}
	if secret != "" {
		if _, _, err := credentialToken(ctx, base, hc, secret); !errors.Is(err, errCredentialRefused) {
			return false, err
		}
	}
	_, _, err = c.make(ctx, base, hc, []string{issuer}, username, password, secret)
	return err == nil, err
}

// WorkingCredential answers the credential's secret for a platform backup
// (spec 040 plan decision 13), after signing in with it: one that ThunderID
// refuses would lock serendipd out of the restored install. It's made, or
// made again, first if need be. "" is an install where that needs the
// administrator's current password (ErrAdminPassword).
func (d *Deployer) WorkingCredential(ctx context.Context) (string, error) {
	issuer, err := d.InstalledIssuer(ctx)
	if err != nil {
		return "", err
	}
	return d.Credential().working(ctx, tunnelBase, noRedirects(managementClient(d.client)), []string{issuer})
}

func (c *Credential) working(ctx context.Context, base string, hc *http.Client, issuers []string) (string, error) {
	switch _, _, err := c.token(ctx, base, hc, issuers); {
	case errors.Is(err, ErrAdminPassword):
		return "", nil
	case err != nil:
		return "", err
	}
	return c.read(ctx)
}

func (c *Credential) take(ctx context.Context) error {
	select {
	case c.turn <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("thunderid: wait to sign in: %w", ctx.Err())
	}
}

func (c *Credential) release() { <-c.turn }

// make signs in as the administrator, has the application and its role be
// as they should with secret (a new one when it's ""), and proves them by
// signing in with them.
func (c *Credential) make(ctx context.Context, base string, hc *http.Client, issuers []string, username, password, secret string) (string, time.Duration, error) {
	fail := func(err error) (string, time.Duration, error) {
		return "", 0, fmt.Errorf("thunderid: make Serendip's credential: %w", err)
	}
	admin, err := managementTokenFirst(ctx, base, noRedirects(hc), issuers, username, password)
	if errors.Is(err, errNotAccepted) {
		return "", 0, errors.Join(ErrAdminPassword, err)
	}
	if err != nil {
		return fail(err)
	}
	if c.record != nil {
		if err := c.record(ctx, false); err != nil {
			return fail(fmt.Errorf("not recorded, so not made: %w", err))
		}
	}
	if secret == "" {
		if secret, err = c.write(ctx); err != nil {
			return fail(err)
		}
	}
	appID, err := putCredentialApp(ctx, base, hc, admin, secret)
	if err != nil {
		return fail(err)
	}
	if err := putCredentialRole(ctx, base, hc, admin, appID); err != nil {
		return fail(err)
	}
	tok, life, err := credentialToken(ctx, base, hc, secret)
	if err != nil {
		return fail(err)
	}
	log.Printf("thunderid: serendipd signs in with its own credential from now on (Secret %s/%s), not the administrator's password", Namespace, CredentialSecretName)
	if c.record != nil {
		// It's done, whatever becomes of the caller.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
		defer cancel()
		if err := c.record(ctx, true); err != nil {
			log.Printf("thunderid: Activity says that the credential is being made, not yet that it was: %v", err)
		}
	}
	return tok, life, nil
}

// read answers the stored secret, "" when there's none.
func (c *Credential) read(ctx context.Context) (string, error) {
	obj, err := c.client.Get(ctx, credentialSecretPath)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("thunderid: read Serendip's credential: %w", err)
	}
	var data map[string][]byte
	if len(obj.Data) > 0 && json.Unmarshal(obj.Data, &data) != nil {
		return "", errors.New("thunderid: Serendip's credential can't be read")
	}
	return string(data[CredentialSecretKey]), nil
}

// write stores a new random secret and answers it.
func (c *Credential) write(ctx context.Context) (string, error) {
	secret, err := newPassword()
	if err != nil {
		return "", err
	}
	return secret, storeCredential(ctx, c.client, secret)
}

// RestoreCredential puts a platform backup's credential in the cluster,
// before the install its volumes are filled in: ThunderID's restored
// database knows the application by this secret.
//
// The chart's setup job also needs an administrator's password. What it
// seeds is replaced by the backup's volumes, so it gets a random one, which
// is nobody's afterwards: people keep the passwords the backup holds.
func RestoreCredential(ctx context.Context, client *kubernetes.Client, secret []byte) error {
	if len(secret) == 0 {
		return errors.New("thunderid: the backup's credential is empty")
	}
	password, err := newPassword()
	if err != nil {
		return err
	}
	if err := WriteAdminPassword(ctx, client, []byte(password)); err != nil { // makes the namespace too
		return err
	}
	if err := storeCredential(ctx, client, string(secret)); err != nil {
		return fmt.Errorf("thunderid: restore Serendip's credential: %w", err)
	}
	return nil
}

func storeCredential(ctx context.Context, client *kubernetes.Client, secret string) error {
	data, err := json.Marshal(map[string][]byte{CredentialSecretKey: []byte(secret)})
	if err != nil {
		return err
	}
	if _, err := client.Apply(ctx, credentialSecretPath, kubernetes.Object{
		APIVersion: "v1",
		Kind:       "Secret",
		Metadata: kubernetes.ObjectMeta{Name: CredentialSecretName, Namespace: Namespace,
			Labels: map[string]string{"app.kubernetes.io/managed-by": "serendip"}},
		Data: data,
	}, kubernetes.FieldManager); err != nil {
		return fmt.Errorf("store its secret: %w", err)
	}
	return nil
}

// credentialToken signs in as the application. errCredentialRefused is
// ThunderID saying no; any other error says nothing about the credential.
func credentialToken(ctx context.Context, base string, hc *http.Client, secret string) (string, time.Duration, error) {
	form := url.Values{"grant_type": {"client_credentials"}, "scope": {systemPermission}, "resource": {systemResource}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// Asking twice does no harm, so a kept connection to a pod that has
	// since restarted is replaced and the request sent again: net/http does
	// that for a POST only with this key, which isn't sent when it's nil.
	req.Header["Idempotency-Key"] = nil
	req.SetBasicAuth(url.QueryEscape(credentialClientID), url.QueryEscape(secret))
	resp, err := hc.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("thunderid: sign in: %w", err)
	}
	defer resp.Body.Close()
	defer io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		return "", 0, fmt.Errorf("thunderid: sign in: %w: %s", errCredentialRefused, resp.Status)
	default:
		return "", 0, fmt.Errorf("thunderid: sign in: %s", resp.Status)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Scope       string `json:"scope"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, maxManagementBody)).Decode(&tok) != nil || tok.AccessToken == "" {
		return "", 0, errors.New("thunderid: sign in: no token in the answer")
	}
	if !slices.Contains(strings.Fields(tok.Scope), systemPermission) {
		return "", 0, fmt.Errorf("thunderid: sign in: %w its permission", errCredentialRefused)
	}
	return tok.AccessToken, time.Duration(tok.ExpiresIn) * time.Second, nil
}

// putCredentialApp has the application exist with secret, and answers its ID.
func putCredentialApp(ctx context.Context, base string, hc *http.Client, token, secret string) (string, error) {
	id, err := findApplication(ctx, base, hc, token, credentialClientID)
	if err != nil {
		return "", err
	}
	if id != "" {
		return id, editClient(ctx, base, hc, token, id, credentialClientID, func(cfg map[string]any) bool {
			cfg["clientSecret"] = secret
			cfg["grantTypes"] = []string{"client_credentials"}
			cfg["tokenEndpointAuthMethod"] = "client_secret_basic"
			return true
		})
	}
	var made struct {
		ID string `json:"id"`
	}
	if err := callJSON(ctx, hc, http.MethodPost, base+"/applications", token, map[string]any{
		"name": credentialClientID, "description": "Serendip's own access to ThunderID. Don't remove it.", "type": "m2m", "ouId": defaultOUID,
		"inboundAuthConfig": []any{map[string]any{"type": "oauth2", "config": map[string]any{
			"clientId": credentialClientID, "clientSecret": secret,
			"grantTypes": []string{"client_credentials"}, "tokenEndpointAuthMethod": "client_secret_basic",
		}}},
	}, &made); err != nil {
		return "", fmt.Errorf("create the %s application: %w", credentialClientID, err)
	}
	if made.ID == "" {
		return "", fmt.Errorf("create the %s application: no ID in the answer", credentialClientID)
	}
	return made.ID, nil
}

// putCredentialRole has the application hold ThunderID's system permission,
// through a role of its own.
func putCredentialRole(ctx context.Context, base string, hc *http.Client, token, appID string) error {
	role := map[string]any{"name": credentialClientID, "description": "Serendip's own access to ThunderID. Don't remove it.", "ouId": defaultOUID,
		"permissions": []any{map[string]any{"resourceServerId": systemResourceServerID, "permissions": []string{systemPermission}}}}
	assign := []any{map[string]string{"id": appID, "type": "app"}}
	id, err := findRole(ctx, base, hc, token, credentialClientID)
	if err != nil {
		return err
	}
	if id == "" {
		role["assignments"] = assign
		if err := callJSON(ctx, hc, http.MethodPost, base+"/roles", token, role, nil); err != nil {
			return fmt.Errorf("create the %s role: %w", credentialClientID, err)
		}
		return nil
	}
	roleURL := base + "/roles/" + url.PathEscape(id)
	if err := callJSON(ctx, hc, http.MethodPut, roleURL, token, role, nil); err != nil {
		return fmt.Errorf("update the %s role: %w", credentialClientID, err)
	}
	// Assigning it again changes nothing.
	if err := callJSON(ctx, hc, http.MethodPost, roleURL+"/assignments/add", token, map[string]any{"assignments": assign}, nil); err != nil {
		return fmt.Errorf("assign the %s role: %w", credentialClientID, err)
	}
	return nil
}

// findRole answers the ID of Serendip's organisation unit's role called
// name, "" when there's none.
func findRole(ctx context.Context, base string, hc *http.Client, token, name string) (string, error) {
	for offset := 0; offset < maxScanned; offset += pageSize {
		var list struct {
			Roles []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				OUID string `json:"ouId"`
			} `json:"roles"`
		}
		if err := callJSON(ctx, hc, http.MethodGet, fmt.Sprintf("%s/roles?limit=%d&offset=%d", base, pageSize, offset), token, nil, &list); err != nil {
			return "", fmt.Errorf("list roles: %w", err)
		}
		for _, r := range list.Roles {
			if r.Name == name && r.OUID == defaultOUID {
				return r.ID, nil
			}
		}
		if len(list.Roles) < pageSize {
			break
		}
	}
	return "", nil
}
