package main

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

type fakeStorage struct{ ensured int }

func (f *fakeStorage) Ensure(context.Context, resource.Volume) (bool, string, string, error) {
	f.ensured++
	return true, "Bound", "", nil
}
func (f *fakeStorage) Delete(context.Context, resource.Volume) error { return nil }

func TestLazy_NotReadyUntilSetThenDelegates(t *testing.T) {
	l := &lazyStorage{}
	if _, _, _, err := l.Ensure(context.Background(), resource.Volume{}); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Fatalf("Ensure before set = %v, want ErrProviderNotReady", err)
	}
	if err := l.Delete(context.Background(), resource.Volume{}); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Fatalf("Delete before set = %v, want ErrProviderNotReady", err)
	}
	f := &fakeStorage{}
	l.set(f)
	if bound, _, _, err := l.Ensure(context.Background(), resource.Volume{}); err != nil || !bound || f.ensured != 1 {
		t.Errorf("Ensure after set = (%v, %v), calls %d; want delegated", bound, err, f.ensured)
	}
}

// claimStorage is storage that makes and deletes apps' volumes.
type claimStorage struct {
	fakeStorage
	asked, deleted []string
}

func (s *claimStorage) EnsureClaim(_ context.Context, c reconcile.Claim, _ bool) (reconcile.ClaimState, error) {
	s.asked = append(s.asked, c.Name)
	return reconcile.ClaimState{Exists: true}, nil
}
func (s *claimStorage) DeleteClaims(_ context.Context, id string) (bool, error) {
	s.deleted = append(s.deleted, id)
	return true, nil
}
func (s *claimStorage) DeleteClaim(_ context.Context, _, name string) (bool, error) {
	s.deleted = append(s.deleted, name)
	return true, nil
}

// A volume goes to the storage it's declared on, never to another because
// that one isn't there. Deleting works without the package.
func TestLazyStorage_RoutesClaims(t *testing.T) {
	ctx := t.Context()
	l, local, replicated := &lazyStorage{}, &claimStorage{}, &claimStorage{}
	l.set(local)
	on := reconcile.Claim{Name: "r", Storage: resource.StorageReplicated}
	if _, err := l.EnsureClaim(ctx, on, true); !errors.Is(err, reconcile.ErrReplicatedNotReady) || len(local.asked) != 0 {
		t.Fatalf("no package: %v, local asked %v", err, local.asked)
	}
	l.replicated.set(replicated)
	for _, c := range []reconcile.Claim{on, {Name: "l", Storage: resource.StorageLocal}} {
		if _, err := l.EnsureClaim(ctx, c, true); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(replicated.asked, []string{"r"}) || !slices.Equal(local.asked, []string{"l"}) {
		t.Errorf("replicated asked %v, local %v", replicated.asked, local.asked)
	}
	if gone, err := l.DeleteClaims(ctx, "v"); err != nil || !gone || !slices.Equal(local.deleted, []string{"v"}) {
		t.Errorf("DeleteClaims = %v, %v, %v", gone, err, local.deleted)
	}
}

func TestLazy_AllWrappersReportNotReady(t *testing.T) {
	ctx := context.Background()
	s, p := &lazySecrets{}, &lazyPlatform{}
	for name, err := range map[string]error{
		"Exists":            func() error { _, err := s.Exists(ctx, resource.Secret{}); return err }(),
		"WriteValue":        s.WriteValue(ctx, resource.Secret{}, nil),
		"ReadValue":         func() error { _, err := s.ReadValue(ctx, resource.Secret{}); return err }(),
		"Secrets.Delete":    s.Delete(ctx, resource.Secret{}),
		"EncryptionAtRest":  func() error { _, err := s.EncryptionAtRest(ctx); return err }(),
		"EnsureApplication": func() error { _, _, _, err := p.EnsureApplication(ctx, resource.Application{}); return err }(),
		"DeleteApplication": p.DeleteApplication(ctx, resource.Application{}),
		"EnsureComponent": func() error {
			_, err := p.EnsureComponent(ctx, resource.Application{}, resource.Component{})
			return err
		}(),
		"DeleteComponent": p.DeleteComponent(ctx, resource.Component{}),
	} {
		if !errors.Is(err, reconcile.ErrProviderNotReady) {
			t.Errorf("%s = %v, want ErrProviderNotReady", name, err)
		}
	}
}

// Failed setup is retried with doubling gaps, reported as SetupFailed in
// the meantime, and Ready once it succeeds.
func TestTracker_RetriesWithBackoffAndReportsReadiness(t *testing.T) {
	reg := provider.NewRegistry()
	tr := newTracker(reg, backoff{initial: 20 * time.Millisecond, max: 40 * time.Millisecond}, "storage")
	var times []time.Time
	ok := tr.run(context.Background(), "storage", func(context.Context) error {
		times = append(times, time.Now())
		if len(times) < 4 {
			if len(times) > 1 {
				if rd := reg.Readiness()["storage"]; rd.Ready || rd.Reason != readinessSetupFailed {
					t.Errorf("readiness during retry = %+v, want SetupFailed", rd)
				}
			}
			return errors.New("cluster unreachable")
		}
		return nil
	})
	if !ok || len(times) != 4 {
		t.Fatalf("run = %v after %d attempts, want success on attempt 4", ok, len(times))
	}
	gaps := []time.Duration{times[1].Sub(times[0]), times[2].Sub(times[1]), times[3].Sub(times[2])}
	if gaps[0] < 20*time.Millisecond || gaps[1] < 40*time.Millisecond || gaps[2] < 40*time.Millisecond || gaps[2] > 200*time.Millisecond {
		t.Errorf("gaps = %v, want ~20ms, ~40ms, then capped at ~40ms", gaps)
	}
	if rd := reg.Readiness()["storage"]; !rd.Ready || rd.Reason != readinessReady {
		t.Errorf("readiness = %+v, want Ready", rd)
	}
}

func TestTracker_StopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	tr := newTracker(provider.NewRegistry(), backoff{initial: time.Hour, max: time.Hour}, "storage")
	done := make(chan bool)
	go func() {
		done <- tr.run(ctx, "storage", func(context.Context) error { return errors.New("down") })
	}()
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case ok := <-done:
		if ok {
			t.Error("run = true after cancel, want false")
		}
	case <-time.After(time.Second):
		t.Fatal("run did not return after cancel")
	}
}

