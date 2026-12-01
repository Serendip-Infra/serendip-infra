package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Secret values masked before they're sent (specs/029-ai-diagnosis plan
// decision 5). At claim the server reads the values of the Secrets in the
// Incident's Projects, keeps them only in the run session's memory, and
// replaces each exact match, and its JSON-escaped forms, with
// "[secret: NAME]" in every body the session is answered with. Masking
// comes before a body enters the read log, so an excerpt can never carry a
// value, and a submitted report quoting one is refused.

// errNoSecrets: the Secrets capability isn't there, so a run can't be
// masked and the claim is refused (503) rather than run unmasked.
var errNoSecrets = errors.New("the Secrets capability isn't ready, so a run's answers can't be masked")

// secretValueReader reads a Secret's value (reconcile.SecretReconciler).
type secretValueReader interface {
	ReadValue(ctx context.Context, id string) (map[string]any, error)
}

// runSecrets is what a claim reads Secret values through. names looks up
// a Secret's name for the mask's label (its ID when nil or unknown).
type runSecrets struct {
	values secretValueReader
	names  func(ctx context.Context, id string) (string, bool)
}

// runMask replaces known Secret values. The zero value masks nothing.
type runMask struct {
	// values are the raw values, for the submit check.
	values   []string
	replacer *strings.Replacer
	// needles are every form masked, for holding back a streamed tail
	// that could still begin one (cut).
	needles []string
	longest int
}

// maskedValue is one value to mask, and the Secret it came from.
type maskedValue struct{ name, value string }

// newRunMask builds the replacer: the longest needle first, so a value
// holding another is masked whole.
func newRunMask(vals []maskedValue) *runMask {
	type needle struct{ from, to string }
	var needles []needle
	seen := map[string]bool{}
	m := &runMask{}
	for _, v := range vals {
		if len(v.value) < resource.MinMaskedSecretLen {
			continue
		}
		m.values = append(m.values, v.value)
		to := "[secret: " + v.name + "]"
		for _, form := range escapedForms(v.value) {
			if !seen[form] {
				seen[form] = true
				needles = append(needles, needle{form, to})
			}
		}
	}
	if len(needles) == 0 {
		return m
	}
	slices.SortStableFunc(needles, func(a, b needle) int { return cmp.Compare(len(b.from), len(a.from)) })
	pairs := make([]string, 0, 2*len(needles))
	for _, n := range needles {
		pairs = append(pairs, n.from, n.to)
		m.needles = append(m.needles, n.from)
	}
	m.longest = len(needles[0].from)
	m.replacer = strings.NewReplacer(pairs...)
	return m
}

// escapedForms are the value as written, and as it appears inside a JSON
// string with and without HTML escaping (writeJSON escapes <, > and &).
func escapedForms(v string) []string {
	forms := []string{v}
	for _, html := range []bool{false, true} {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(html)
		if enc.Encode(v) != nil {
			continue
		}
		s := strings.TrimSuffix(b.String(), "\n")
		if inner := s[1 : len(s)-1]; !slices.Contains(forms, inner) {
			forms = append(forms, inner)
		}
	}
	return forms
}

// apply masks s.
func (m *runMask) apply(s string) string {
	if m == nil || m.replacer == nil {
		return s
	}
	return m.replacer.Replace(s)
}

// cut is how much of streamed text buf may be masked and sent now (plan
// decision 5, a delta): all of it but a tail that could still begin a
// value, never ending inside one, and never inside a UTF-8 character. A
// value split across deltas is so masked whole once its end arrives.
func (m *runMask) cut(buf string) int {
	if m == nil || m.longest == 0 {
		return len(buf)
	}
	c := len(buf) - (m.longest - 1)
	for moved := true; moved && c > 0; {
		moved = false
		for _, n := range m.needles {
			for j := max(0, c-len(n)+1); j < c; j++ {
				if strings.HasPrefix(buf[j:], n) {
					c, moved = j, true
					break
				}
			}
		}
	}
	for c > 0 && c < len(buf) && !utf8.RuneStart(buf[c]) {
		c--
	}
	return max(c, 0)
}

// secretValues returns the values to mask for an Incident: every string
// leaf of every Secret in the Projects it touches (its owner, and the
// Projects above what it affects). A Secret with no value yet is skipped;
// any other failure refuses the claim, since the run would go unmasked.
func secretValues(ctx context.Context, tree ownership, secrets runSecrets, inc resource.Incident) ([]maskedValue, error) {
	if secrets.values == nil {
		return nil, errNoSecrets
	}
	projects, err := incidentProjects(ctx, tree, inc)
	if err != nil {
		return nil, err
	}
	var out []maskedValue
	seen := map[string]bool{}
	for _, p := range projects {
		under, err := tree.Descendants(ctx, graph.ResourceRef{Kind: resource.KindProject, ID: p})
		if err != nil {
			return nil, fmt.Errorf("the Secrets of Project %s: %w", p, err)
		}
		for _, ref := range under {
			if ref.Kind != resource.KindSecret || seen[ref.ID] {
				continue
			}
			seen[ref.ID] = true
			val, err := secrets.values.ReadValue(ctx, ref.ID)
			switch {
			case errors.Is(err, store.ErrNotFound):
				continue
			case errors.Is(err, reconcile.ErrProviderNotReady):
				return nil, errNoSecrets
			case err != nil:
				return nil, fmt.Errorf("the value of Secret %s: %w", ref.ID, err)
			}
			name := ref.ID
			if secrets.names != nil {
				if n, ok := secrets.names(ctx, ref.ID); ok {
					name = n
				}
			}
			for _, leaf := range stringLeaves(val) {
				out = append(out, maskedValue{name: name, value: leaf})
			}
		}
	}
	return out, nil
}

// incidentProjects are the Projects an Incident touches: its owner, and
// the nearest Project above each resource it affects.
func incidentProjects(ctx context.Context, tree ownership, inc resource.Incident) ([]string, error) {
	var out []string
	add := func(id string) {
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, o := range inc.Metadata.OwnerRefs {
		if o.Kind == resource.KindProject {
			add(o.ID)
		}
	}
	for _, s := range inc.Status.Affected {
		p, err := projectAbove(ctx, tree, graph.ResourceRef{Kind: s.Kind, ID: s.ID})
		if err != nil {
			return nil, err
		}
		add(p)
	}
	return out, nil
}

// projectAbove walks owners up from ref to the first Project ("" if none).
func projectAbove(ctx context.Context, tree ownership, ref graph.ResourceRef) (string, error) {
	seen := map[graph.ResourceRef]bool{}
	queue := []graph.ResourceRef{ref}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.Kind == resource.KindProject {
			return cur.ID, nil
		}
		if seen[cur] || len(seen) > 64 {
			continue
		}
		seen[cur] = true
		owners, err := tree.Owners(ctx, cur)
		if err != nil {
			return "", fmt.Errorf("the owners of %s %s: %w", cur.Kind, cur.ID, err)
		}
		queue = append(queue, owners...)
	}
	return "", nil
}

// stringLeaves are the string values anywhere in v.
func stringLeaves(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case map[string]any:
		var out []string
		for _, k := range slices.Sorted(maps.Keys(x)) {
			out = append(out, stringLeaves(x[k])...)
		}
		return out
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, stringLeaves(e)...)
		}
		return out
	}
	return nil
}
