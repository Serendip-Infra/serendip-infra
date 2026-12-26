package resource

import (
	"net/netip"
	"strings"
	"time"
)

const (
	KindSite    Kind = "Site"
	KindCluster Kind = "Cluster"
	KindNode    Kind = "Node"
)

// SiteSpec describes a physical or logical location (resource-model.md:
// "a room, a cloud region, a colo") that groups Clusters by proximity.
type SiteSpec struct {
	Location string `json:"location,omitempty"`
}

type SiteStatus struct {
	Status
}

type Site = Resource[SiteSpec, SiteStatus]

// ClusterSpec references the Provider (core/resource/capability.go) that
// manages this cluster's compute capability -- by ID through the Provider
// Registry, never a hardcoded vendor name (constitution rule 1).
type ClusterSpec struct {
	ProviderID string `json:"providerId,omitempty"`
}

type ClusterStatus struct {
	Status
}

type Cluster = Resource[ClusterSpec, ClusterStatus]

// NodeRole is what a joined machine does in the cluster (spec 031 plan
// decision 2). Azure: an AKS system or user node pool.
type NodeRole string

const (
	// NodeRoleControlPlane runs the cluster's control plane and is a
	// member of its replicated datastore.
	NodeRoleControlPlane NodeRole = "controlPlane"
	// NodeRoleWorker runs workloads only.
	NodeRoleWorker NodeRole = "worker"
)

// Valid reports whether r is a known role.
func (r NodeRole) Valid() bool { return r == NodeRoleControlPlane || r == NodeRoleWorker }

// NodeSpec is what a Node should be. Every field is written by the
// server: the role and address by an executed join Approval (or a
// topology plan step), Schedulable by cordon and uncordon, Remove by an
// executed remove Approval. A client never writes a Node directly.
type NodeSpec struct {
	Role NodeRole `json:"role,omitempty"`
	// Address is the IP the cluster reaches the machine on, confirmed at
	// join.
	Address string `json:"address,omitempty"`
	// Schedulable is false while the Node is cordoned. Nil means true.
	Schedulable *bool `json:"schedulable,omitempty"`
	// Drain asks for every pod to be moved off (an executed drain
	// Approval).
	Drain bool `json:"drain,omitempty"`
	// Remove asks for the machine to leave the cluster (an executed
	// remove Approval).
	Remove bool `json:"remove,omitempty"`
}

// IsSchedulable reports whether new pods may land on the Node.
func (s NodeSpec) IsSchedulable() bool { return s.Schedulable == nil || *s.Schedulable }

// NodePhase is where a Node is between its invitation and its removal.
type NodePhase string

const (
	// NodeRequested: the agent redeemed an invitation and reported; the
	// join waits for its Approval.
	NodeRequested NodePhase = "Requested"
	// NodeRejected: the join was rejected or expired. Nothing was
	// installed, and the credential is revoked.
	NodeRejected NodePhase = "Rejected"
	NodeJoining  NodePhase = "Joining"
	NodeJoined   NodePhase = "Joined"
	NodeDraining NodePhase = "Draining"
	NodeRemoving NodePhase = "Removing"
	// NodeRemoved: the machine left; the record stays for history.
	NodeRemoved NodePhase = "Removed"
	// NodeFailed: a join or removal stopped; the conditions say where.
	NodeFailed NodePhase = "Failed"
)

// Valid reports whether p is a known phase.
func (p NodePhase) Valid() bool {
	switch p {
	case NodeRequested, NodeRejected, NodeJoining, NodeJoined, NodeDraining, NodeRemoving, NodeRemoved, NodeFailed:
		return true
	}
	return false
}

// Datastore kinds a control-plane member reports. The names are generic:
// "embedded" is the cluster's own single-file store, "replicated" the
// one control-plane members share.
const (
	DatastoreEmbedded   = "embedded"
	DatastoreReplicated = "replicated"
)

// What an agent reports about its machine and replicated storage.
const (
	ReplicatedStoragePrepared    = "prepared"
	ReplicatedStorageNotPrepared = "notPrepared"
)

