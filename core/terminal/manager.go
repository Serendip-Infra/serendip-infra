package terminal

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Limits (spec 035 plan decision 15).
const (
	MaxPerPerson = 2
	MaxOpen      = 10
	// IdleLimit counts from the last thing typed. Output doesn't count: a
	// program that keeps writing would hold an abandoned terminal open.
	IdleLimit  = 10 * time.Minute
	TotalLimit = 60 * time.Minute

	// checkEvery is how often an open session is checked again, so that one
	// that's no longer allowed ends within a minute.
	checkEvery   = 30 * time.Second
	checkTimeout = 10 * time.Second
	// attachWithin is how long a session waits for its reader.
	attachWithin = 30 * time.Second
	// openTimeout is within what a client waits for an answer.
	openTimeout = 20 * time.Second
	// endTimeout bounds ending a session's processes, and recording its end.
	endTimeout = 20 * time.Second
	// recoverEvery and recoverFor bound ending what a crash left open, while
	// the platform isn't reachable.
	recoverEvery = 30 * time.Second
	recoverFor   = 10 * time.Minute
)

var (
	// ErrNotFound is a session that isn't open, or is another person's.
	ErrNotFound = errors.New("no such terminal session")
	// ErrTooManyYours and ErrTooMany are the limits.
	ErrTooManyYours = fmt.Errorf("you have %d terminals open, the most one person can have; close one first", MaxPerPerson)
	ErrTooMany      = fmt.Errorf("%d terminals are open, the most this server allows; try again later", MaxOpen)
	// ErrSize is a size no terminal has.
	ErrSize = fmt.Errorf("%w: a terminal's size is 1 to %d columns and rows", resource.ErrValidation, maxSide)
	// ErrPlace is an instance or container that isn't running.
	ErrPlace = fmt.Errorf("%w: no such instance or container is running", resource.ErrValidation)
	// ErrAttached is a second reader.
	ErrAttached = errors.New("this terminal's output is already being read")
	// ErrStopping: the server is stopping.
	ErrStopping = errors.New("Serendip is stopping")
)

// Config is what a Manager needs. All of it is required.
type Config struct {
	Opener       Opener
	Store        store.TerminalStore
	Deployments  func(ctx context.Context, id string) (resource.Deployment, error)
	Environments func(ctx context.Context, id string) (resource.Environment, error)
	// Decide is the policy engine's.
	Decide func(ctx context.Context, p policy.Principal, a policy.Action, at resource.Scope) (policy.Decision, error)
}

// Caller says who is using a session now. ok is false once they're signed
// out. It must not count as the person doing something: a terminal left open
// may not keep a sign-in alive.
type Caller func(ctx context.Context) (p policy.Principal, ok bool, err error)

// Request asks for a terminal. Without an instance it's the newest one, and
// without a container the app's own.
type Request struct {
	Deployment string
	Instance   string
	Container  string
	Size       Size
	Caller     Caller
}

// Manager keeps the open sessions. Safe for concurrent use.
type Manager struct {
	cfg Config

	mu       sync.Mutex
	open     map[string]*Session // by ID
	stopping bool
	rechecks int // how many Recheck asked for
}

// NewManager returns a Manager without sessions.
func NewManager(cfg Config) *Manager { return &Manager{cfg: cfg, open: map[string]*Session{}} }

// target is what a check found.
type target struct {
	deployment  resource.Deployment
	environment resource.Environment
	instances   []Instance
	// decision is what allowed it, for the record.
	decision string
}

// check finds out whether caller may have a terminal in the Deployment, and
// where. A *Refused says why not; any other error, that it couldn't be found
// out. The permission is looked at before anything about the Deployment.
func (m *Manager) check(ctx context.Context, deployment string, caller Caller) (policy.Principal, target, error) {
	var t target
	p, ok, err := caller(ctx)
	if err != nil {
		return p, t, fmt.Errorf("who is calling: %w", err)
	}
	if !ok || p.ID == "" {
		return p, t, &Refused{Reason: SignedOut}
	}
	act, at := policy.Action{Name: policy.ActionDeploymentTerminal}, resource.Scope{Kind: resource.KindDeployment, ID: deployment}
	d, err := m.cfg.Decide(ctx, p, act, at)
	if err != nil {
		return p, t, fmt.Errorf("the permission: %w", err)
	}
	if d.Effect != policy.Allow {
		// No role helps these, so they aren't told to get one.
		if p.Type != resource.PrincipalPerson || p.Guarded() || p.Run != nil {
			return p, t, &Refused{Reason: NotAPerson}
		}
		return p, t, &Refused{Reason: NotPermitted}
	}
	t.decision = d.Describe(act, at)
	if t.deployment, t.environment, err = m.read(ctx, deployment); err != nil {
		return p, t, err
	}
	if !t.environment.Spec.Terminals {
		return p, t, &Refused{Reason: NotAllowedHere}
	}
	if t.instances, err = m.cfg.Opener.TerminalInstances(ctx, t.deployment, t.environment); err != nil {
		return p, t, fmt.Errorf("the instances: %w", err)
	}
	return p, t, nil
}

