package delivery_test

import (
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
)

// Criterion 22: the five kinds, and only three count.
func TestClassify(t *testing.T) {
	cases := []struct {
		name         string
		via          delivery.Via
		release      string
		running      string
		history      []string
		envRanBefore bool
		want         delivery.Kind
	}{
		{"first deploy", delivery.ViaWrite, "r1", "", nil, false, delivery.KindInitial},
		{"first deploy from a template", delivery.ViaTemplate, "r1", "", nil, false, delivery.KindInitial},
		{"new release", delivery.ViaWrite, "r2", "r1", []string{"r1"}, true, delivery.KindNewRelease},
		{"promotion", delivery.ViaPromote, "r2", "r1", []string{"r1"}, true, delivery.KindPromotion},
		{"first promotion into an Environment", delivery.ViaPromote, "r1", "", nil, false, delivery.KindInitial},
		{"rollback", delivery.ViaWrite, "r1", "r2", []string{"r1", "r2"}, true, delivery.KindRollback},
		{"promoting a release that ran there before", delivery.ViaPromote, "r1", "r2", []string{"r1", "r2"}, true, delivery.KindRollback},
		{"override-only edit", delivery.ViaWrite, "r2", "r2", []string{"r1", "r2"}, true, delivery.KindRedeploy},
		{"redeployed after an undeploy", delivery.ViaWrite, "r1", "", []string{"r1"}, true, delivery.KindRollback},
		{"new release after an undeploy", delivery.ViaWrite, "r3", "", []string{"r1"}, true, delivery.KindNewRelease},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := delivery.Classify(tc.via, tc.release, tc.running, tc.history, tc.envRanBefore); got != tc.want {
				t.Fatalf("got %s; want %s", got, tc.want)
			}
		})
	}
	for k, want := range map[delivery.Kind]bool{
		delivery.KindInitial: true, delivery.KindNewRelease: true, delivery.KindPromotion: true,
		delivery.KindRollback: false, delivery.KindRedeploy: false,
	} {
		if k.Counted() != want {
			t.Errorf("%s counted = %v", k, !want)
		}
	}
}

var t0 = time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC) // a Monday

func at(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }

// The outcome transitions behind criterion 23, as pure functions.
func TestObserveOutcomes(t *testing.T) {
	const deadline = 15 * time.Minute
	type step struct {
		pass       *delivery.Pass
		supersede  int // minutes, 0 = none
		wantChange bool
	}
	cases := []struct {
		name  string
		steps []step
		want  delivery.Outcome
		check func(t *testing.T, r delivery.Record)
	}{
		{"good image becomes ready", []step{
			{pass: &delivery.Pass{At: at(1)}},
			{pass: &delivery.Pass{At: at(2), Ready: true}, wantChange: true},
			{pass: &delivery.Pass{At: at(3), Ready: true}},
		}, delivery.OutcomeReady, func(t *testing.T, r delivery.Record) {
			if !r.ReadyAt.Equal(at(2)) || r.HasFailed() {
				t.Errorf("%+v", r)
			}
		}},
		{"pull error fails before the deadline", []step{
			{pass: &delivery.Pass{At: at(1), Failure: "ImagePullBackOff"}, wantChange: true},
			{pass: &delivery.Pass{At: at(2), Failure: "ImagePullBackOff"}},
			{pass: &delivery.Pass{At: at(16), Failure: "ImagePullBackOff"}, wantChange: true},
		}, delivery.OutcomeFailed, func(t *testing.T, r delivery.Record) {
			if !r.FailedAt.Equal(at(1)) {
				t.Errorf("failedAt %v", r.FailedAt)
			}
		}},
		{"slow start times out, then lateReady keeps both times", []step{
			{pass: &delivery.Pass{At: at(14)}},
			{pass: &delivery.Pass{At: at(16)}, wantChange: true},
			{pass: &delivery.Pass{At: at(20), Ready: true}, wantChange: true},
		}, delivery.OutcomeLateReady, func(t *testing.T, r delivery.Record) {
			if !r.DeadlineAt.Equal(at(15)) || !r.ReadyAt.Equal(at(20)) {
				t.Errorf("%+v", r)
			}
		}},
		{"first Ready seen after the deadline is late", []step{
			{pass: &delivery.Pass{At: at(17), Ready: true}, wantChange: true},
		}, delivery.OutcomeLateReady, nil},
		{"replaced while progressing is superseded", []step{
			{pass: &delivery.Pass{At: at(1)}},
			{supersede: 5, wantChange: true},
			{pass: &delivery.Pass{At: at(20), Ready: true}},
		}, delivery.OutcomeSuperseded, nil},
		{"failed then replaced stays failed, with supersededAt", []step{
			{pass: &delivery.Pass{At: at(1), Failure: "CrashLoopBackOff"}, wantChange: true},
			{supersede: 5, wantChange: true},
		}, delivery.OutcomeFailed, func(t *testing.T, r delivery.Record) {
			if !r.SupersededAt.Equal(at(5)) {
				t.Errorf("supersededAt %v", r.SupersededAt)
			}
		}},
		{"failed recovers by itself: ready, still marked failed", []step{
			{pass: &delivery.Pass{At: at(1), Failure: "CrashLoopBackOff"}, wantChange: true},
			{pass: &delivery.Pass{At: at(4), Ready: true}, wantChange: true},
		}, delivery.OutcomeReady, func(t *testing.T, r delivery.Record) {
			if !r.HasFailed() {
				t.Error("lost the failure")
			}
		}},
		{"a Ready deploy isn't superseded", []step{
			{pass: &delivery.Pass{At: at(1), Ready: true}, wantChange: true},
			{supersede: 5},
		}, delivery.OutcomeReady, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := delivery.Record{ID: "d", Kind: delivery.KindNewRelease, Source: delivery.SourceLive, RequestedAt: t0}
			for i, s := range tc.steps {
				var changed bool
				if s.pass != nil {
					r, changed = delivery.Observe(r, *s.pass, deadline)
				} else {
					r, changed = delivery.Supersede(r, at(s.supersede), "")
				}
				if changed != s.wantChange {
					t.Fatalf("step %d changed = %v", i, changed)
				}
			}
			if got := r.Outcome(); got != tc.want {
				t.Fatalf("outcome %s; want %s", got, tc.want)
			}
			if tc.check != nil {
				tc.check(t, r)
			}
		})
	}

	r := delivery.Record{ID: "d", RequestedAt: t0, ReadyAt: at(1)}
	r, ok := delivery.RolledBack(r, "rb")
	if !ok || r.RolledBackBy != "rb" || r.Open() {
		t.Errorf("rolled back: %+v %v", r, ok)
	}
	if _, ok := delivery.RolledBack(r, "rb2"); ok {
		t.Error("rolled back twice")
	}
	if _, ok := delivery.Observe(delivery.Record{RequestedAt: t0}, delivery.Pass{Ready: true}, deadline); ok {
		t.Error("a zero pass time moved a record")
	}
	if _, ok := delivery.Observe(delivery.Record{Source: delivery.SourceAudit, RequestedAt: t0}, delivery.Pass{At: at(1), Ready: true}, deadline); ok {
		t.Error("an audit record moved")
	}
}