// NodeReport is what the machine's agent reported about itself.
type NodeReport struct {
	// OS is the platform the machine runs, as Go names it ("linux").
	OS string `json:"os,omitempty"`
	// Distribution is the operating system's own name for itself, such
	// as "Ubuntu 24.04.5 LTS" (os-release's PRETTY_NAME); shown, never
	// checked.
	Distribution string `json:"distribution,omitempty"`
	Kernel       string `json:"kernel,omitempty"`
	Arch         string `json:"arch,omitempty"`
	// InitSystem is the machine's service manager, such as "systemd".
	InitSystem string `json:"initSystem,omitempty"`
	Hostname   string `json:"hostname,omitempty"`
	// Addresses are the machine's addresses with their prefix length
	// ("10.10.0.4/24"), so the planner can tell a subnet.
	Addresses     []string `json:"addresses,omitempty"`
	DNSServers    []string `json:"dnsServers,omitempty"`
	FreeDiskBytes int64    `json:"freeDiskBytes,omitempty"`
	// ClusterInstalled is true when the machine already runs a
	// Kubernetes install (only an adoption may proceed then).
	ClusterInstalled bool `json:"clusterInstalled,omitempty"`
	// ControlPlaneInstance is the instance ID of a Serendip control plane
	// running on this machine, if any: matching serendipd's own marks
	// the primary.
	ControlPlaneInstance string `json:"controlPlaneInstance,omitempty"`
	// ReachesPrimary is the agent's check that the primary's cluster API
	// answers from this machine, on each address it tried.
	ReachesPrimary map[string]bool `json:"reachesPrimary,omitempty"`
	// ReplicatedStorage is whether the machine is set up for the replicated
	// storage package, now and after a restart: ReplicatedStoragePrepared or
	// ReplicatedStorageNotPrepared. Empty from
	// an agent too old to say, or to prepare it.
	ReplicatedStorage string `json:"replicatedStorage,omitempty"`
	AgentVersion      string `json:"agentVersion,omitempty"`
}

// CompatibilityFinding is one compatibility check's result (spec 031 plan decision 9).
// Code is stable, for clients; Message is for people.
type CompatibilityFinding struct {
	Code     string `json:"code"`
	OK       bool   `json:"ok"`
	Blocking bool   `json:"blocking,omitempty"`
	Message  string `json:"message"`
}

// NodeRecommendation is the planner's suggested role, with its reasons.
// PlanID names a TopologyPlan when the recommendation is a plan rather
// than a plain join (the third node's HA plan).
type NodeRecommendation struct {
	Role    NodeRole `json:"role"`
	Reasons []string `json:"reasons,omitempty"`
	PlanID  string   `json:"planId,omitempty"`
	// Address is the address the machine would join on: the one its agent
	// found reaches the primary, on the primary's subnet when it has one.
	Address string `json:"address,omitempty"`
	// Adopt is a machine already in this cluster: its join installs
	// nothing, and its role is the one the cluster already gives it.
	Adopt bool `json:"adopt,omitempty"`
}

// NodeMembership is what the cluster shows about a control-plane member,
// read from the cluster's side (spec 031 plan Amendment 1): never from
// the joining machine's own say-so.
type NodeMembership struct {
	// Member is true when the cluster lists the Node as a member of its
	// replicated datastore.
	Member bool `json:"member,omitempty"`
	// ActivePeers and HasLeader are the member's own view, sent in its
	// agent's heartbeat.
	ActivePeers int  `json:"activePeers,omitempty"`
	HasLeader   bool `json:"hasLeader,omitempty"`
}

