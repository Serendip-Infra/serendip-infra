package reconcile

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

type fakeIdentity struct {
	cred   ClusterCredential
	life   time.Duration
	fail   int // renewals that fail first
	stuck  bool
	hangs  bool
	renews []time.Time
}

func (f *fakeIdentity) WhoAmI(context.Context) (string, error) { return "", nil }
func (f *fakeIdentity) Credential() ClusterCredential          { return f.cred }
func (f *fakeIdentity) Renew(ctx context.Context) error {
	f.renews = append(f.renews, time.Now())
	if f.hangs {
		<-ctx.Done()
		return ctx.Err()
	}
	if f.fail > 0 {
		f.fail--
		return errors.New("the cluster doesn't answer")
	}
	if !f.stuck {
		f.cred.NotBefore, f.cred.NotAfter = time.Now(), time.Now().Add(f.life)
	}
	return nil
}

func TestKeepClusterIdentity(t *testing.T) {
	const day = 24 * time.Hour
	for _, tc := range []struct {
		name  string
		own   bool
		life  time.Duration
		fail  int
		stuck bool
		hangs bool
		run   time.Duration
		// want is when each renewal happened, after the start.
		want []time.Duration
	}{
		{name: "a third of its life left", own: true, life: 360 * day, run: 500 * day, want: []time.Duration{240 * day, 480 * day}},
		{name: "not due yet", own: true, life: 360 * day, run: 239 * day},
		{name: "somebody else's", own: false, life: time.Hour, run: 2 * time.Hour},
		{name: "tried again after an hour at most", own: true, life: 360 * day, fail: 2, run: 241 * day,
			want: []time.Duration{240 * day, 240*day + time.Hour, 240*day + 2*time.Hour}},
		{name: "sooner when little is left", own: true, life: 30 * time.Minute, fail: 1, run: 25 * time.Minute,
			want: []time.Duration{20 * time.Minute, 21 * time.Minute}},
		// A minute without an answer, then a tenth of the 9 minutes left.
		{name: "a cluster that never answers", own: true, life: 30 * time.Minute, hangs: true, run: 22 * time.Minute,
			want: []time.Duration{20 * time.Minute, 21*time.Minute + 54*time.Second}},
		{name: "no later than the last isn't a busy loop", own: true, life: 3 * time.Minute, stuck: true, run: 2*time.Minute + 15*time.Second,
			want: []time.Duration{2 * time.Minute, 2*time.Minute + 10*time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				f := &fakeIdentity{life: tc.life, fail: tc.fail, stuck: tc.stuck, hangs: tc.hangs,
					cred: ClusterCredential{Own: tc.own, NotBefore: start, NotAfter: start.Add(tc.life)}}
				ctx, cancel := context.WithTimeout(t.Context(), tc.run)
				defer cancel()
				told := 0
				KeepClusterIdentity(ctx, f, func() { told++ })
				if tc.fail == 0 && !tc.hangs && told != len(tc.want) {
					t.Errorf("told of %d renewals, want %d", told, len(tc.want))
				}
				if len(f.renews) != len(tc.want) {
					t.Fatalf("renewed %d times (%v), want %d", len(f.renews), f.renews, len(tc.want))
				}
				for i, at := range f.renews {
					if got := at.Sub(start); got != tc.want[i] {
						t.Errorf("renewal %d after %s, want %s", i+1, got, tc.want[i])
					}
				}
			})
		})
	}
}
