package audit

import "context"

type actorKey struct{}
type requestIDKey struct{}
type interfaceKey struct{}
type subjectKey struct{}
type policyDecisionKey struct{}
type sponsorKey struct{}
type causeKey struct{}
type requestVerbKey struct{}

// DeclaredSuffix ends an interface that the client named itself
// ("cli (declared)"): it's what the client says, not what was checked.
const DeclaredSuffix = " (declared)"

// WithPolicyDecision returns a context carrying the authorization decision
// that allowed the request (spec 017 plan.md decision 8), recorded with
// every mutation the request makes.
func WithPolicyDecision(ctx context.Context, decision string) context.Context {
	return context.WithValue(ctx, policyDecisionKey{}, decision)
}

// PolicyDecisionFrom returns the decision set by WithPolicyDecision, or nil
// when none was made (a mutation outside any request, such as the
// reconciler's).
func PolicyDecisionFrom(ctx context.Context) *string {
	d, _ := ctx.Value(policyDecisionKey{}).(string)
	if d == "" {
		return nil
	}
	return &d
}

// WithSubject returns a context carrying the stable subject of the person
// behind the actor (spec 017), read back by SubjectFrom and recorded with
// every mutation the request makes.
func WithSubject(ctx context.Context, subject string) context.Context {
	return context.WithValue(ctx, subjectKey{}, subject)
}

// SubjectFrom returns the subject set by WithSubject, or "" when the actor
// isn't a person (an API key, the reconciler).
func SubjectFrom(ctx context.Context) string {
	subject, _ := ctx.Value(subjectKey{}).(string)
	return subject
}

// WithSponsor returns a context carrying the sponsor of the agent behind
// the actor (spec 018), read back by SponsorFrom and recorded with every
// mutation the request makes.
func WithSponsor(ctx context.Context, sponsor string) context.Context {
	return context.WithValue(ctx, sponsorKey{}, sponsor)
}

// SponsorFrom returns the sponsor set by WithSponsor, or "" when the actor
// isn't an agent.
func SponsorFrom(ctx context.Context) string {
	sponsor, _ := ctx.Value(sponsorKey{}).(string)
	return sponsor
}

// WithCause returns a context carrying why the request's changes are made
// (spec 029 plan decision 10), read back by CauseFrom and recorded with
// every mutation the request makes.
func WithCause(ctx context.Context, cause string) context.Context {
	return context.WithValue(ctx, causeKey{}, cause)
}

// CauseFrom returns the cause set by WithCause, or "" when there is none.
func CauseFrom(ctx context.Context) string {
	cause, _ := ctx.Value(causeKey{}).(string)
	return cause
}

// WithRequestVerb returns a context carrying what a request asks for, read
// back by RequestVerbFrom: a refusal's row has nothing else to tell it by
// when its decision names no action.
func WithRequestVerb(ctx context.Context, v Verb) context.Context {
	return context.WithValue(ctx, requestVerbKey{}, v)
}

// RequestVerbFrom returns the verb set by WithRequestVerb, or "".
func RequestVerbFrom(ctx context.Context) Verb {
	v, _ := ctx.Value(requestVerbKey{}).(Verb)
	return v
}

// WithActor returns a context carrying the given actor identity, read
// back by ActorFrom. There is no real identity/auth system yet (that
// arrives with spec 002's HTTP API and beyond) -- callers supply this
// explicitly: tests set it directly, a future HTTP handler will derive it
// from an authenticated request.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// ActorFrom returns the actor set by WithActor, or "unknown" if none was
// set. A mutation must never silently attribute to an empty actor string.
func ActorFrom(ctx context.Context) string {
	actor, _ := ctx.Value(actorKey{}).(string)
	if actor == "" {
		return "unknown"
	}
	return actor
}

// WithRequestID returns a context carrying the given request ID, read
// back by RequestIDFrom. Set by api's request-ID middleware (spec 002);
// core/store/sqlite reads it back to attach to the audit_log row for
// whatever mutation the request causes.
func WithRequestID(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, requestID)
}

// RequestIDFrom returns the request ID set by WithRequestID, or "" if
// none was set -- e.g. a direct core/store call made outside any HTTP
// request (a test, a future reconciler) has no request to attach.
func RequestIDFrom(ctx context.Context) string {
	requestID, _ := ctx.Value(requestIDKey{}).(string)
	return requestID
}

// WithInterface returns a context carrying the name of the interface
// making a mutation (e.g. "http" for spec 002's API), read back by
// InterfaceFrom.
func WithInterface(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, interfaceKey{}, name)
}

// InterfaceFrom returns the interface name set by WithInterface, or
// "core" if none was set -- preserves spec 001's behavior (every
// mutation was made directly against core/store, with no HTTP/CLI/MCP
// layer yet) for any caller that doesn't set this explicitly, e.g. tests.
func InterfaceFrom(ctx context.Context) string {
	name, _ := ctx.Value(interfaceKey{}).(string)
	if name == "" {
		return "core"
	}
	return name
}
