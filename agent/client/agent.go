package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The agent channel's answers this client tells apart (spec 031 plan
// decision 6).
var (
	// ErrUnauthorized is a 401: on /agent/join a refused invitation code
	// (JoinStatus says why), elsewhere a revoked or unknown credential.
	ErrUnauthorized = errors.New("client: unauthorized")
	// ErrNameInUse is the redemption's 409: a Node of that name is
	// enrolled already.
	ErrNameInUse = errors.New("client: node name in use")
)

// ConflictError is a 409 from an operation route, with the server's
// detail ("not ready", "not claimable", or a result already recorded).
type ConflictError struct{ Detail string }

func (e *ConflictError) Error() string { return "client: conflict: " + e.Detail }

// StatusError is any other answer that isn't the one expected.
type StatusError struct {
	Code   int
	Detail string
}

func (e *StatusError) Error() string { return fmt.Sprintf("client: status %d: %s", e.Code, e.Detail) }

// The wire shapes below mirror core/resource's (NodeReport, NodeHardware,
// NodeOperation) and api's agent channel bodies. They're redefined, not
// imported: agent/ is just another API client (constitution 7).

// Report is what the agent tells the control plane about its machine.
type Report struct {
	OS                   string          `json:"os,omitempty"`
	Distribution         string          `json:"distribution,omitempty"`
	Kernel               string          `json:"kernel,omitempty"`
	Arch                 string          `json:"arch,omitempty"`
	InitSystem           string          `json:"initSystem,omitempty"`
	Hostname             string          `json:"hostname,omitempty"`
	Addresses            []string        `json:"addresses,omitempty"`
	DNSServers           []string        `json:"dnsServers,omitempty"`
	FreeDiskBytes        int64           `json:"freeDiskBytes,omitempty"`
	ClusterInstalled     bool            `json:"clusterInstalled,omitempty"`
	ControlPlaneInstance string          `json:"controlPlaneInstance,omitempty"`
	ReachesPrimary       map[string]bool `json:"reachesPrimary,omitempty"`
	ReplicatedStorage    string          `json:"replicatedStorage,omitempty"`
	AgentVersion         string          `json:"agentVersion,omitempty"`
}

// Hardware is what the agent measured.
type Hardware struct {
	CPUCores              int    `json:"cpuCores,omitempty"`
	MemoryBytes           int64  `json:"memoryBytes,omitempty"`
	DiskType              string `json:"diskType,omitempty"`
	DiskBytes             int64  `json:"diskBytes,omitempty"`
	NetworkMbps           int    `json:"networkMbps,omitempty"`
	VirtualizationSupport bool   `json:"virtualizationSupport,omitempty"`
}

// Membership is a control-plane member's own view of its datastore.
type Membership struct {
	ActivePeers int  `json:"activePeers"`
	HasLeader   bool `json:"hasLeader"`
}

// Heartbeat is sent every 30 s. Report is set only when it changed since
// the last one the server took (RP-178: an idle heartbeat writes nothing).
type Heartbeat struct {
	AgentVersion string      `json:"agentVersion"`
	Membership   *Membership `json:"membership,omitempty"`
	Report       *Report     `json:"report,omitempty"`
}

// Operation phases.
const (
	PhasePending   = "Pending"
	PhaseClaimed   = "Claimed"
	PhaseSucceeded = "Succeeded"
	PhaseFailed    = "Failed"
)

// Operation is a NodeOperation as the agent reads it.
type Operation struct {
	Metadata struct {
		ID   string `json:"id"`
		Name string `json:"name,omitempty"`
	} `json:"metadata"`
	Spec struct {
		Type       string            `json:"type"`
		Params     map[string]string `json:"params,omitempty"`
		ApprovalID string            `json:"approvalId,omitempty"`
		PlanID     string            `json:"planId,omitempty"`
		PlanStep   int               `json:"planStep,omitempty"`
	} `json:"spec"`
	Status struct {
		Phase string `json:"phase"`
	} `json:"status"`
}

