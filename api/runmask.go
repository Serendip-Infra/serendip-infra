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

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Secret values masked before they're sent (specs/029-ai-diagnosis plan
// decision 5). At claim the server reads the values of every Secret it
// holds (not only the Incident's Projects': a run reads with the claimant's
// roles, which can span Projects; spec 029 T017), keeps them only in the
// run session's memory, and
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

// runSecrets is what a claim reads Secret values through. ids lists every
// Secret's ID. names looks up a Secret's name for the mask's label (its ID
// when nil or unknown). classes reads the masking classes switched on
// (every class when nil).
type runSecrets struct {
	ids     func(ctx context.Context) ([]string, error)
	values  secretValueReader
	names   func(ctx context.Context, id string) (string, bool)
	classes func(ctx context.Context) (resource.AIMaskClasses, error)
}

// runMaskFor builds a run's mask at claim: every Secret's values and the
// classes as they're set now. A change to either applies to the next run.
func runMaskFor(ctx context.Context, secrets runSecrets) (*runMask, error) {
	vals, err := secretValues(ctx, secrets)
	if err != nil {
		return nil, err
	}
	classes := resource.AllAIMaskClasses()
	if secrets.classes != nil {
		if classes, err = secrets.classes(ctx); err != nil {
			return nil, fmt.Errorf("the AI settings: %w", err)
		}
	}
	return newRunMask(vals, classes), nil
}

// runMask replaces known Secret values, then the masking classes
// switched on (maskclasses.go, plan decision 19). The zero value masks
// nothing.
type runMask struct {
	// classes are read once per claim, like the values.
	classes resource.AIMaskClasses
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
func newRunMask(vals []maskedValue, classes resource.AIMaskClasses) *runMask {
	type needle struct{ from, to string }
	var needles []needle
	seen := map[string]bool{}
	m := &runMask{classes: classes}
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

// apply masks s: Secret values, then the classes.
func (m *runMask) apply(s string) string {
	if m == nil {
		return s
	}
	if m.replacer != nil {
		s = m.replacer.Replace(s)
	}
	return maskClasses(m.classes, s)
}

// quotesSecret says whether s holds a Secret's value (the classes aside:
// text they'd mask is masked, never refused).
func (m *runMask) quotesSecret(s string) bool {
	return m != nil && m.replacer != nil && m.replacer.Replace(s) != s
}

// applyClasses masks s with the classes only (a submitted report, whose
// Secret values were checked already).
func (m *runMask) applyClasses(s string) string {
	if m == nil {
		return s
	}
	return maskClasses(m.classes, s)
}

// cut is how much of streamed text buf may be masked and sent now (plan
// decisions 5 and 19, a delta): all of it but a tail that could still
// begin a value or a class match, never ending inside one, and never
// inside a UTF-8 character. A value split across deltas is so masked whole
// once its end arrives.
func (m *runMask) cut(buf string) int {
	if m == nil {
		return len(buf)
	}
	c := min(m.secretCut(buf), classCut(m.classes, buf))
	for c > 0 && c < len(buf) && !utf8.RuneStart(buf[c]) {
		c--
	}
	return max(c, 0)
}

// secretCut is cut for the Secret values alone.
func (m *runMask) secretCut(buf string) int {
	if m.longest == 0 {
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
	return c
}

// secretValues returns the values to mask: every string leaf of every
// Secret Serendip holds. A run reads with its claimant's roles, which can
// reach any Project, so the Incident's own Projects aren't enough (found
// live in spec 029 T017). A Secret with no value yet is skipped; any other
// failure refuses the claim, since the run would go unmasked.
func secretValues(ctx context.Context, secrets runSecrets) ([]maskedValue, error) {
	if secrets.values == nil || secrets.ids == nil {
		return nil, errNoSecrets
	}
	ids, err := secrets.ids(ctx)
	if err != nil {
		return nil, fmt.Errorf("the Secrets: %w", err)
	}
	var out []maskedValue
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		val, err := secrets.values.ReadValue(ctx, id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			continue
		case errors.Is(err, reconcile.ErrProviderNotReady):
			return nil, errNoSecrets
		case err != nil:
			return nil, fmt.Errorf("the value of Secret %s: %w", id, err)
		}
		name := id
		if secrets.names != nil {
			if n, ok := secrets.names(ctx, id); ok {
				name = n
			}
		}
		for _, leaf := range stringLeaves(val) {
			out = append(out, maskedValue{name: name, value: leaf})
		}
	}
	return out, nil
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
