package delivery_test

import (
	"slices"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
)

func rec(id, comp string, kind delivery.Kind, req time.Time) delivery.Record {
	return delivery.Record{ID: id, Component: comp, Environment: "prod", Kind: kind, Source: delivery.SourceLive, RequestedAt: req}
}

// eight builds criterion 26's eight counted deploys, all requested at t0
// in a one-minute period, plus the later deploys that end some of them
// (requested after the period, so they aren't in its rates).
func eight() ([]delivery.Record, delivery.Period) {
	nr, rb := delivery.KindNewRelease, delivery.KindRollback
	d := func(id, comp string) delivery.Record { return rec(id, comp, nr, t0) }

	r1 := d("1", "c1")
	r1.ReadyAt = at(5)
	r2 := d("2", "c2")
	r2.DeadlineAt, r2.ReadyAt = at(15), at(20)
	r3 := d("3", "c3")
	r3.FailedAt, r3.ReadyAt = at(2), at(10)
	r4 := d("4", "c4")
	r4.FailedAt, r4.SupersededAt = at(3), at(30)
	r4b := rec("4b", "c4", nr, at(30))
	r4b.ReadyAt = at(40)
	r5 := d("5", "c5")
	r5.DeadlineAt, r5.SupersededAt, r5.RolledBackBy = at(15), at(20), "5r"
	r5r := rec("5r", "c5", rb, at(20))
	r5r.ReadyAt = at(25)
	r6 := d("6", "c6")
	r6.ReadyAt, r6.RolledBackBy = at(5), "6r"
	r6r := rec("6r", "c6", rb, at(60))
	r6r.ReadyAt = at(65)
	r7 := d("7", "c7")
	r7.SupersededAt = at(10)
	r7b := rec("7b", "c7", nr, at(10))
	r7b.ReadyAt = at(12)
	r8 := d("8", "c8")
	r8.FailedAt = at(4)
	return []delivery.Record{r1, r2, r3, r4, r4b, r5, r5r, r6, r6r, r7, r7b, r8},
		delivery.Period{From: t0, To: at(1)}
}

// Criterion 26: the two failure measures.
func TestFailureMeasures(t *testing.T) {
	recs, p := eight()
	f := delivery.Measure(recs, p)

	if n, d := f.RolloutRate(); n != 3 || d != 6 {
		t.Errorf("rollout failure rate %d/%d; want 3/6", n, d)
	}
	var ro []string
	for _, r := range f.Rollout {
		ro = append(ro, r.ID)
	}
	if !slices.Equal(ro, []string{"3", "4", "5"}) {
		t.Errorf("rollout failures %v", ro)
	}
	if !f.Rollout[0].SelfRecovered || f.Rollout[0].ToReady != 8*time.Minute {
		t.Errorf("deploy 3: %+v", f.Rollout[0])
	}
	if n, d := f.ChangeFailRate(); n != 3 || d != 6 {
		t.Errorf("change fail rate %d/%d; want 3/6", n, d)
	}
	if !slices.Equal(f.ChangeFailed, []string{"4", "5", "6"}) {
		t.Errorf("failed changes %v", f.ChangeFailed)
	}
	if !slices.Equal(f.Settled, []string{"1", "2", "3", "4", "5", "6"}) {
		t.Errorf("settled %v", f.Settled)
	}
	if !slices.Equal(f.Superseded, []string{"7"}) || !slices.Equal(f.Unresolved, []string{"8"}) {
		t.Errorf("superseded %v, unresolved %v", f.Superseded, f.Unresolved)
	}
	if delivery.ChangeFailLabel == "" {
		t.Error("no label")
	}

	// An Incident during deploy 1's release, no rollback: in neither
	// count, shown as context only.
	inc := []delivery.Incident{{ID: "INC-1", OpenedAt: at(30), ResolvedAt: at(90), Components: []string{"c1"}}}
	ctx := delivery.Context(recs, inc, p)
	if !slices.Equal(ctx["1"], []string{"INC-1"}) || len(ctx) != 1 {
		t.Errorf("context %v", ctx)
	}
	if g := delivery.Measure(recs, p); !slices.Equal(g.ChangeFailed, f.ChangeFailed) {
		t.Error("an Incident changed the fail rate")
	}

	// Undeploying a failed deploy is intentional: in neither rate.
	u := rec("u", "cu", delivery.KindNewRelease, t0)
	u.FailedAt, u.SupersededAt, u.SupersedeCause = at(1), at(2), delivery.CauseUndeploy
	if g := delivery.Measure([]delivery.Record{u}, p); len(g.Settled) != 0 || !slices.Equal(g.Superseded, []string{"u"}) {
		t.Errorf("undeployed: %+v", g)
	}
}

