package delivery

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// Period is a half-open time range [From, To).
type Period struct {
	From, To time.Time
}

// Contains reports whether t is in the period.
func (p Period) Contains(t time.Time) bool {
	return !t.IsZero() && !t.Before(p.From) && t.Before(p.To)
}

// Stats is a set of durations summarized by nearest rank (spec item 10).
// With fewer than MinForPercentiles values, Values lists them instead and
// Median and P90 are zero: check N or Values, not a zero Median.
type Stats struct {
	N      int
	Median time.Duration
	P90    time.Duration
	// Values is set, sorted, when N < MinForPercentiles.
	Values []time.Duration
}

// MinForPercentiles is the fewest values that get a median and a P90.
const MinForPercentiles = 5

// Summarize sorts ds and gives their nearest-rank median and P90.
func Summarize(ds []time.Duration) Stats {
	s := slices.Clone(ds)
	slices.Sort(s)
	st := Stats{N: len(s)}
	if st.N < MinForPercentiles {
		st.Values = s
		return st
	}
	st.Median, st.P90 = NearestRank(s, 50), NearestRank(s, 90)
	return st
}

// NearestRank is the p-th percentile of sorted values: the value at rank
// ceil(p/100 × n), counted from 1. Zero for no values.
func NearestRank(sorted []time.Duration, p int) time.Duration {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	rank := (p*n + 99) / 100
	return sorted[min(max(rank, 1), n)-1]
}

// Median is the nearest-rank median, with no minimum count, for the
// recovery and resolution figures.
func Median(ds []time.Duration) time.Duration {
	s := slices.Clone(ds)
	slices.Sort(s)
	return NearestRank(s, 50)
}

