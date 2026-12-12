package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

// issueJoinToken makes a short-lived worker join token on a control-plane
// member (spec 031 plan decision 7; T001: `k3s token create` joins
// workers). The token goes to serendipd's memory in the outcome only,
// never in a result, progress line or log.
func (h Host) issueJoinToken(ctx context.Context, op client.Operation, s *run.Session) (run.Outcome, error) {
	forNode, err := param(op.Spec.Params, "forNode")
	if err != nil {
		return run.Outcome{}, err
	}
	if !idRE.MatchString(forNode) {
		return run.Outcome{}, errors.New("the forNode parameter isn't a Node ID")
	}
	if h.installed() != installServer {
		return run.Outcome{}, errors.New("only a control-plane member can make a join token, and this machine isn't one")
	}
	out, err := h.Run.Run(ctx, Command{Name: k3sBin, Args: []string{"token", "create",
		"--ttl", tokenTTL, "--description", tokenDescription + forNode}})
	token := strings.TrimSpace(out)
	markToken(s, token)
	if err != nil {
		return run.Outcome{}, fmt.Errorf("make a join token: %w", err)
	}
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return run.Outcome{}, errors.New("make a join token: k3s printed no token")
	}
	s.Progress("made a worker join token for Node " + forNode + ", valid for " + tokenTTL)
	return run.Outcome{JoinToken: token}, nil
}

// verifyIssueJoinToken: a token made before a restart can't be handed
// over again (only its maker saw it); it expires on its own, and the join
// asks for a new one.
func (h Host) verifyIssueJoinToken(context.Context, client.Operation, *run.Session) (run.Outcome, error) {
	return run.Outcome{}, notDone("a token made before the restart can't be handed over (it expires within %s); the join asks for a new one", tokenTTL)
}

// markToken marks a K3s token and its parts as secrets.
func markToken(s *run.Session, token string) {
	for _, p := range tokenParts(token) {
		s.Secret(p)
	}
}

// tokenParts are a K3s token's forms that must never be quoted: the full
// "K10<ca-hash>::<id>.<secret>", the bootstrap token "<id>.<secret>", and
// the secret alone; for the server token "K10<ca-hash>::server:<secret>",
// "server:<secret>" and the secret.
func tokenParts(token string) []string {
	parts := []string{token}
	if _, boot, ok := strings.Cut(token, "::"); ok {
		parts = append(parts, boot)
		token = boot
	}
	if user, secret, ok := strings.Cut(token, ":"); ok && (user == "server" || user == "node") {
		return append(parts, secret)
	}
	if _, secret, ok := strings.Cut(token, "."); ok {
		parts = append(parts, secret)
	}
	return parts
}