// The application platform starts only once the gateway has succeeded, with
// the gateway's endpoint; then the foundations loop re-ensures both, and a
// failed pass flips readiness to RepairFailed until the next good pass.
func TestSetupPlan_OrderingAndFoundations(t *testing.T) {
	reg := provider.NewRegistry()
	tr := newTracker(reg, backoff{initial: 5 * time.Millisecond, max: 5 * time.Millisecond},
		capStorage, capSecrets, capGateway, capAppPlatform)
	ep := reconcile.GatewayEndpoint{Name: "gw", Namespace: "ns", Host: "localhost", Port: 30080}

	var mu sync.Mutex
	var gatewayDone bool
	var gatewayAttempts int
	var platformEP reconcile.GatewayEndpoint
	var platformBeforeGateway bool
	var repairPasses atomic.Int32
	failRepair := atomic.Bool{}
	failRepair.Store(true)
	platformReady := make(chan struct{})
	var platformOnce sync.Once

	plan := setupPlan{
		storage: func(context.Context) error { return nil },
		secrets: func(context.Context, func(string)) error { return nil },
		gateway: func(context.Context) (reconcile.GatewayEndpoint, error) {
			mu.Lock()
			defer mu.Unlock()
			gatewayAttempts++
			if gatewayAttempts < 3 {
				if rd := reg.Readiness()[capAppPlatform]; rd.Ready {
					t.Error("application platform ready before the gateway")
				}
				return reconcile.GatewayEndpoint{}, errors.New("gateway not programmed")
			}
			gatewayDone = true
			return ep, nil
		},
		platform: func(_ context.Context, got reconcile.GatewayEndpoint) error {
			mu.Lock()
			defer mu.Unlock()
			platformBeforeGateway = !gatewayDone
			platformEP = got
			platformOnce.Do(func() { close(platformReady) })
			return nil
		},
		gatewayFoundations: func(context.Context) error { return nil },
		platformFoundations: func(_ context.Context, got reconcile.GatewayEndpoint) error {
			repairPasses.Add(1)
			if got != ep {
				t.Errorf("foundations endpoint = %+v, want %+v", got, ep)
			}
			if failRepair.Load() {
				return errors.New("environment deleted and could not be recreated")
			}
			return nil
		},
		reensureEvery: 10 * time.Millisecond,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	plan.start(ctx, tr)

	select {
	case <-platformReady:
	case <-time.After(2 * time.Second):
		t.Fatal("application platform setup never ran")
	}
	mu.Lock()
	if platformBeforeGateway || platformEP != ep {
		t.Errorf("platform ran before gateway = %v, with endpoint %+v", platformBeforeGateway, platformEP)
	}
	mu.Unlock()

	waitFor(t, func() bool { return reg.Readiness()[capAppPlatform].Reason == readinessRepairFailed })
	if reg.Readiness()[capAppPlatform].Ready {
		t.Error("RepairFailed capability still reported ready")
	}
	failRepair.Store(false)
	waitFor(t, func() bool { return reg.Readiness()[capAppPlatform].Ready })
	for _, name := range []string{capStorage, capSecrets, capGateway, capAppPlatform} {
		if !reg.Readiness()[name].Ready {
			t.Errorf("%s not ready: %+v", name, reg.Readiness()[name])
		}
	}
	if repairPasses.Load() < 2 {
		t.Errorf("foundations passes = %d, want repeated passes", repairPasses.Load())
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met before timeout")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestParseReensureInterval(t *testing.T) {
	tests := []struct {
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{"", 5 * time.Minute, false},
		{"30s", 30 * time.Second, false},
		{"10m", 10 * time.Minute, false},
		{"0s", 0, true},
		{"-1m", 0, true},
		{"five", 0, true},
	}
	for _, tt := range tests {
		got, err := parseReensureInterval(tt.raw)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("parseReensureInterval(%q) = (%v, %v), want (%v, err=%v)", tt.raw, got, err, tt.want, tt.wantErr)
		}
	}
}

// SERENDIP_COST_ROLLUP_AFTER (spec 030 T012, test only): unset is the
// default (0, read as 35 days); anything else a positive duration.
func TestParseCostRollupAfter(t *testing.T) {
	for _, tt := range []struct {
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{"", 0, false},
		{"1h", time.Hour, false},
		{"0s", 0, true},
		{"-1h", 0, true},
		{"a day", 0, true},
	} {
		got, err := parseCostRollupAfter(tt.raw)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("parseCostRollupAfter(%q) = (%v, %v), want (%v, err=%v)", tt.raw, got, err, tt.want, tt.wantErr)
		}
	}
}

