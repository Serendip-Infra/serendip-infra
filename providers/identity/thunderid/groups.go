package thunderid

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

var _ identity.GroupManager = (*Directory)(nil)

// controlsFor is how long who controls ThunderID is kept, for lists only:
// what may decide a change looks again.
const controlsFor = time.Minute

const (
	// aroundFor is how long which groups are inside which is kept. With
	// identity.Memberships' own 4 minutes, a change counts within 5.
	aroundFor = time.Minute
	// maxMembers bounds how many members of one group are read for it.
	maxMembers = 20000
)

// groupDoc is a group as ThunderID has it. 1.0.4 keeps its name and description
// escaped for HTML.
type groupDoc struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	OUID        string `json:"ouId"`
}

func (g groupDoc) group(controls map[string]bool) identity.Group {
	return identity.Group{ID: g.ID, Name: html.UnescapeString(g.Name), Description: html.UnescapeString(g.Description), ProviderManaged: controls[g.ID]}
}

// GroupsNamed answers the groups that a name from a token may stand for.
// Tokens have ThunderID's own spelling ("R &amp; D"), a name someone typed may
// not. A group spelled as in the token goes before one spelled as typed.
func GroupsNamed(groups []identity.Group, name string) []identity.Group {
	named := func(n string) []identity.Group {
		var found []identity.Group
		for _, g := range groups {
			if g.Name == n {
				found = append(found, g)
			}
		}
		return found
	}
	if found := named(html.UnescapeString(name)); len(found) > 0 {
		return found
	}
	return named(name)
}

// memberDoc is a member of a group, or who a role is given to.
type memberDoc struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Display string `json:"display"`
}

// listing is any of ThunderID's lists.
type listing struct {
	TotalResults int         `json:"totalResults"`
	Users        []personDoc `json:"users"`
	Groups       []groupDoc  `json:"groups"`
	Members      []memberDoc `json:"members"`
	Assignments  []memberDoc `json:"assignments"`
	Roles        []struct {
		ID string `json:"id"`
	} `json:"roles"`
}

// readAll reads the whole list at path, up to maxScanned entries, and says
// whether there are more.
func readAll[T any](ctx context.Context, d *Directory, path string, pick func(*listing) []T) (items []T, more bool, err error) {
	for offset := 0; ; offset += pageSize {
		if offset >= maxScanned {
			return items, true, nil
		}
		var l listing
		if err := d.get(ctx, pageOf(path, offset, pageSize), &l, true); err != nil {
			return nil, false, err
		}
		got := pick(&l)
		items = append(items, got...)
		if lastPage(offset, len(got), l.TotalResults) {
			return items, false, nil
		}
	}
}

func pageOf(path string, offset, limit int) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%slimit=%d&offset=%d", path, sep, limit, offset)
}

// listed answers one page of the list at path. ThunderID can only page what
// isn't filtered; with a query, the whole list is read.
func listed[T, E any](ctx context.Context, d *Directory, path string, pick func(*listing) []T, convert func(T) E, match func(E, string) bool, query string, page identity.Page) (identity.Listed[E], error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		offset, limit := bounds(page)
		var l listing
		if err := d.get(ctx, pageOf(path, offset, limit), &l, false); err != nil {
			return identity.Listed[E]{}, err
		}
		res := identity.Listed[E]{Total: l.TotalResults}
		for _, t := range pick(&l) {
			res.Items = append(res.Items, convert(t))
		}
		return res, nil
	}
	everything, more, err := readAll(ctx, d, path, pick)
	if err != nil {
		return identity.Listed[E]{}, err
	}
	var found []E
	for _, t := range everything {
		if e := convert(t); match(e, q) {
			found = append(found, e)
		}
	}
	return cut(found, more, page), nil
}

func bounds(p identity.Page) (offset, limit int) {
	offset, limit = max(p.Offset, 0), p.Limit
	if limit <= 0 || limit > pageSize {
		limit = pageSize
	}
	return offset, limit
}

// cut is the page of a list that was read whole, or up to maxScanned.
func cut[E any](found []E, more bool, p identity.Page) identity.Listed[E] {
	offset, limit := bounds(p)
	from := min(offset, len(found))
	return identity.Listed[E]{Items: found[from:min(from+limit, len(found))], Total: len(found), Truncated: more}
}

