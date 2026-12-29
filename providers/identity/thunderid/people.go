package thunderid

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// Managing people (spec 040 plan decisions 3, 4, 7 and 8, ADR 0037), as
// tried on 1.0.4 in specs/040-people-and-sign-in/testdata/trials.

var _ identity.PeopleManager = (*Directory)(nil)

// personDoc is a person as ThunderID has them.
type personDoc struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	OUID       string         `json:"ouId"`
	Attributes map[string]any `json:"attributes"`
}

func (u personDoc) attr(name string) string { s, _ := u.Attributes[name].(string); return s }

func (u personDoc) person(controls map[string]bool) identity.Person {
	name := u.attr("name")
	if name == "" {
		name = strings.TrimSpace(u.attr("given_name") + " " + u.attr("family_name"))
	}
	return identity.Person{ID: u.ID, Username: u.attr("username"), Name: name, Email: u.attr("email"), ProviderManaged: controls[u.ID]}
}

// ListPeople lists people a page at a time. A query reads up to maxScanned
// of them, since ThunderID searches by exact match only.
func (d *Directory) ListPeople(ctx context.Context, query string, page identity.Page) (identity.Listed[identity.Person], error) {
	controls, err := d.whoControls(ctx, false)
	if err != nil {
		return identity.Listed[identity.Person]{}, err
	}
	return listed(ctx, d, "/users", func(l *listing) []personDoc { return l.Users },
		func(u personDoc) identity.Person { return u.person(controls) },
		func(p identity.Person, q string) bool { return containsFold(q, p.Username, p.Name, p.Email) }, query, page)
}

// GetPerson reads one person.
func (d *Directory) GetPerson(ctx context.Context, id string) (identity.Person, error) {
	u, err := d.readUser(ctx, id)
	if err != nil {
		return identity.Person{}, err
	}
	controls, err := d.whoControls(ctx, true)
	if err != nil {
		return identity.Person{}, err
	}
	return u.person(controls), nil
}

func (d *Directory) readUser(ctx context.Context, id string) (personDoc, error) {
	if !oneSegment(id) {
		return personDoc{}, identity.ErrUnknownSubject
	}
	var u personDoc
	err := d.get(ctx, "/users/"+url.PathEscape(id), &u, true)
	if refusal(err) == http.StatusNotFound {
		return personDoc{}, identity.ErrUnknownSubject
	}
	if err == nil && u.ID != id {
		return personDoc{}, unexpected("read a person: another one was answered")
	}
	return u, err
}

// AddPerson adds a person without a password. Their email is kept in lower
// case, as ThunderID would take two that differ only in that.
func (d *Directory) AddPerson(ctx context.Context, p identity.NewPerson) (identity.Person, error) {
	p.Email = strings.ToLower(p.Email)
	if err := p.Validate(); err != nil {
		return identity.Person{}, err
	}
	attributes := map[string]any{"username": p.Username, "email": p.Email}
	if p.Name != "" {
		attributes["name"] = p.Name
	}
	var made personDoc
	err := d.call(ctx, http.MethodPost, "/users", map[string]any{"type": "Person", "ouId": defaultOUID, "attributes": attributes}, &made)
	switch refusal(err) {
	case http.StatusConflict:
		return identity.Person{}, fmt.Errorf("%w: the username or the email", identity.ErrTaken)
	case http.StatusBadRequest:
		return identity.Person{}, fmt.Errorf("%w: ThunderID doesn't take this username, name or email", identity.ErrInvalidEntry)
	}
	if err != nil {
		return identity.Person{}, notReady("add a person", err)
	}
	got, err := d.GetPerson(ctx, made.ID)
	if err == nil && (got.Username != p.Username || got.Email != p.Email || got.Name != p.Name) {
		err = unexpected("the person added isn't as asked")
	}
	if err != nil {
		return identity.Person{ID: made.ID, Username: p.Username}, notReady("read back the person added", err)
	}
	return got, nil
}

// PasswordLink stamps the person anew, which ends an earlier link, and has
// the link flow make one for that stamp.
func (d *Directory) PasswordLink(ctx context.Context, id string) (identity.PasswordLink, error) {
	done, err := d.edit(ctx)
	if err != nil {
		return identity.PasswordLink{}, err
	}
	defer done()
	stamp := rand.Text()
	u, _, err := d.stamp(ctx, id, linkStamp, stamp)
	if err != nil {
		return identity.PasswordLink{}, err
	}

	// Counted from before the link, so it never says too late.
	expires := d.now().Add(linkLifetime * time.Second)
	var s flowStep
	if err := d.call(ctx, http.MethodPost, flowPath, map[string]any{"flowType": "USER_ONBOARDING", "verbose": true}, &s); err != nil {
		return identity.PasswordLink{}, notReady("start the link flow", err)
	}
	// It only finds the person with this stamp, so a link also says that the
	// stamp was kept.
	var made flowStep
	if err := d.call(ctx, http.MethodPost, flowPath, map[string]any{
		"executionId": s.ExecutionID, "challengeToken": s.ChallengeToken, "action": linkMakeAction,
		"inputs": map[string]string{"username": u.attr("username"), linkStamp: stamp},
	}, &made); err != nil {
		return identity.PasswordLink{}, notReady("make the link", err)
	}
	link, err := url.Parse(made.Data.Additional.InviteLink)
	if err != nil || link.Host == "" || link.Query().Get("inviteToken") == "" {
		// The link may be in err: it isn't passed on.
		return identity.PasswordLink{}, unexpected(fmt.Sprintf("the link flow made no link (status %q, %s)", made.Status, made.Error.Code))
	}
	return identity.PasswordLink{URL: made.Data.Additional.InviteLink, Expires: expires}, nil
}