// The gateway keeps being repaired while the application platform's setup
// is still failing; the platform's own foundations wait for its setup.
func TestSetupPlan_GatewayRepairedWhilePlatformSetupRetries(t *testing.T) {
	reg := provider.NewRegistry()
	tr := newTracker(reg, backoff{initial: 5 * time.Millisecond, max: 5 * time.Millisecond}, capGateway, capAppPlatform)
	var gatewayPasses, platformPasses atomic.Int32
	plan := setupPlan{
		storage: func(context.Context) error { return nil },
		secrets: func(context.Context, func(string)) error { return nil },
		gateway: func(context.Context) (reconcile.GatewayEndpoint, error) {
			return reconcile.GatewayEndpoint{Name: "gw"}, nil
		},
		platform: func(context.Context, reconcile.GatewayEndpoint) error {
			return errors.New("charts not installable yet")
		},
		gatewayFoundations: func(context.Context) error {
			gatewayPasses.Add(1)
			return nil
		},
		platformFoundations: func(context.Context, reconcile.GatewayEndpoint) error {
			platformPasses.Add(1)
			return nil
		},
		reensureEvery: 5 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	plan.start(ctx, tr)
	waitFor(t, func() bool { return gatewayPasses.Load() >= 3 })
	if n := platformPasses.Load(); n != 0 {
		t.Errorf("platform foundations ran %d times before its setup succeeded", n)
	}
	if rd := reg.Readiness()[capAppPlatform]; rd.Ready || rd.Reason != readinessSetupFailed {
		t.Errorf("platform readiness = %+v, want SetupFailed", rd)
	}
}

// While the secrets setup waits for cert-manager, its readiness says so
// (SettingUp, not SetupFailed); once it goes on it's "setting up" again,
// and the watch starts only after the setup succeeded (spec 036).
func TestSetupPlan_SecretsWaitingAndWatch(t *testing.T) {
	reg := provider.NewRegistry()
	tr := newTracker(reg, backoff{initial: 5 * time.Millisecond, max: 5 * time.Millisecond}, capSecrets)
	proceed, resumed, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var setupDone, watchBeforeSetup atomic.Bool
	watching, reportFailed := make(chan struct{}), make(chan struct{})
	plan := setupPlan{
		storage: func(context.Context) error { return nil },
		secrets: func(_ context.Context, waiting func(string)) error {
			waiting("waiting for cert-manager: its API isn't installed yet")
			<-proceed
			waiting("")
			close(resumed)
			<-finish
			setupDone.Store(true)
			return nil
		},
		gateway: func(ctx context.Context) (reconcile.GatewayEndpoint, error) {
			<-ctx.Done()
			return reconcile.GatewayEndpoint{}, ctx.Err()
		},
		secretsWatch: func(ctx context.Context, report func(error)) {
			watchBeforeSetup.Store(!setupDone.Load())
			report(errors.New("send SIGHUP to OpenBao: pods/exec forbidden"))
			<-reportFailed
			report(nil)
			close(watching)
			<-ctx.Done()
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	plan.start(ctx, tr)

	waitFor(t, func() bool {
		return reg.Readiness()[capSecrets].Message == "waiting for cert-manager: its API isn't installed yet"
	})
	if rd := reg.Readiness()[capSecrets]; rd.Ready || rd.Reason != readinessSettingUp {
		t.Errorf("readiness while waiting = %+v, want SettingUp", rd)
	}
	close(proceed)
	<-resumed
	if rd := reg.Readiness()[capSecrets]; rd.Message != "setting up" {
		t.Errorf("readiness after the wait = %+v, want \"setting up\"", rd)
	}
	select {
	case <-watching:
		t.Fatal("the watch started before the setup succeeded")
	default:
	}
	close(finish)
	// A failing check keeps the capability ready, and says what fails.
	waitFor(t, func() bool { return reg.Readiness()[capSecrets].Reason == readinessCheckFailing })
	if rd := reg.Readiness()[capSecrets]; !rd.Ready || rd.Message != "send SIGHUP to OpenBao: pods/exec forbidden" {
		t.Errorf("readiness while the check fails = %+v, want Ready with the error", rd)
	}
	close(reportFailed)
	select {
	case <-watching:
	case <-time.After(2 * time.Second):
		t.Fatal("the watch didn't run after the setup succeeded")
	}
	if watchBeforeSetup.Load() {
		t.Error("the watch ran before the setup returned")
	}
	if rd := reg.Readiness()[capSecrets]; !rd.Ready || rd.Reason != readinessReady || rd.Message != "" {
		t.Errorf("readiness after a passing check = %+v, want Ready with no message", rd)
	}
}

type fakeAuthenticator struct{}

func (fakeAuthenticator) Authenticate(context.Context, string) (identity.Principal, error) {
	return identity.Principal{Subject: "s", Name: "admin"}, nil
}

func TestLazyAuthenticator_NotReadyUntilSet(t *testing.T) {
	l := &lazyAuthenticator{}
	if _, err := l.Authenticate(context.Background(), "tok"); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Fatalf("before set = %v, want ErrProviderNotReady", err)
	}
	l.set(fakeAuthenticator{})
	if p, err := l.Authenticate(context.Background(), "tok"); err != nil || p.Name != "admin" {
		t.Errorf("after set = (%+v, %v), want delegated", p, err)
	}
}

// Identity waits for the gateway, then sets up alongside the application
// platform (neither blocks the other); a failed identity setup is retried
// and reported SetupFailed; once up, the foundations loop re-ensures it and
// reports RepairFailed on a bad pass.
func TestSetupPlan_IdentityAfterGatewayAlongsidePlatform(t *testing.T) {
	reg := provider.NewRegistry()
	tr := newTracker(reg, backoff{initial: 5 * time.Millisecond, max: 5 * time.Millisecond},
		capGateway, capAppPlatform, capIdentity)
	ep := reconcile.GatewayEndpoint{Name: "gw", Namespace: "ns", Host: "localhost", Port: 30080}

	gatewayGate := make(chan struct{})
	platformGate := make(chan struct{}) // holds platform setup until identity is up
	var identityAttempts, identityRepairs atomic.Int32
	var identityEP atomic.Value
	failIdentityRepair := atomic.Bool{}
	failIdentityRepair.Store(true)

	plan := setupPlan{
		storage: func(context.Context) error { return nil },
		secrets: func(context.Context, func(string)) error { return nil },
		gateway: func(ctx context.Context) (reconcile.GatewayEndpoint, error) {
			<-gatewayGate
			return ep, nil
		},
		platform: func(ctx context.Context, _ reconcile.GatewayEndpoint) error {
			select {
			case <-platformGate:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		identity: func(_ context.Context, got reconcile.GatewayEndpoint) error {
			identityEP.Store(got)
			if identityAttempts.Add(1) < 3 {
				return errors.New("chart not installable yet")
			}
			return nil
		},
		gatewayFoundations:  func(context.Context) error { return nil },
		platformFoundations: func(context.Context, reconcile.GatewayEndpoint) error { return nil },
		identityFoundations: func(context.Context, reconcile.GatewayEndpoint) error {
			identityRepairs.Add(1)
			if failIdentityRepair.Load() {
				return errors.New("route deleted and could not be recreated")
			}
			return nil
		},
		reensureEvery: 10 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	plan.start(ctx, tr)

	time.Sleep(20 * time.Millisecond)
	if n := identityAttempts.Load(); n != 0 {
		t.Fatalf("identity setup ran %d times before the gateway was up", n)
	}
	if rd := reg.Readiness()[capIdentity]; rd.Ready || rd.Reason != readinessSettingUp {
		t.Errorf("identity readiness before gateway = %+v, want SettingUp", rd)
	}
	close(gatewayGate)

	// Identity becomes ready while the platform's setup is still blocked.
	waitFor(t, func() bool { return identityAttempts.Load() >= 3 })
	waitFor(t, func() bool {
		return reg.Readiness()[capIdentity].Ready || reg.Readiness()[capIdentity].Reason == readinessRepairFailed
	})
	if got := identityEP.Load(); got != ep {
		t.Errorf("identity endpoint = %+v, want %+v", got, ep)
	}
	if reg.Readiness()[capAppPlatform].Ready {
		t.Error("platform ready although its setup is still blocked")
	}

	waitFor(t, func() bool { return reg.Readiness()[capIdentity].Reason == readinessRepairFailed })
	failIdentityRepair.Store(false)
	waitFor(t, func() bool { return reg.Readiness()[capIdentity].Ready })
	close(platformGate)
	waitFor(t, func() bool { return reg.Readiness()[capAppPlatform].Ready })
	if identityRepairs.Load() < 2 {
		t.Errorf("identity foundations passes = %d, want repeated passes", identityRepairs.Load())
	}
}

// plainPlatform is an application platform that keeps no releases.
type plainPlatform struct {
	reconcile.ApplicationPlatformProvider
}

// A platform that keeps no releases refuses a backup's, rather than drop
// them, and saves none; one not set up yet says so (spec 038 T014a).
func TestLazyPlatform_Releases(t *testing.T) {
	ctx := context.Background()
	p := &lazyPlatform{}
	if err := p.PutReleases(ctx, resource.Component{}, nil); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("not set up: %v", err)
	}
	p.set(plainPlatform{})
	if err := p.PutReleases(ctx, resource.Component{}, []resource.SavedRelease{{Name: "r"}}); err == nil {
		t.Error("releases dropped by a platform that can't keep them")
	}
	if err := p.PutReleases(ctx, resource.Component{}, nil); err != nil {
		t.Errorf("none to put: %v", err)
	}
	if rs, err := p.SaveReleases(ctx, []resource.Component{{}}); err != nil || rs != nil {
		t.Errorf("saved %v, %v", rs, err)
	}
}
