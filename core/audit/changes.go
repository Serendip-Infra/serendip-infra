package audit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// FieldChange is one field that differs between an entry's before and after.
type FieldChange struct {
	// Field is its path, such as spec.image or spec.ports[http].port.
	Field string `json:"field"`
	// From and To are its values, left out when there was none.
	From json.RawMessage `json:"from,omitempty"`
	To   json.RawMessage `json:"to,omitempty"`
	// Hidden says that it changed, and that its values aren't shown.
	Hidden bool `json:"hidden,omitempty"`
	// FromRef and ToRef are the resources From and To name. Whoever may not
	// read one must not be shown it (Hide).
	FromRef *resource.Scope `json:"-"`
	ToRef   *resource.Scope `json:"-"`
}

// Hide takes a change's values out.
func (c *FieldChange) Hide() {
	*c = FieldChange{Field: c.Field, Hidden: true}
}

// maxShownValue bounds one shown text, in characters.
const maxShownValue = 200

// Changes are the fields that differ between two snapshots of a kind, or two
// notes about it; either may be nil. Only what the kind's allow-list
// (shownFields) names is shown with its values. Every other field that
// changed is named, no deeper than the list goes, and marked Hidden, so a
// field added later is hidden until someone lists it.
//
// Left out: what every write moves (the version and times) and the
// relationships, which follow from the spec.
func Changes(kind string, before, after json.RawMessage) []FieldChange {
	d := differ{}
	b, a := object(before), object(after)
	for _, k := range keysOf(b, a) {
		if k == "metadata" {
			d.metadata(object(b[k]), object(a[k]))
			continue
		}
		n := shownTrees[resource.Kind(kind)].child(k)
		if n == nil && (k == "spec" || k == "status") {
			n = &shownNode{} // named field by field, whatever the kind
		}
		if n != nil && len(n.kids) == 0 && n.show == showNone {
			d.shallow(k, object(b[k]), object(a[k]))
			continue
		}
		d.walk(k, n, b[k], a[k])
	}
	return d.out
}

type differ struct{ out []FieldChange }

func (d *differ) metadata(b, a map[string]json.RawMessage) {
	d.walk("name", &shownNode{show: showValue}, b["name"], a["name"])
	d.walk("labels", &shownNode{any: &shownNode{show: showName}}, b["labels"], a["labels"])
	d.walk("owners", &shownNode{elem: &shownNode{show: showScope}}, b["ownerRefs"], a["ownerRefs"])
}

// shallow names the fields that differ and goes no deeper.
func (d *differ) shallow(path string, b, a map[string]json.RawMessage) {
	for _, k := range keysOf(b, a) {
		d.walk(path+"."+k, nil, b[k], a[k])
	}
}

func (d *differ) walk(path string, n *shownNode, b, a json.RawMessage) {
	b, a = present(b), present(a)
	if same(b, a) {
		return
	}
	switch {
	case n == nil:
	case n.show != showNone:
		d.leaf(path, n, b, a)
		return
	case n.elem != nil && isKind(b, '[') && isKind(a, '['):
		d.list(path, n.elem, b, a)
		return
	case (len(n.kids) > 0 || n.any != nil) && isKind(b, '{') && isKind(a, '{'):
		bo, ao := object(b), object(a)
		for _, k := range keysOf(bo, ao) {
			d.walk(path+"."+k, n.child(k), bo[k], ao[k])
		}
		return
	}
	d.out = append(d.out, FieldChange{Field: path, Hidden: true})
}

// list compares two lists. Elements that name a resource are a set: each one
// gained or lost is a change. Others are matched by the field that tells them
// apart, or by position.
func (d *differ) list(path string, n *shownNode, b, a json.RawMessage) {
	var bl, al []json.RawMessage
	if (b != nil && json.Unmarshal(b, &bl) != nil) || (a != nil && json.Unmarshal(a, &al) != nil) {
		d.out = append(d.out, FieldChange{Field: path, Hidden: true})
		return
	}
	if n.show != showNone {
		has := func(l []json.RawMessage, v json.RawMessage) bool {
			return slices.ContainsFunc(l, func(x json.RawMessage) bool { return same(x, v) })
		}
		for _, v := range bl {
			if !has(al, v) {
				d.leaf(path, n, v, nil)
			}
		}
		for _, v := range al {
			if !has(bl, v) {
				d.leaf(path, n, nil, v)
			}
		}
		return
	}
	bk, bOK := byKey(n, bl)
	ak, aOK := byKey(n, al)
	if !bOK || !aOK {
		bk, ak = byPosition(bl), byPosition(al)
	}
	for _, k := range keysOf(bk, ak) {
		d.walk(path+"["+strings.TrimLeft(k, "0")+"]", n, bk[k], ak[k])
	}
}