// edit waits until no other change of a person is under way, and keeps others
// out until done is called.
func (d *Directory) edit(ctx context.Context) (done func(), err error) {
	select {
	case d.editing <- struct{}{}:
		return func() { <-d.editing }, nil
	case <-ctx.Done():
		return nil, notReady("wait for another change of a person", ctx.Err())
	}
}

// stamp has the person's attribute be value, and answers them as they were
// read and whether it wrote. Callers hold edit.
func (d *Directory) stamp(ctx context.Context, id, attribute, value string) (personDoc, bool, error) {
	u, err := d.readUser(ctx, id)
	if err != nil || u.attr(attribute) == value {
		return u, false, err
	}
	if u.Attributes == nil {
		u.Attributes = map[string]any{}
	}
	u.Attributes[attribute] = value
	err = d.call(ctx, http.MethodPut, "/users/"+url.PathEscape(id), map[string]any{"type": u.Type, "ouId": u.OUID, "attributes": u.Attributes}, nil)
	if refusal(err) == http.StatusNotFound {
		return u, false, identity.ErrUnknownSubject
	}
	if err != nil {
		return u, false, notReady("stamp the person", err)
	}
	return u, true, nil
}

// StampSignIns writes the stamp that ThunderID copies into tokens at sign-in,
// and reads it back.
func (d *Directory) StampSignIns(ctx context.Context, id, stamp string) (bool, error) {
	done, err := d.edit(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	_, changed, err := d.stamp(ctx, id, signInStamp, stamp)
	if err != nil || !changed {
		return false, err
	}
	u, err := d.readUser(ctx, id)
	if err == nil && u.attr(signInStamp) != stamp {
		err = unexpected("the person's sign-in stamp wasn't kept")
	}
	return true, err
}

// EndSignIns runs the sign-out flow for the person.
func (d *Directory) EndSignIns(ctx context.Context, id string) error {
	if _, err := d.readUser(ctx, id); err != nil {
		return err
	}
	var list flowList
	if err := d.call(ctx, http.MethodGet, flowsPath, nil, &list); err != nil {
		return notReady("list the flows", err)
	}
	flow := list.find(signOutFlow())
	if flow == "" {
		return unexpected("the sign-out flow isn't set up yet")
	}
	return d.runFor(ctx, flow, id, "end the person's sign-ins")
}

// RemovePerson runs ThunderID's removal flow, then looks whether the person
// is gone: for one who already was, the flow answers an error.
func (d *Directory) RemovePerson(ctx context.Context, id string) error {
	_, err := d.readUser(ctx, id)
	if errors.Is(err, identity.ErrUnknownSubject) {
		return nil
	}
	if err != nil {
		return err
	}
	ran := d.runFor(ctx, removeFlowID, id, "remove the person")
	_, err = d.readUser(ctx, id)
	switch {
	case errors.Is(err, identity.ErrUnknownSubject):
		return nil
	case err != nil:
		return errors.Join(ran, err)
	case ran != nil:
		return ran
	}
	return unexpected("the person is still there after being removed")
}

// runFor runs a flow that needs nothing but the person.
func (d *Directory) runFor(ctx context.Context, flow, person, what string) error {
	var s flowStep
	if err := d.call(ctx, http.MethodPost, flowPath, map[string]any{"flowId": flow, "inputs": map[string]string{"subject": person}}, &s); err != nil {
		return notReady(what, err)
	}
	if s.Status != flowComplete {
		return unexpected(fmt.Sprintf("%s: status %q, %s", what, s.Status, s.Error.Code))
	}
	return nil
}

// SetOwnPassword is made with the person's token, never with Serendip's.
func (d *Directory) SetOwnPassword(ctx context.Context, accessToken string, password []byte) error {
	if accessToken == "" {
		return identity.ErrInvalidCredential
	}
	err := callJSON(ctx, d.hc, http.MethodPost, tunnelBase+"/users/me/update-credentials", accessToken,
		map[string]any{"attributes": map[string]string{"password": string(password)}}, nil)
	var se *statusError
	if errors.As(err, &se) {
		switch se.code {
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("%w: ThunderID refused the person's token", identity.ErrInvalidCredential)
		case http.StatusBadRequest:
			return fmt.Errorf("%w: ThunderID doesn't take this password", identity.ErrInvalidEntry)
		}
	}
	if err != nil {
		return notReady("change the password", err)
	}
	return nil
}

// notReady has err, from doing what, wrap reconcile.ErrProviderNotReady.
func notReady(what string, err error) error {
	if errors.Is(err, reconcile.ErrProviderNotReady) {
		return fmt.Errorf("thunderid: %s: %w", what, err)
	}
	return fmt.Errorf("%w: thunderid: %s: %w", reconcile.ErrProviderNotReady, what, err)
}

// unexpected is ThunderID answering well, but not what was asked for.
func unexpected(what string) error {
	return fmt.Errorf("%w: thunderid: %s", reconcile.ErrProviderNotReady, what)
}

// oneSegment says id can be one step of a path: "." and ".." would be
// resolved by anything that normalises paths, and PathEscape keeps them.
func oneSegment(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.Contains(id, "/")
}