// whoControls answers the IDs of the people and groups that control
// ThunderID: given any role there, or a group inside such a group. Its roles
// are only about ThunderID itself, so nobody else has one. fresh reads it
// anew.
func (d *Directory) whoControls(ctx context.Context, fresh bool) (map[string]bool, error) {
	d.mu.Lock()
	known, at := d.controls, d.controlsAt
	d.mu.Unlock()
	if !fresh && known != nil && d.now().Sub(at) < controlsFor {
		return known, nil
	}
	started := d.now()
	roles, more, err := readAll(ctx, d, "/roles", func(l *listing) []string {
		var ids []string
		for _, r := range l.Roles {
			ids = append(ids, r.ID)
		}
		return ids
	})
	if err != nil {
		return nil, notReady("list the roles", err)
	}
	controls := map[string]bool{}
	var groups []string // still to look inside
	note := func(ms []memberDoc) {
		for _, m := range ms {
			if m.Type == "group" && !controls[m.ID] {
				groups = append(groups, m.ID)
			}
			controls[m.ID] = true
		}
	}
	for _, r := range roles {
		given, cutShort, err := readAll(ctx, d, "/roles/"+url.PathEscape(r)+"/assignments", func(l *listing) []memberDoc { return l.Assignments })
		if refusal(err) == http.StatusNotFound {
			continue // deleted meanwhile
		}
		if err != nil {
			return nil, notReady("read who has a role", err)
		}
		more = more || cutShort
		note(given)
	}
	for len(groups) > 0 {
		g := groups[0]
		groups = groups[1:]
		inside, cutShort, err := d.members(ctx, g)
		if errors.Is(err, identity.ErrUnknownGroup) {
			continue
		}
		if err != nil {
			return nil, err
		}
		more = more || cutShort
		// The people in it control ThunderID through the group, which is
		// seen from their groups.
		note(slices.DeleteFunc(inside, func(m memberDoc) bool { return m.Type != "group" }))
	}
	if more {
		return nil, unexpected("too many roles, or too many who have one, to say who controls ThunderID")
	}
	d.mu.Lock()
	if started.After(d.controlsAt) { // not over what was read later
		d.controls, d.controlsAt = controls, started
	}
	d.mu.Unlock()
	return controls, nil
}

// ListGroups lists groups as ListPeople lists people.
func (d *Directory) ListGroups(ctx context.Context, query string, page identity.Page) (identity.Listed[identity.Group], error) {
	controls, err := d.whoControls(ctx, false)
	if err != nil {
		return identity.Listed[identity.Group]{}, err
	}
	return listed(ctx, d, "/groups", func(l *listing) []groupDoc { return l.Groups },
		func(g groupDoc) identity.Group { return g.group(controls) },
		func(g identity.Group, q string) bool { return containsFold(q, g.Name) }, query, page)
}

// GetGroup reads one group.
func (d *Directory) GetGroup(ctx context.Context, id string) (identity.Group, error) {
	g, _, err := d.readGroup(ctx, id)
	return g, err
}

// readGroup also answers the organisation unit the group is in.
func (d *Directory) readGroup(ctx context.Context, id string) (identity.Group, string, error) {
	g, err := d.groupDoc(ctx, id)
	if err != nil {
		return identity.Group{}, "", err
	}
	controls, err := d.whoControls(ctx, true)
	if err != nil {
		return identity.Group{}, "", err
	}
	return g.group(controls), g.OUID, nil
}

// groupDoc reads one group, without who controls ThunderID.
func (d *Directory) groupDoc(ctx context.Context, id string) (groupDoc, error) {
	if !oneSegment(id) {
		return groupDoc{}, identity.ErrUnknownGroup
	}
	var g groupDoc
	err := d.get(ctx, "/groups/"+url.PathEscape(id), &g, true)
	if refusal(err) == http.StatusNotFound {
		return groupDoc{}, identity.ErrUnknownGroup
	}
	if err != nil {
		return groupDoc{}, err
	}
	if g.ID != id {
		return groupDoc{}, unexpected("read a group: another one was answered")
	}
	return g, nil
}

// changeable reads a group that's about to be changed, and refuses one that
// controls ThunderID.
func (d *Directory) changeable(ctx context.Context, id string) (identity.Group, string, error) {
	g, unit, err := d.readGroup(ctx, id)
	if err == nil && g.ProviderManaged {
		err = identity.ErrProviderManaged
	}
	return g, unit, err
}

// GroupsOfPerson lists the person's direct groups.
func (d *Directory) GroupsOfPerson(ctx context.Context, person string) ([]identity.Group, error) {
	docs, err := d.groupsOf(ctx, person)
	if err != nil {
		return nil, err
	}
	controls, err := d.whoControls(ctx, true)
	if err != nil {
		return nil, err
	}
	var groups []identity.Group
	for _, g := range docs {
		groups = append(groups, g.group(controls))
	}
	return groups, nil
}