// read reads a Deployment and its Environment. Without either, nothing of it
// runs.
func (m *Manager) read(ctx context.Context, deployment string) (resource.Deployment, resource.Environment, error) {
	d, err := m.cfg.Deployments(ctx, deployment)
	if errors.Is(err, store.ErrNotFound) {
		return d, resource.Environment{}, &Refused{Reason: InstanceGone}
	}
	if err != nil {
		return d, resource.Environment{}, fmt.Errorf("the deployment: %w", err)
	}
	var envID string
	for _, o := range d.Metadata.OwnerRefs {
		if o.Kind == resource.KindEnvironment {
			envID = o.ID
		}
	}
	env, err := m.cfg.Environments(ctx, envID)
	if errors.Is(err, store.ErrNotFound) {
		return d, env, &Refused{Reason: InstanceGone}
	}
	if err != nil {
		return d, env, fmt.Errorf("the environment: %w", err)
	}
	return d, env, nil
}

// has says whether at is running.
func (t target) has(at Place) bool {
	return slices.ContainsFunc(t.instances, func(i Instance) bool { return i.Name == at.Instance && slices.Contains(i.Containers, at.Container) })
}

// choose is the place a request names, or the one it leaves open.
func (t target) choose(instance, container string) (Place, error) {
	if len(t.instances) == 0 {
		return Place{}, &Refused{Reason: InstanceGone}
	}
	for _, i := range t.instances {
		if (instance != "" && i.Name != instance) || len(i.Containers) == 0 {
			continue
		}
		at := Place{Instance: i.Name, Container: container}
		if container == "" {
			at.Container = i.Containers[0]
		}
		if t.has(at) {
			return at, nil
		}
	}
	return Place{}, ErrPlace
}

// Instances are the places a terminal can be opened in, for caller: refused
// as Open would be.
func (m *Manager) Instances(ctx context.Context, deployment string, caller Caller) ([]Instance, error) {
	_, t, err := m.check(ctx, deployment, caller)
	return t.instances, err
}

// Open opens a terminal, after recording that it does: a session that can't
// be recorded isn't opened. ctx is the request's, and carries who asked for
// the record; the session outlives it.
func (m *Manager) Open(ctx context.Context, r Request) (*Session, error) {
	if !r.Size.Valid() {
		return nil, ErrSize
	}
	m.mu.Lock()
	rechecks := m.rechecks
	m.mu.Unlock()
	p, t, err := m.check(ctx, r.Deployment, r.Caller)
	if err != nil {
		return nil, err
	}
	at, err := t.choose(r.Instance, r.Container)
	if err != nil {
		return nil, err
	}
	s := &Session{m: m, id: id.New(), person: p.ID, deployment: r.Deployment, at: at, caller: r.Caller,
		out: newOutput(), ending: make(chan struct{}), done: make(chan struct{}), recheck: make(chan struct{}, 1), attached: make(chan struct{}), gone: make(chan struct{})}
	if err := m.reserve(s, rechecks); err != nil {
		return nil, err
	}
	if _, err := m.cfg.Store.StartTerminal(audit.WithPolicyDecision(ctx, t.decision), store.TerminalSession{ID: s.id, Deployment: r.Deployment,
		Environment: t.environment.Metadata.ID, Instance: at.Instance, Container: at.Container}); err != nil {
		s.end(NotOpened)
		close(s.done)
		m.forget(s)
		return nil, err
	}
	// From here the session ends by itself, whatever becomes of the request:
	// a shell may have started.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openTimeout)
	defer cancel()
	conn, err := m.cfg.Opener.OpenTerminal(ctx, t.deployment, t.environment, at, s.id, r.Size)
	if err != nil {
		s.end(NotOpened)
		go s.finish()
		return nil, fmt.Errorf("open a terminal: %w", err)
	}
	s.start(conn)
	return s, nil
}