// Claimed is the claim's answer: the operation, and for a join its token,
// once (plan decision 7).
type Claimed struct {
	Operation Operation `json:"operation"`
	JoinToken string    `json:"joinToken,omitempty"`
}

// Result is how an operation ended. JoinToken is a token operation's
// hand-over, on success only.
type Result struct {
	Phase     string            `json:"phase"`
	Result    map[string]string `json:"result,omitempty"`
	Error     string            `json:"error,omitempty"`
	JoinToken string            `json:"joinToken,omitempty"`
}

// Joined is the redemption's answer: the only time the credential is sent.
type Joined struct {
	NodeID     string `json:"nodeId"`
	Name       string `json:"name"`
	Credential string `json:"credential"`
}

// Agent speaks to a control plane's agent channel. Credential is the
// node's (empty before it joins).
type Agent struct {
	base       string
	credential string
	http       *http.Client
}

// NewAgent returns a client for the agent channel at base
// (https://host:port). Over https (spec 034 plan decision 9) ca, the
// channel's CA certificate (PEM), is the only root it trusts, and the
// channel's certificate must name base's host: the system's roots never
// count, and nothing is sent before both check. A plain http:// base
// takes no CA: an agent that joined before spec 034 speaks it until it
// moves to TLS. Neither follows a redirect or uses a proxy.
func NewAgent(base, credential string, ca []byte) (*Agent, error) {
	base = strings.TrimRight(base, "/")
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("client: the agent channel %q isn't a URL with a host", base)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// The channel is on the LAN: never through a proxy from the
	// environment.
	transport.Proxy = nil
	switch {
	case u.Scheme == "https" && len(ca) == 0:
		return nil, errors.New("client: the agent channel over TLS needs its CA (the install script hands it to `serendip-agent join`)")
	case u.Scheme == "https":
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(ca) {
			return nil, errors.New("client: the agent channel's CA holds no PEM certificate")
		}
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}
	case u.Scheme == "http" && len(ca) != 0:
		return nil, errors.New("client: a CA was given for a plain http:// agent channel")
	case u.Scheme != "http":
		return nil, fmt.Errorf("client: the agent channel %q isn't http(s)", base)
	}
	return &Agent{base: base, credential: credential, http: &http.Client{Timeout: 30 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Join redeems an invitation (POST /agent/join).
func (a *Agent) Join(ctx context.Context, code, name string, hw Hardware, rep Report) (Joined, error) {
	body := struct {
		Code     string   `json:"code"`
		Name     string   `json:"name,omitempty"`
		Hardware Hardware `json:"hardware"`
		Report   Report   `json:"report"`
	}{code, name, hw, rep}
	var out Joined
	err := a.do(ctx, http.MethodPost, "/agent/join", false, body, http.StatusCreated, &out)
	if c, ok := errors.AsType[*ConflictError](err); ok {
		return Joined{}, fmt.Errorf("%w: %s", ErrNameInUse, c.Detail)
	}
	return out, err
}

// JoinStatus asks why a code was refused, naming it by its hash only:
// active, used, expired, revoked or unknown (criterion 2).
func (a *Agent) JoinStatus(ctx context.Context, code string) (string, error) {
	sum := sha256.Sum256([]byte(code))
	var out struct {
		State string `json:"state"`
	}
	err := a.do(ctx, http.MethodPost, "/agent/join/status", false, map[string]string{"codeHash": hex.EncodeToString(sum[:])}, http.StatusOK, &out)
	return out.State, err
}

// Heartbeat sends one heartbeat.
func (a *Agent) Heartbeat(ctx context.Context, nodeID string, hb Heartbeat) error {
	return a.do(ctx, http.MethodPost, a.node(nodeID, "heartbeat"), true, hb, http.StatusNoContent, nil)
}

// SendReport replaces the machine's report and hardware.
func (a *Agent) SendReport(ctx context.Context, nodeID string, rep Report, hw Hardware) error {
	body := struct {
		Report   Report   `json:"report"`
		Hardware Hardware `json:"hardware"`
	}{rep, hw}
	return a.do(ctx, http.MethodPost, a.node(nodeID, "report"), true, body, http.StatusNoContent, nil)
}

// Operations lists the Node's Pending and Claimed operations, oldest
// first.
func (a *Agent) Operations(ctx context.Context, nodeID string) ([]Operation, error) {
	var out []Operation
	err := a.do(ctx, http.MethodGet, a.node(nodeID, "operations"), true, nil, http.StatusOK, &out)
	return out, err
}

// Claim moves a Pending operation to Claimed.
func (a *Agent) Claim(ctx context.Context, nodeID, opID string) (Claimed, error) {
	var out Claimed
	err := a.do(ctx, http.MethodPost, a.op(nodeID, opID, "claim"), true, nil, http.StatusOK, &out)
	return out, err
}

// Progress adds one line to a Claimed operation.
func (a *Agent) Progress(ctx context.Context, nodeID, opID, message string) error {
	return a.do(ctx, http.MethodPost, a.op(nodeID, opID, "progress"), true, map[string]string{"message": message}, http.StatusNoContent, nil)
}

// Finish records an operation's result.
func (a *Agent) Finish(ctx context.Context, nodeID, opID string, r Result) error {
	return a.do(ctx, http.MethodPost, a.op(nodeID, opID, "result"), true, r, http.StatusNoContent, nil)
}

// ChannelTLS is where the agent channel serves TLS and the CA its
// certificate chains to (spec 034 plan decision 9).
type ChannelTLS struct {
	Server   string `json:"server"`
	CA       string `json:"ca"`
	CASHA256 string `json:"caSha256"`
}

// ChannelCA asks the channel, with the node's credential, for its TLS
// address and CA: an agent that joined over plain HTTP moves with them.
func (a *Agent) ChannelCA(ctx context.Context, nodeID string) (ChannelTLS, error) {
	var out ChannelTLS
	err := a.do(ctx, http.MethodGet, a.node(nodeID, "ca"), true, nil, http.StatusOK, &out)
	return out, err
}

// Plain reports whether the client speaks plain HTTP: an agent that
// joined before spec 034.
func (a *Agent) Plain() bool { return strings.HasPrefix(a.base, "http://") }

func (a *Agent) node(nodeID, rest string) string {
	return "/v1/agent/nodes/" + url.PathEscape(nodeID) + "/" + rest
}

func (a *Agent) op(nodeID, opID, rest string) string {
	return a.node(nodeID, "operations/"+url.PathEscape(opID)+"/"+rest)
}

// do sends one request. The request body is never part of an error: it
// can hold a code, a credential or a token.
func (a *Agent) do(ctx context.Context, method, path string, auth bool, in any, want int, out any) error {
	var body io.Reader
	if in != nil {
		buf, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("client: encode %s %s: %w", method, path, err)
		}
		body = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if err != nil {
		return fmt.Errorf("client: %s %s: %w", method, path, err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+a.credential)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		// net/http's error names the URL only, which holds no secret.
		return fmt.Errorf("client: %s %s: %w", method, path, err)
	}
	defer func() {
		// Drained, so the connection is reused.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
	}()
	switch resp.StatusCode {
	case want:
		if out == nil {
			return nil
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
			return fmt.Errorf("client: decode %s %s: %w", method, path, err)
		}
		return nil
	case http.StatusUnauthorized:
		return fmt.Errorf("%s %s: %w", method, path, ErrUnauthorized)
	case http.StatusConflict:
		return &ConflictError{Detail: problemDetail(resp)}
	default:
		return fmt.Errorf("client: %s %s: %w", method, path, &StatusError{Code: resp.StatusCode, Detail: problemDetail(resp)})
	}
}

// problemDetail reads a problem+json answer's detail, or a short excerpt.
func problemDetail(resp *http.Response) string {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var p struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	if json.Unmarshal(raw, &p) == nil && (p.Detail != "" || p.Title != "") {
		if p.Detail == "" {
			return p.Title
		}
		return p.Detail
	}
	return strings.TrimSpace(string(raw))
}