// groupsOf reads a person's direct groups. More than maxScanned is an error
// rather than a partial list, which would understate the person's access.
func (d *Directory) groupsOf(ctx context.Context, person string) ([]groupDoc, error) {
	if !oneSegment(person) {
		return nil, identity.ErrUnknownSubject
	}
	groups, more, err := readAll(ctx, d, "/users/"+url.PathEscape(person)+"/groups", func(l *listing) []groupDoc { return l.Groups })
	if refusal(err) == http.StatusNotFound {
		return nil, identity.ErrUnknownSubject
	}
	if more {
		return nil, fmt.Errorf("%w: thunderid directory: %s is in more than %d groups", reconcile.ErrProviderNotReady, person, maxScanned)
	}
	return groups, err
}

// groupsAround answers, for each group that's inside others, those others.
// ThunderID 1.0.4 can only list what's inside a group, so it reads every
// group's members, and keeps the answer for a minute; fresh reads it anew.
func (d *Directory) groupsAround(ctx context.Context, fresh bool) (map[string][]groupDoc, error) {
	d.nesting.Lock()
	defer d.nesting.Unlock()
	if !fresh && d.around != nil && d.now().Sub(d.aroundAt) < aroundFor {
		return d.around, nil
	}
	began := d.now()
	groups, more, err := readAll(ctx, d, "/groups", func(l *listing) []groupDoc { return l.Groups })
	if err != nil {
		return nil, notReady("list the groups", err)
	}
	if more {
		return nil, unexpected("too many groups to say which are inside others")
	}
	around := map[string][]groupDoc{}
	for _, g := range groups {
		for offset := 0; ; offset += pageSize {
			if offset >= maxMembers {
				return nil, unexpected("a group has too many members to say which groups are inside it")
			}
			var l listing
			err := d.get(ctx, pageOf("/groups/"+url.PathEscape(g.ID)+"/members", offset, pageSize), &l, true)
			if refusal(err) == http.StatusNotFound {
				break // deleted meanwhile
			}
			if err != nil {
				return nil, notReady("read a group's members", err)
			}
			for _, m := range l.Members {
				if m.Type == "group" {
					around[m.ID] = append(around[m.ID], g)
				}
			}
			if lastPage(offset, len(l.Members), l.TotalResults) {
				break
			}
		}
	}
	d.around, d.aroundAt = around, began
	return around, nil
}

// GroupReach answers the group's ID and those of the groups around it, read
// anew: it decides who may change the group.
func (d *Directory) GroupReach(ctx context.Context, id string) ([]string, error) {
	g, err := d.groupDoc(ctx, id)
	if err != nil {
		return nil, err
	}
	around, err := d.groupsAround(ctx, true)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range outwards([]groupDoc{g}, around) {
		ids = append(ids, e.ID)
	}
	return ids, nil
}

// outwards is groups and every group around them, each once.
func outwards(groups []groupDoc, around map[string][]groupDoc) []groupDoc {
	var all []groupDoc
	seen := map[string]bool{}
	queue := slices.Clone(groups)
	for len(queue) > 0 {
		g := queue[0]
		queue = queue[1:]
		if seen[g.ID] {
			continue
		}
		seen[g.ID] = true
		all = append(all, g)
		queue = append(queue, around[g.ID]...)
	}
	return all
}

// GroupMembers lists the people in a group.
func (d *Directory) GroupMembers(ctx context.Context, id string, page identity.Page) (identity.Listed[identity.DirectoryEntry], error) {
	members, more, err := d.members(ctx, id)
	if err != nil {
		return identity.Listed[identity.DirectoryEntry]{}, err
	}
	var people []identity.DirectoryEntry
	for _, m := range members {
		if m.Type == "user" {
			people = append(people, identity.DirectoryEntry{ID: m.ID, Name: firstNonEmpty(m.Display, m.ID)})
		}
	}
	return cut(people, more, page), nil
}

func (d *Directory) members(ctx context.Context, group string) ([]memberDoc, bool, error) {
	if !oneSegment(group) {
		return nil, false, identity.ErrUnknownGroup
	}
	members, more, err := readAll(ctx, d, "/groups/"+url.PathEscape(group)+"/members?include=display", func(l *listing) []memberDoc { return l.Members })
	if refusal(err) == http.StatusNotFound {
		err = identity.ErrUnknownGroup
	}
	return members, more, err
}