// reserve counts s against the limits before anything is opened for it.
// A Recheck since there were rechecks of them didn't find s, so it's queued.
func (m *Manager) reserve(s *Session, rechecks int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping {
		return ErrStopping
	}
	yours, all := 0, 0
	for _, o := range m.open {
		select {
		case <-o.done: // it only waits for its reader
			continue
		default:
		}
		all++
		// One that ended is only being tidied up: it counts for the server.
		if o.person == s.person && o.Reason() == "" {
			yours++
		}
	}
	if yours >= MaxPerPerson {
		return ErrTooManyYours
	}
	if all >= MaxOpen {
		return ErrTooMany
	}
	m.open[s.id] = s
	if m.rechecks != rechecks {
		s.recheck <- struct{}{} // empty: nobody else had s until now
	}
	return nil
}

// mayWait says whether one more session that's done may wait for its reader:
// each holds what it has to show, so only MaxOpen of them do.
func (m *Manager) mayWait() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	waiting := 0
	for _, o := range m.open {
		select {
		case <-o.done:
			waiting++
		default:
		}
	}
	return waiting <= MaxOpen // the one that asks is among them
}

// forget takes s off the open ones: nobody finds it any more.
func (m *Manager) forget(s *Session) {
	m.mu.Lock()
	delete(m.open, s.id)
	m.mu.Unlock()
	close(s.gone)
}

// Session is person's open session, ErrNotFound for another person's, and
// for one whose shell isn't there yet.
func (m *Manager) Session(sessionID, person string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.open[sessionID]
	if s == nil || person == "" || s.person != person || !s.started() {
		return nil, ErrNotFound
	}
	return s, nil
}

// Recheck has the person's sessions checked now rather than at their next
// turn, because their sign-ins may have ended. It doesn't wait.
func (m *Manager) Recheck(person string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rechecks++
	for _, s := range m.open {
		if s.person == person {
			select {
			case s.recheck <- struct{}{}:
			default: // one is due already
			}
		}
	}
}

// Stop ends every session because the server stops, and waits until their
// ends are recorded or ctx ends. None is opened after it.
func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	m.stopping = true
	all := make([]*Session, 0, len(m.open))
	for _, s := range m.open {
		all = append(all, s)
	}
	m.mu.Unlock()
	for _, s := range all {
		s.end(ServerStopped)
	}
	for _, s := range all {
		select {
		case <-s.done:
		case <-ctx.Done():
			return fmt.Errorf("terminal: the next start ends what's still open: %w", ctx.Err())
		}
	}
	return nil
}

// Recover ends what sessions left open when the server last stopped without
// ending them: their processes, and their record. It's for a start, returns
// when all are ended or ctx is, and keeps trying for a while when the
// platform isn't reachable yet.
func (m *Manager) Recover(ctx context.Context) error {
	left, err := m.cfg.Store.OpenTerminals(ctx)
	if err != nil {
		return err
	}
	m.mu.Lock()
	left = slices.DeleteFunc(left, func(s store.TerminalSession) bool { return m.open[s.ID] != nil })
	m.mu.Unlock()
	giveUp := time.Now().Add(recoverFor)
	var unrecorded error // one that fails doesn't keep the others running
	for len(left) > 0 {
		last := !time.Now().Before(giveUp)
		var again []store.TerminalSession
		for _, s := range left {
			err := m.endMarked(ctx, s.Deployment, Place{s.Instance, s.Container}, s.ID)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil && !last {
				again = append(again, s)
				continue
			}
			if err != nil {
				log.Printf("terminal: session %s: what a stop of Serendip left running couldn't be ended: %v", s.ID, err)
			}
			if err := m.record(ctx, s.ID, store.TerminalEnd{Because: string(ServerStopped), ProcessesMayRemain: err != nil}); err != nil {
				unrecorded = errors.Join(unrecorded, fmt.Errorf("terminal: record the end of session %s: %w", s.ID, err))
			}
		}
		if left = again; len(left) == 0 {
			break
		}
		select {
		case <-time.After(recoverEvery):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return unrecorded
}

// endMarked ends what a session started. A Deployment that's gone took its
// instances along.
func (m *Manager) endMarked(ctx context.Context, deployment string, at Place, mark string) error {
	ctx, cancel := context.WithTimeout(ctx, endTimeout)
	defer cancel()
	d, env, err := m.read(ctx, deployment)
	if refused := (*Refused)(nil); errors.As(err, &refused) {
		return nil
	}
	if err != nil {
		return err
	}
	return m.cfg.Opener.EndMarked(ctx, d, env, at, mark)
}

// record writes a session's end. One already recorded is fine.
func (m *Manager) record(ctx context.Context, sessionID string, end store.TerminalEnd) error {
	ctx, cancel := context.WithTimeout(ctx, endTimeout)
	defer cancel()
	if err := m.cfg.Store.EndTerminal(ctx, sessionID, end); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return nil
}