// NodeStatus is recorded by the server: the agent's reports, the
// cluster's view, and the Node's place in its lifecycle. The hardware
// fields are spec 001's and keep their names.
type NodeStatus struct {
	Status
	CPUCores              int    `json:"cpuCores,omitempty"`
	MemoryBytes           int64  `json:"memoryBytes,omitempty"`
	DiskType              string `json:"diskType,omitempty"` // e.g. "nvme", "ssd", "hdd" -- reported value, not a fixed enum
	DiskBytes             int64  `json:"diskBytes,omitempty"`
	NetworkMbps           int    `json:"networkMbps,omitempty"`
	VirtualizationSupport bool   `json:"virtualizationSupport,omitempty"`

	Phase NodePhase `json:"phase,omitempty"`
	// Primary marks the machine that runs Serendip's control plane.
	Primary        bool                   `json:"primary,omitempty"`
	Report         *NodeReport            `json:"report,omitempty"`
	Compatibility  []CompatibilityFinding `json:"compatibility,omitempty"`
	Recommendation *NodeRecommendation    `json:"recommendation,omitempty"`
	// InvitationID is the JoinInvitation the machine redeemed.
	InvitationID string `json:"invitationId,omitempty"`
	// PlanID is the TopologyPlan joining or promoting the machine now:
	// the plan's runner, not the join flow, takes it through Joining.
	PlanID string `json:"planId,omitempty"`
	// ClusterName and ClusterUID are the cluster's own Node object.
	ClusterName string `json:"clusterName,omitempty"`
	ClusterUID  string `json:"clusterUid,omitempty"`
	// Ready is the cluster's Ready condition: True, False or Unknown.
	Ready string `json:"ready,omitempty"`
	// Datastore is DatastoreEmbedded or DatastoreReplicated, for a
	// control-plane member.
	Datastore      string          `json:"datastore,omitempty"`
	Membership     *NodeMembership `json:"membership,omitempty"`
	ClusterVersion string          `json:"clusterVersion,omitempty"`
	LastHeartbeat  time.Time       `json:"lastHeartbeat,omitzero"`
	AgentVersion   string          `json:"agentVersion,omitempty"`
	// AgentTLSSince is when the machine's agent first reached the agent
	// channel over TLS (spec 034 plan decision 9): its redemption, or the
	// first heartbeat after an agent that joined before spec 034 moved.
	// Zero while it speaks plain HTTP. The channel refuses plain HTTP for
	// good once every Node with a live credential has it.
	AgentTLSSince time.Time `json:"agentTlsSince,omitzero"`
}

type Node = Resource[NodeSpec, NodeStatus]

// Node condition types.
const (
	// NodeConditionHealthy: the agent's heartbeat is recent and the
	// cluster reports the Node Ready.
	NodeConditionHealthy = "Healthy"
	// NodeConditionAgentConnected: the agent sent a heartbeat recently.
	NodeConditionAgentConnected = "AgentConnected"
	// NodeConditionSettingsDrift: the machine's cluster settings differ
	// from the cluster's.
	NodeConditionSettingsDrift = "SettingsDrift"
	// NodeConditionBundledIngress (the primary only): True while the
	// cluster's bundled ingress controller, which Serendip doesn't use,
	// is present; its message names the plan that removes it (spec 037).
	NodeConditionBundledIngress = "BundledIngress"
	// NodeConditionDrained: every pod that can leave has left (an executed
	// drain Approval); False names the pods that wouldn't.
	NodeConditionDrained = "Drained"
	// NodeConditionSchedulable: whether the cluster lets new pods land on
	// the machine, as the Node reconciler last set it (cordon, uncordon).
	NodeConditionSchedulable = "Schedulable"
	// NodeConditionJoined: where the machine's join is. False while it
	// runs (reason InProgress) or once it stopped (JoinFailed), True once
	// the cluster shows the machine as asked.
	NodeConditionJoined = "Joined"
	// NodeConditionRemoved: where the machine's removal is. False while
	// it runs (InProgress) or once it was refused or stopped, True once
	// the machine left the cluster.
	NodeConditionRemoved = "Removed"
)

// ValidateNodeSpec checks a Node's spec as the server writes it.
func ValidateNodeSpec(s NodeSpec) error {
	if s.Role != "" && !s.Role.Valid() {
		return invalid("role: controlPlane or worker")
	}
	if s.Address != "" && !hostAddress(s.Address) {
		return invalid("address: an IP address a machine can be reached on")
	}
	if s.Remove && s.Role == "" {
		return invalid("remove: a Node that never joined is rejected, not removed")
	}
	return nil
}

// Bounds on what an agent reports about its machine.
const (
	maxReportText      = 256
	maxReportAddresses = 32
	maxReportDNS       = 16
)