// Day is a UTC calendar day, at midnight.
func Day(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// DeploymentDays is the Application's deployment frequency (spec item 10).
type DeploymentDays struct {
	// Days are the UTC days on which at least one counted deploy reached
	// readyAt, ascending. Many Components on one day are one day.
	Days []time.Time
	// PerWeek is len(Days) per seven days of the period.
	PerWeek float64
	// MedianBetween is the median time between consecutive deployment
	// days (DORA's "time between deployments"); zero with fewer than two.
	MedianBetween time.Duration
	// PerComponent counts each Component's counted deploys that reached
	// readyAt. Shown beside Days, never summed into it.
	PerComponent map[string]int
	Evidence     []string
}

// Days computes deployment days over records that reached readyAt in p.
func Days(records []Record, p Period) DeploymentDays {
	out := DeploymentDays{PerComponent: map[string]int{}}
	seen := map[time.Time]bool{}
	for _, r := range ordered(records) {
		if !counts(r) || !r.Ready() || !p.Contains(r.ReadyAt) {
			continue
		}
		out.PerComponent[r.Component]++
		out.Evidence = append(out.Evidence, r.ID)
		if d := Day(r.ReadyAt); !seen[d] {
			seen[d] = true
			out.Days = append(out.Days, d)
		}
	}
	slices.SortFunc(out.Days, func(a, b time.Time) int { return a.Compare(b) })
	if span := p.To.Sub(p.From); span > 0 {
		out.PerWeek = float64(len(out.Days)) * float64(7*24*time.Hour) / float64(span)
	}
	var gaps []time.Duration
	for i := 1; i < len(out.Days); i++ {
		gaps = append(gaps, out.Days[i].Sub(out.Days[i-1]))
	}
	out.MedianBetween = Median(gaps)
	return out
}

// LeadTime is the change lead time: commit to readyAt, per counted deploy
// that became Ready in the period.
type LeadTime struct {
	Stats
	Evidence []string
	// WithoutCommit lists deploys with no commit time, excluded from the
	// figures; no other time stands in for one.
	WithoutCommit []string
}

// Lead computes the change lead time. Times are instants, so a commit
// with an offset gives the same result as its UTC time.
func Lead(records []Record, p Period) LeadTime {
	var out LeadTime
	var ds []time.Duration
	for _, r := range ordered(records) {
		if !counts(r) || !r.Ready() || !p.Contains(r.ReadyAt) {
			continue
		}
		if r.CommittedAt.IsZero() {
			out.WithoutCommit = append(out.WithoutCommit, r.ID)
			continue
		}
		ds = append(ds, r.ReadyAt.Sub(r.CommittedAt))
		out.Evidence = append(out.Evidence, r.ID)
	}
	out.Stats = Summarize(ds)
	return out
}

// Rollout is one entry in the rollout failure list.
type Rollout struct {
	ID string
	// Failure is when it failed: failedAt, or deadlineAt for a timeout.
	Failure time.Time
	// ToReady is how long it took from the failure to Ready, if it
	// became Ready; zero otherwise.
	ToReady time.Duration
	// SelfRecovered: it became Ready with no new deploy.
	SelfRecovered bool
}

// Failures holds both failure measures over the counted deploys requested
// in the period, read as of the records' state.
type Failures struct {
	// Settled are the counted deploys in both denominators: Ready (ready,
	// lateReady, self-recovered, rolled back) or a failure ended by a new
	// deploy.
	Settled []string

	// Rollout lists the deploys in the rollout failure rate's numerator.
	Rollout []Rollout
	// ChangeFailed lists the failed changes, the change fail rate's
	// numerator.
	ChangeFailed []string

	// Superseded lists deploys replaced with no earlier failure (or
	// undeployed), in neither rate.
	Superseded []string
	// Unresolved lists failed or timedOut deploys still current, in
	// neither rate until they settle.
	Unresolved []string
	// InProgress lists deploys still within their deadline.
	InProgress []string
}

// RolloutRate is the rollout failure rate's numerator and denominator.
func (f Failures) RolloutRate() (int, int) { return len(f.Rollout), len(f.Settled) }

// ChangeFailRate is the change fail rate's numerator and denominator.
func (f Failures) ChangeFailRate() (int, int) { return len(f.ChangeFailed), len(f.Settled) }

// ChangeFailLabel is the label every change fail rate carries.
const ChangeFailLabel = "DORA-aligned: counts only interventions Serendip can see"

// FailureEvent is when a failure started. For a deploy that was Ready
// (and then rolled back) it's its readyAt, when the bad release went live,
// the earliest the failure could have started. Otherwise it's failedAt for
// a failed rollout and deadlineAt for a timeout, the earlier if both.
func FailureEvent(r Record) time.Time {
	switch {
	case r.Ready():
		return r.ReadyAt
	case !r.FailedAt.IsZero() && !r.DeadlineAt.IsZero():
		return minTime(r.FailedAt, r.DeadlineAt)
	case !r.FailedAt.IsZero():
		return r.FailedAt
	default:
		return r.DeadlineAt
	}
}

// RolloutFailed reports whether a record is in the rollout failure rate:
// the platform reported it failed at any point (even if it then recovered
// by itself, on time or late), or it timed out and never became Ready. A
// deploy that only ran past its deadline and then became Ready is
// lateReady: delivered and flagged late, not a rollout failure
// (criterion 26, deploy 2).
func RolloutFailed(r Record) bool {
	return !r.FailedAt.IsZero() || (!r.DeadlineAt.IsZero() && !r.Ready())
}

// ChangeFailed reports whether a record is a failed change: Ready and
// then rolled back, or a failure ended by a new deploy (superseded or
// rolled back) rather than recovering by itself.
func ChangeFailed(r Record) bool {
	if r.Ready() {
		return r.RolledBackBy != ""
	}
	return r.HasFailed() && endedByDeploy(r)
}

func endedByDeploy(r Record) bool {
	return r.RolledBackBy != "" || (!r.SupersededAt.IsZero() && r.SupersedeCause != CauseUndeploy)
}

// Measure computes both failure measures for the counted deploys
// requested in the period.
func Measure(records []Record, p Period) Failures {
	var f Failures
	for _, r := range ordered(records) {
		if !counts(r) || !p.Contains(r.RequestedAt) {
			continue
		}
		switch {
		case r.Ready():
			f.Settled = append(f.Settled, r.ID)
		case r.HasFailed() && endedByDeploy(r):
			f.Settled = append(f.Settled, r.ID)
		case !r.SupersededAt.IsZero():
			// Superseded with no earlier failure, or undeployed: never ran
			// long enough to judge, so in neither side of either rate.
			f.Superseded = append(f.Superseded, r.ID)
			continue
		case r.HasFailed():
			f.Unresolved = append(f.Unresolved, r.ID)
			continue
		default:
			f.InProgress = append(f.InProgress, r.ID)
			continue
		}
		if RolloutFailed(r) {
			ro := Rollout{ID: r.ID, Failure: FailureEvent(r)}
			if r.Ready() {
				ro.Failure = r.FailedAt
				ro.ToReady = r.ReadyAt.Sub(ro.Failure)
				ro.SelfRecovered = true
			}
			f.Rollout = append(f.Rollout, ro)
		}
		if ChangeFailed(r) {
			f.ChangeFailed = append(f.ChangeFailed, r.ID)
		}
	}
	return f
}

// Recovery is the failed deployment recovery time, for failed changes
// only.
type Recovery struct {
	// Median of the recovered failed changes' times; zero with none.
	Median time.Duration
	// Recovered lists each failed change and its recovery time.
	Recovered []RecoveryEntry
	// Open lists failed changes not yet Ready again through a later
	// deploy.
	Open []string
}

// RecoveryEntry is one failed change's recovery.
type RecoveryEntry struct {
	ID       string
	From     time.Time
	ReadyAt  time.Time
	Duration time.Duration
	// By is the later deploy that made the Component Ready again.
	By string
}

// RecoveryNote is said with every recovery figure that starts at a
// rolled-back release's readyAt.
const RecoveryNote = "for a release rolled back after Ready, recovery starts when it went live: Serendip doesn't see when people noticed"

// Recover computes deployment recovery for the failed changes requested
// in the period. It runs from the failure event to the first later deploy
// of that Component in that Environment reaching readyAt (a rollback
// included). all is every record of the scope, so the later deploys can
// be found; a self-recovered failure isn't in it (see Rollout.ToReady).
func Recover(all []Record, p Period) Recovery {
	var out Recovery
	var ds []time.Duration
	idx := index(all)
	for _, r := range ordered(all) {
		if !counts(r) || !p.Contains(r.RequestedAt) || !ChangeFailed(r) {
			continue
		}
		from := FailureEvent(r)
		next, ok := nextReady(idx, r, from)
		if !ok {
			out.Open = append(out.Open, r.ID)
			continue
		}
		e := RecoveryEntry{ID: r.ID, From: from, ReadyAt: next.ReadyAt, Duration: next.ReadyAt.Sub(from), By: next.ID}
		out.Recovered = append(out.Recovered, e)
		ds = append(ds, e.Duration)
	}
	out.Median = Median(ds)
	return out
}

// nextReady is the first deploy after r of the same Component in the same
// Environment that reached readyAt at or after from.
func nextReady(idx map[[2]string][]Record, r Record, from time.Time) (Record, bool) {
	var best Record
	found := false
	for _, o := range idx[[2]string{r.Component, r.Environment}] {
		if o.ID == r.ID || !o.Ready() || !o.RequestedAt.After(r.RequestedAt) || o.ReadyAt.Before(from) {
			continue
		}
		if !found || o.ReadyAt.Before(best.ReadyAt) {
			best, found = o, true
		}
	}
	return best, found
}

// index groups records by Component and Environment, so finding the next
// deploy scans one Component's records, not all of them.
func index(all []Record) map[[2]string][]Record {
	idx := map[[2]string][]Record{}
	for _, r := range all {
		k := [2]string{r.Component, r.Environment}
		idx[k] = append(idx[k], r)
	}
	return idx
}

// ordered is records sorted by requestedAt, then ID, so every list and
// its evidence come out in the same order whatever order the store gave.
func ordered(records []Record) []Record {
	out := slices.Clone(records)
	slices.SortStableFunc(out, func(a, b Record) int {
		if c := a.RequestedAt.Compare(b.RequestedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Incident is what the insights need of an Incident the reader may read.
type Incident struct {
	ID         string
	OpenedAt   time.Time
	ResolvedAt time.Time // zero while open
	// Components it affects in the Environment; empty for all of the
	// scope's Components.
	Components []string
}

func (i Incident) affects(component string) bool {
	return len(i.Components) == 0 || slices.Contains(i.Components, component)
}

// Resolution is Incident resolution time, a separate metric from
// deployment recovery.
type Resolution struct {
	Median   time.Duration
	Resolved []string
	// Open counts Incidents still open, listed rather than timed.
	Open []string
}

// Resolve computes Incident resolution for Incidents opened in the period.
func Resolve(incidents []Incident, p Period) Resolution {
	var out Resolution
	var ds []time.Duration
	for _, i := range incidents {
		if !p.Contains(i.OpenedAt) {
			continue
		}
		if i.ResolvedAt.IsZero() {
			out.Open = append(out.Open, i.ID)
			continue
		}
		out.Resolved = append(out.Resolved, i.ID)
		ds = append(ds, i.ResolvedAt.Sub(i.OpenedAt))
	}
	out.Median = Median(ds)
	return out
}

// ContextLabel labels the Incidents shown beside a deploy.
const ContextLabel = "during, not caused by"

// Context gives, for each counted Ready deploy in the period, the
// Incidents opened while its release ran there: from its readyAt until
// the next deploy of that Component reached readyAt. It's context only
// and never changes a rate.
func Context(all []Record, incidents []Incident, p Period) map[string][]string {
	out := map[string][]string{}
	idx := index(all)
	for _, r := range ordered(all) {
		if !counts(r) || !r.Ready() || !p.Contains(r.RequestedAt) {
			continue
		}
		next, ended := nextReady(idx, r, r.ReadyAt)
		for _, i := range incidents {
			if !i.affects(r.Component) || i.OpenedAt.Before(r.ReadyAt) || (ended && !i.OpenedAt.Before(next.ReadyAt)) {
				continue
			}
			out[r.ID] = append(out[r.ID], i.ID)
		}
	}
	return out
}

// Limitation is one item of the list every insights answer carries.
type Limitation struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

// LimitationInput is what the limitation list depends on.
type LimitationInput struct {
	Environment string
	// Chosen is true when the reader picked the Environment, false when
	// it defaulted to the pipeline's last (or only) one.
	Chosen bool
	// Production is true when the Environment is marked as production.
	Production bool
	// WithoutCommit counts counted deploys with no commit time.
	WithoutCommit int
	// Partial is true when some deploys were rebuilt from the audit log
	// and aren't counted; CompleteFrom is then when the records became
	// complete, or zero if no deploy has been recorded since.
	Partial      bool
	CompleteFrom time.Time
}

// Limitations is the list every insights answer and screen shows (spec
// item 10, criterion 28).
func Limitations(in LimitationInput) []Limitation {
	how := "defaulted to the pipeline's last Environment"
	if in.Chosen {
		how = "chosen"
	}
	out := []Limitation{
		{Code: "environment", Text: "Environment " + in.Environment + " (" + how + ")"},
		{Code: "noHotfix", Text: "no hotfix detection, and no deployment rework rate"},
		{Code: "interventionsOnly", Text: "the change fail rate counts only interventions Serendip sees: a rollback, or a new deploy replacing a failed or timed-out one"},
		{Code: "withoutCommit", Text: strconv.Itoa(in.WithoutCommit) + " deploys without a commit time are not in the lead time"},
		{Code: "perApplication", Text: "each metric is for one Environment and one Application, with no rating and no comparison between teams"},
	}
	if !in.Production {
		out = append(out, Limitation{Code: "notProduction", Text: "the Environment may not be production"})
	}
	// From when the metrics are complete is always said (criterion 28),
	// so a reader never has to infer it from a missing line.
	switch {
	case !in.Partial:
		out = append(out, Limitation{Code: "completeFrom", Text: "complete for the whole period: every deploy in it was recorded as it happened"})
	case in.CompleteFrom.IsZero():
		out = append(out, Limitation{Code: "completeFrom", Text: "no deploy recorded since tracking began; earlier deploys aren't counted"})
	default:
		out = append(out, Limitation{Code: "completeFrom", Text: "complete from " + in.CompleteFrom.UTC().Format(time.RFC3339) + "; earlier deploys aren't counted"})
	}
	return out
}

// CompleteFrom says from when the records are complete. partial is true
// when any were rebuilt from the audit log; from is then the earliest
// live record's requestedAt, or zero when there's no live record yet.
func CompleteFrom(records []Record) (from time.Time, partial bool) {
	for _, r := range records {
		if r.Source == SourceAudit {
			partial = true
			continue
		}
		if from.IsZero() || r.RequestedAt.Before(from) {
			from = r.RequestedAt
		}
	}
	if !partial {
		return time.Time{}, false
	}
	return from, true
}

// counts reports whether a record counts toward the metrics: a counted
// kind, and a live record (audit-rebuilt ones have no ready time).
func counts(r Record) bool { return r.Kind.Counted() && r.Source != SourceAudit }

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