// AddGroup adds an empty group to the organisation.
func (d *Directory) AddGroup(ctx context.Context, name, description string) (identity.Group, error) {
	if err := identity.ValidateGroup(name, description); err != nil {
		return identity.Group{}, err
	}
	var made groupDoc
	err := d.call(ctx, http.MethodPost, "/groups", groupBody(name, description, defaultOUID), &made)
	switch refusal(err) {
	case http.StatusConflict:
		return identity.Group{}, fmt.Errorf("%w: the group's name", identity.ErrTaken)
	case http.StatusBadRequest:
		return identity.Group{}, fmt.Errorf("%w: ThunderID doesn't take this name or description", identity.ErrInvalidEntry)
	}
	if err != nil {
		return identity.Group{}, notReady("add a group", err)
	}
	return d.readBack(ctx, made.ID, name, description)
}

// DescribeGroup changes a group's description.
func (d *Directory) DescribeGroup(ctx context.Context, id, description string) (identity.Group, error) {
	if err := identity.ValidateGroup("-", description); err != nil {
		return identity.Group{}, err
	}
	g, unit, err := d.changeable(ctx, id)
	if err != nil || g.Description == description {
		return g, err
	}
	err = d.call(ctx, http.MethodPut, "/groups/"+url.PathEscape(id), groupBody(g.Name, description, unit), nil)
	if refusal(err) == http.StatusNotFound {
		return identity.Group{}, identity.ErrUnknownGroup
	}
	if err != nil {
		return identity.Group{}, notReady("describe the group", err)
	}
	return d.readBack(ctx, id, g.Name, description)
}

func groupBody(name, description, unit string) map[string]any {
	return map[string]any{"name": name, "description": description, "ouId": unit}
}

func (d *Directory) readBack(ctx context.Context, id, name, description string) (identity.Group, error) {
	g, err := d.GetGroup(ctx, id)
	if err == nil && (g.Name != name || g.Description != description) {
		err = unexpected("the group isn't as asked")
	}
	if err != nil {
		return identity.Group{ID: id, Name: name}, notReady("read back the group", err)
	}
	return g, nil
}

// RemoveGroup removes a group, whoever is in it.
func (d *Directory) RemoveGroup(ctx context.Context, id string) error {
	if _, _, err := d.changeable(ctx, id); errors.Is(err, identity.ErrUnknownGroup) {
		return nil
	} else if err != nil {
		return err
	}
	if err := d.call(ctx, http.MethodDelete, "/groups/"+url.PathEscape(id), nil, nil); err != nil && refusal(err) != http.StatusNotFound {
		return notReady("remove the group", err)
	}
	_, err := d.GetGroup(ctx, id)
	if errors.Is(err, identity.ErrUnknownGroup) {
		return nil
	}
	if err == nil {
		err = unexpected("the group is still there")
	}
	return err
}

// AddMember puts a person in a group.
func (d *Directory) AddMember(ctx context.Context, group, person string) error {
	return d.setMember(ctx, group, person, true)
}

// RemoveMember takes a person out of a group.
func (d *Directory) RemoveMember(ctx context.Context, group, person string) error {
	return d.setMember(ctx, group, person, false)
}

func (d *Directory) setMember(ctx context.Context, group, person string, in bool) error {
	if _, _, err := d.changeable(ctx, group); err != nil {
		return err
	}
	is, err := d.isMember(ctx, group, person)
	if err != nil || is == in {
		return err
	}
	verb := "remove"
	if in {
		verb = "add"
	}
	err = d.call(ctx, http.MethodPost, "/groups/"+url.PathEscape(group)+"/members/"+verb,
		map[string]any{"members": []memberRef{{ID: person, Type: "user"}}}, nil)
	switch refusal(err) {
	case http.StatusNotFound:
		return identity.ErrUnknownGroup
	case http.StatusBadRequest: // removed meanwhile
		return identity.ErrUnknownSubject
	}
	if err != nil {
		return notReady(verb+" a member", err)
	}
	is, err = d.isMember(ctx, group, person)
	if err != nil {
		return notReady("read back the person's groups", err)
	}
	if is != in {
		return unexpected("the person's groups didn't change")
	}
	return nil
}

type memberRef struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

func (d *Directory) isMember(ctx context.Context, group, person string) (bool, error) {
	groups, err := d.groupsOf(ctx, person)
	return slices.ContainsFunc(groups, func(g groupDoc) bool { return g.ID == group }), err
}