// ValidateNodeReport checks what an agent reports about its machine
// before it's stored: bounded text and counts, addresses with their
// prefix length ("10.10.0.4/24"), DNS servers and reachesPrimary keys as
// bare addresses, none with a zone.
func ValidateNodeReport(r NodeReport) error {
	for _, f := range [...]struct{ name, v string }{{"os", r.OS}, {"distribution", r.Distribution}, {"kernel", r.Kernel}, {"arch", r.Arch}, {"initSystem", r.InitSystem},
		{"hostname", r.Hostname}, {"controlPlaneInstance", r.ControlPlaneInstance}, {"agentVersion", r.AgentVersion}} {
		if !validText(f.v, maxReportText) || strings.ContainsAny(f.v, "\n\t") {
			return invalid("report.%s: at most %d characters, one line", f.name, maxReportText)
		}
	}
	if r.ReplicatedStorage != "" && r.ReplicatedStorage != ReplicatedStoragePrepared && r.ReplicatedStorage != ReplicatedStorageNotPrepared {
		return invalid("report.replicatedStorage: prepared or notPrepared")
	}
	if r.FreeDiskBytes < 0 {
		return invalid("report.freeDiskBytes: not negative")
	}
	if len(r.Addresses) > maxReportAddresses {
		return invalid("report.addresses: at most %d", maxReportAddresses)
	}
	for _, a := range r.Addresses {
		if p, err := netip.ParsePrefix(a); err != nil || p.Addr().Zone() != "" {
			return invalid("report.addresses: %q isn't an address with its prefix length", a)
		}
	}
	if len(r.DNSServers) > maxReportDNS {
		return invalid("report.dnsServers: at most %d", maxReportDNS)
	}
	for _, a := range r.DNSServers {
		if ad, err := netip.ParseAddr(a); err != nil || ad.Zone() != "" {
			return invalid("report.dnsServers: %q isn't an address", a)
		}
	}
	if len(r.ReachesPrimary) > maxReportAddresses {
		return invalid("report.reachesPrimary: at most %d", maxReportAddresses)
	}
	for a := range r.ReachesPrimary {
		if ad, err := netip.ParseAddr(a); err != nil || ad.Zone() != "" {
			return invalid("report.reachesPrimary: %q isn't a bare address", a)
		}
	}
	return nil
}

// NodeHardware is what an agent measured of its machine: the hardware
// fields of NodeStatus, as the agent sends them.
type NodeHardware struct {
	CPUCores              int    `json:"cpuCores,omitempty"`
	MemoryBytes           int64  `json:"memoryBytes,omitempty"`
	DiskType              string `json:"diskType,omitempty"`
	DiskBytes             int64  `json:"diskBytes,omitempty"`
	NetworkMbps           int    `json:"networkMbps,omitempty"`
	VirtualizationSupport bool   `json:"virtualizationSupport,omitempty"`
}

// Bounds on reported hardware: far above any machine Serendip runs on.
const (
	maxReportCores    = 4096
	maxReportMbps     = 1_000_000
	maxReportDiskType = 32
)

// ValidateNodeHardware checks what an agent measured before it's stored:
// no negative or absurd counts, a short one-line disk type.
func ValidateNodeHardware(h NodeHardware) error {
	if h.CPUCores < 0 || h.CPUCores > maxReportCores {
		return invalid("hardware.cpuCores: 0 to %d", maxReportCores)
	}
	if h.MemoryBytes < 0 || h.DiskBytes < 0 {
		return invalid("hardware.memoryBytes and diskBytes: not negative")
	}
	if h.NetworkMbps < 0 || h.NetworkMbps > maxReportMbps {
		return invalid("hardware.networkMbps: 0 to %d", maxReportMbps)
	}
	if !validText(h.DiskType, maxReportDiskType) || strings.ContainsAny(h.DiskType, "\n\t") {
		return invalid("hardware.diskType: at most %d characters, one line", maxReportDiskType)
	}
	return nil
}

// ApplyTo copies the hardware into a Node's status.
func (h NodeHardware) ApplyTo(st *NodeStatus) {
	st.CPUCores, st.MemoryBytes, st.DiskType = h.CPUCores, h.MemoryBytes, h.DiskType
	st.DiskBytes, st.NetworkMbps, st.VirtualizationSupport = h.DiskBytes, h.NetworkMbps, h.VirtualizationSupport
}

// ValidNodeName reports whether name can name a Node an agent enrols:
// the cluster's own node-name rule, so it reads the same in the cluster,
// the console and an audit actor (node:<name>).
func ValidNodeName(name string) bool { return validNodeName(name) }

// ValidateNode checks a Node's envelope: it belongs to the platform.
func ValidateNode(m Metadata, s NodeSpec) error {
	if len(m.OwnerRefs) != 0 {
		return invalid("metadata.ownerRefs: a Node belongs to the platform (no owner)")
	}
	return ValidateNodeSpec(s)
}