// Criterion 27: the two recovery metrics.
func TestRecovery(t *testing.T) {
	recs, p := eight()
	r := delivery.Recover(recs, p)
	got := map[string]time.Duration{}
	for _, e := range r.Recovered {
		got[e.ID] = e.Duration
	}
	want := map[string]time.Duration{
		"4": 37 * time.Minute, // failedAt at 3 → 4b Ready at 40
		"5": 10 * time.Minute, // deadlineAt at 15 → the rollback Ready at 25
		"6": 60 * time.Minute, // its own readyAt at 5 → the rollback Ready at 65
	}
	if len(got) != len(want) {
		t.Fatalf("recovered %v", got)
	}
	for id, d := range want {
		if got[id] != d {
			t.Errorf("deploy %s: %v; want %v", id, got[id], d)
		}
	}
	if r.Median != 37*time.Minute {
		t.Errorf("median %v", r.Median)
	}
	if _, ok := got["3"]; ok {
		t.Error("a self-recovered failure is in deployment recovery")
	}

	open := recs[len(recs)-1] // deploy 8, never replaced
	open.FailedAt, open.SupersededAt = at(4), at(50)
	if o := delivery.Recover([]delivery.Record{open}, p); !slices.Equal(o.Open, []string{"8"}) {
		t.Errorf("open recovery %v", o.Open)
	}

	res := delivery.Resolve([]delivery.Incident{
		{ID: "a", OpenedAt: t0, ResolvedAt: at(60)},
		{ID: "b", OpenedAt: t0.Add(10 * time.Second), ResolvedAt: at(20)},
		{ID: "c", OpenedAt: t0.Add(20 * time.Second), ResolvedAt: at(30)},
		{ID: "open", OpenedAt: t0.Add(30 * time.Second)},
		{ID: "before", OpenedAt: t0.Add(-time.Hour), ResolvedAt: t0},
	}, p)
	if res.Median != 30*time.Minute-20*time.Second || !slices.Equal(res.Open, []string{"open"}) || len(res.Resolved) != 3 {
		t.Errorf("resolution %+v", res)
	}
}

// Criterion 24: deployment days.
func TestDeploymentDays(t *testing.T) {
	mon, wed := t0, t0.AddDate(0, 0, 2)
	ready := func(id, comp string, day time.Time) delivery.Record {
		r := rec(id, comp, delivery.KindNewRelease, day)
		r.ReadyAt = day.Add(time.Minute)
		return r
	}
	rollback := rec("rb", "a", delivery.KindRollback, wed)
	rollback.ReadyAt = wed.Add(2 * time.Hour)
	failed := rec("f", "b", delivery.KindNewRelease, wed)
	failed.FailedAt = wed.Add(time.Minute)
	recs := []delivery.Record{ready("a1", "a", mon), ready("b1", "b", mon), ready("c1", "c", mon), ready("a2", "a", wed), rollback, failed}

	week := delivery.Period{From: delivery.Day(mon), To: delivery.Day(mon).AddDate(0, 0, 7)}
	d := delivery.Days(recs, week)
	if len(d.Days) != 2 || !d.Days[0].Equal(delivery.Day(mon)) || !d.Days[1].Equal(delivery.Day(wed)) {
		t.Fatalf("days %v", d.Days)
	}
	if d.PerWeek != 2 || d.MedianBetween != 48*time.Hour {
		t.Errorf("per week %v, between %v", d.PerWeek, d.MedianBetween)
	}
	if want := map[string]int{"a": 2, "b": 1, "c": 1}; len(d.PerComponent) != 3 || d.PerComponent["a"] != 2 || d.PerComponent["b"] != 1 || d.PerComponent["c"] != 1 {
		t.Errorf("per component %v; want %v", d.PerComponent, want)
	}
}