// elementKeys tell the elements of a list apart, the first that fits.
var elementKeys = []string{"name", "env"}

// byKey is a list's elements by the text that tells them apart. A key is put
// in the path, so it has to be a field that's shown.
func byKey(n *shownNode, l []json.RawMessage) (map[string]json.RawMessage, bool) {
next:
	for _, key := range elementKeys {
		if k := n.child(key); k == nil || k.show != showValue {
			continue
		}
		out := make(map[string]json.RawMessage, len(l))
		for _, e := range l {
			var v string
			if json.Unmarshal(object(e)[key], &v) != nil || v == "" || strings.HasPrefix(v, "0") || utf8.RuneCountInString(v) > maxShownValue {
				continue next
			}
			if _, twice := out[v]; twice {
				continue next
			}
			out[v] = e
		}
		return out, true
	}
	return nil, false
}

// byPosition pads the positions, so they sort in order; list trims them.
// They count from 1.
func byPosition(l []json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(l))
	for i, e := range l {
		out[fmt.Sprintf("%06d", i+1)] = e
	}
	return out
}

func (d *differ) leaf(path string, n *shownNode, b, a json.RawMessage) {
	c := FieldChange{Field: path}
	var okB, okA bool
	c.From, c.FromRef, okB = n.render(b)
	c.To, c.ToRef, okA = n.render(a)
	if !okB || !okA {
		c.Hide()
	}
	d.out = append(d.out, c)
}

// render is how a value is shown: false when it can't be, and then neither
// is the other one.
func (n *shownNode) render(v json.RawMessage) (json.RawMessage, *resource.Scope, bool) {
	if v == nil {
		return nil, nil, n.show != showName
	}
	var s string
	isText := json.Unmarshal(v, &s) == nil
	switch n.show {
	case showValue:
		if isText {
			return shownText(s)
		}
		var list []json.RawMessage
		if json.Unmarshal(v, &list) == nil {
			for i, e := range list {
				if isKind(e, '{') || isKind(e, '[') {
					return nil, nil, false
				}
				shown, _, ok := n.render(e)
				if !ok {
					return nil, nil, false
				}
				list[i] = shown
			}
			out, err := json.Marshal(list)
			return out, nil, err == nil
		}
		return v, nil, !isKind(v, '{')
	case showHost, showURL:
		if !isText {
			return nil, nil, false
		}
		if s == "" {
			return v, nil, true
		}
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return nil, nil, false
		}
		if n.show == showHost {
			return shownText(u.Host)
		}
		return shownText((&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String())
	case showRef:
		if !isText {
			return nil, nil, false
		}
		if s == "" {
			return v, nil, true
		}
		return v, &resource.Scope{Kind: n.ref, ID: s}, true
	case showScope:
		var at resource.Scope
		if json.Unmarshal(v, &at) != nil {
			return nil, nil, false
		}
		out, err := json.Marshal(at.String())
		if at.IsRoot() {
			return out, nil, err == nil
		}
		return out, &at, err == nil
	}
	return nil, nil, false
}

// shownText is a text as it's shown: cut when long, and not at all when it
// holds a URL with a sign-in in it.
func shownText(s string) (json.RawMessage, *resource.Scope, bool) {
	for i, part := range strings.Split(s, "://") {
		if host, _, _ := strings.Cut(part, "/"); i > 0 && strings.Contains(host, "@") {
			return nil, nil, false
		}
	}
	if utf8.RuneCountInString(s) > maxShownValue {
		s = string([]rune(s)[:maxShownValue]) + "…"
	}
	out, err := json.Marshal(s)
	return out, nil, err == nil
}

func object(v json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(v, &m) != nil {
		return nil
	}
	return m
}

func keysOf(b, a map[string]json.RawMessage) []string {
	all := maps.Clone(b)
	if all == nil {
		all = map[string]json.RawMessage{}
	}
	maps.Copy(all, a)
	return slices.Sorted(maps.Keys(all))
}

// present is v, or nil for a null.
func present(v json.RawMessage) json.RawMessage {
	if v = bytes.TrimSpace(v); len(v) == 0 || bytes.Equal(v, []byte("null")) {
		return nil
	}
	return v
}

// isKind says whether v is absent, or starts as an object or a list does.
func isKind(v json.RawMessage, open byte) bool {
	v = present(v)
	return v == nil || v[0] == open
}

func same(b, a json.RawMessage) bool {
	if bytes.Equal(b, a) {
		return true
	}
	if b == nil || a == nil {
		return false
	}
	var x, y bytes.Buffer
	return json.Compact(&x, b) == nil && json.Compact(&y, a) == nil && bytes.Equal(x.Bytes(), y.Bytes())
}