// Criterion 25: lead time.
func TestLeadTime(t *testing.T) {
	ist := time.FixedZone("+05:30", 5*3600+30*60)
	p := delivery.Period{From: t0, To: t0.AddDate(0, 0, 1)}
	withCommit := func(id string, commit time.Time, ready time.Duration) delivery.Record {
		r := rec(id, "c", delivery.KindNewRelease, t0)
		r.CommittedAt, r.ReadyAt = commit, t0.Add(ready)
		return r
	}
	// 16:00 at +05:30 is 10:30 UTC, four hours before 14:30 UTC.
	offset := withCommit("ist", time.Date(2026, 11, 2, 16, 0, 0, 0, ist), 4*time.Hour+30*time.Minute)
	utc := withCommit("utc", time.Date(2026, 11, 2, 10, 30, 0, 0, time.UTC), 4*time.Hour+30*time.Minute)
	late := withCommit("late", t0.Add(-time.Hour), 20*time.Minute)
	late.DeadlineAt = at(15)
	image := rec("image", "img", delivery.KindNewRelease, t0)
	image.ReadyAt = at(1)

	l := delivery.Lead([]delivery.Record{offset, utc, late, image}, p)
	if !slices.Equal(l.Values, []time.Duration{80 * time.Minute, 4 * time.Hour, 4 * time.Hour}) {
		t.Errorf("values %v", l.Values)
	}
	if l.Median != 0 || l.P90 != 0 {
		t.Error("percentiles with fewer than 5 values")
	}
	if !slices.Equal(l.WithoutCommit, []string{"image"}) {
		t.Errorf("without commit %v", l.WithoutCommit)
	}

	var six []delivery.Record
	for i := 6; i >= 1; i-- {
		six = append(six, withCommit(string(rune('0'+i)), t0, time.Duration(i)*time.Hour))
	}
	s := delivery.Lead(six, p)
	if s.N != 6 || s.Median != 3*time.Hour || s.P90 != 6*time.Hour || s.Values != nil {
		t.Errorf("stats %+v", s.Stats)
	}
}

func TestNearestRank(t *testing.T) {
	v := []time.Duration{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for p, want := range map[int]time.Duration{50: 5, 90: 9, 91: 10, 100: 10, 1: 1, 0: 1} {
		if got := delivery.NearestRank(v, p); got != want {
			t.Errorf("p%d = %d; want %d", p, got, want)
		}
	}
	if delivery.NearestRank(nil, 50) != 0 {
		t.Error("empty")
	}
}

// Criterion 28 (the list itself) and the audit-rebuilt records.
func TestLimitations(t *testing.T) {
	audit := rec("old", "c", delivery.KindNewRelease, t0.Add(-48*time.Hour))
	audit.Source = delivery.SourceAudit
	live := rec("new", "c", delivery.KindNewRelease, t0)
	from, partial := delivery.CompleteFrom([]delivery.Record{audit, live})
	if !from.Equal(t0) || !partial {
		t.Errorf("complete from %v", from)
	}
	if f, p := delivery.CompleteFrom([]delivery.Record{live}); !f.IsZero() || p {
		t.Error("complete from with no audit records")
	}
	ls := delivery.Limitations(delivery.LimitationInput{Environment: "prod", WithoutCommit: 2, Partial: partial, CompleteFrom: from})
	codes := map[string]string{}
	for _, l := range ls {
		codes[l.Code] = l.Text
	}
	for _, c := range []string{"environment", "notProduction", "noHotfix", "interventionsOnly", "withoutCommit", "perApplication", "completeFrom"} {
		if codes[c] == "" {
			t.Errorf("missing %s", c)
		}
	}
	if codes["environment"] != "Environment prod (defaulted to the pipeline's last Environment)" || codes["withoutCommit"][:1] != "2" {
		t.Errorf("texts %v", codes)
	}
	// Criterion 28: completeness is said in every answer, with or without
	// rebuilt records.
	for _, l := range delivery.Limitations(delivery.LimitationInput{Environment: "prod", Production: true}) {
		if l.Code == "notProduction" {
			t.Error("an Environment marked as production may not be production")
		}
	}
	for _, in := range []delivery.LimitationInput{{Environment: "prod"}, {Environment: "prod", Partial: true}} {
		said := false
		for _, l := range delivery.Limitations(in) {
			said = said || (l.Code == "completeFrom" && l.Text != "")
		}
		if !said {
			t.Errorf("partial %v: no completeFrom", in.Partial)
		}
	}

	// An audit-rebuilt record never counts, even with a kind.
	audit.ReadyAt = t0
	if d := delivery.Days([]delivery.Record{audit}, delivery.Period{From: t0.Add(-time.Hour), To: t0.Add(time.Hour)}); len(d.Days) != 0 {
		t.Error("an audit record counted")
	}
}
