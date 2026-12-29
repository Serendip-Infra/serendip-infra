// Wire types for the parts of the Serendip API the console uses. They
// mirror core/resource (Go) exactly; the console never invents fields.

export type ConditionStatus = "True" | "False" | "Unknown";

export interface Condition {
  type: string;
  status: ConditionStatus;
  reason?: string;
  message?: string;
  lastTransitionTime: string;
}

export interface OwnerRef {
  kind: string;
  id: string;
}

export interface Relationship {
  type: string;
  targetKind: string;
  targetId: string;
}

export interface Metadata {
  id: string;
  name: string;
  kind: string;
  labels?: Record<string, string>;
  ownerRefs?: OwnerRef[];
  relationships?: Relationship[];
  createdAt: string;
  updatedAt: string;
  resourceVersion: number;
}

export interface Resource<Spec, Status> {
  metadata: Metadata;
  spec: Spec;
  status: Status;
}

export interface BaseStatus {
  conditions?: Condition[];
}

/** Which template a resource was made from (spec 027): set by the server only. */
export interface TemplateOrigin {
  template: string;
  templateName: string;
  version: string;
  versionId: string;
  by: string;
  at: string;
  parameters?: Record<string, unknown>;
}

export interface ApplicationSpec {
  createdFrom?: TemplateOrigin;
}
export type Application = Resource<ApplicationSpec, BaseStatus>;

export interface ComponentPort {
  name: string;
  /** 0, for one port of an app built from source: the port its image says it listens on. */
  port: number;
  expose?: boolean;
}

/** One call to another Component's port; env receives its address (spec 020). */
export interface ComponentDependency {
  component: string;
  port: string;
  env: string;
}

/** Where a Component's image is built from (spec 022). */
export interface ComponentSource {
  repository: string;
  /** Defaults to main. */
  branch?: string;
  /** The build context in the repository; defaults to ".". */
  path?: string;
  /** Relative to path; defaults to Dockerfile. */
  dockerfile?: string;
  /** A plain website (spec 035 item 58): path's files are served as they are, opening with this page. Instead of dockerfile. */
  homePage?: string;
  /** The ID of a Secret holding the repository's credential. */
  credentialSecret?: string;
  autoBuild?: boolean;
}

export interface ComponentSpec {
  /** Empty when the Component is built from source. */
  image: string;
  source?: ComponentSource;
  ports?: ComponentPort[];
  env?: Record<string, string>;
  /** Variables set from Secrets' values (spec 026): names only, never a value. */
  secretEnv?: ComponentSecretEnv[];
  /** Secrets' keys mounted as files (spec 036): names only, never a value. */
  secretFiles?: SecretFiles;
  /** Storage its files are kept in (spec 032): each Environment gets its own Volume. */
  volumes?: ComponentVolume[];
  dependencies?: ComponentDependency[];
  createdFrom?: TemplateOrigin;
}

/** Where a volume's data is kept: on one node, or 2 copies on different nodes (the replicatedstorage package). */
export type VolumeStorage = "local" | "replicated";

/** Storage a Component keeps its files in (spec 032, core/resource ComponentVolume). */
export interface ComponentVolume {
  name: string;
  mountPath: string;
  sizeBytes: number;
  /** Absent: local. */
  storage?: VolumeStorage;
}

/** One Environment's own size or storage for a declared volume. */
export interface VolumeOverride {
  name: string;
  sizeBytes?: number;
  storage?: VolumeStorage;
}

/** One key of a Secret's value mounted as a file (spec 036, core/resource SecretFile). */
export interface SecretFile {
  /** The file's name in the mount directory. */
  name: string;
  /** The Secret's ID. */
  secret: string;
  key: string;
}

/**
 * Secret files and their directory (core/resource SecretFiles). On a
 * Component they apply in every Environment; a Deployment's overrides
 * replace or add files by name and may move the directory.
 */
export interface SecretFiles {
  /** Absolute; empty means the default (or, in overrides, the Component's). */
  mountPath?: string;
  files?: SecretFile[];
}

/** One variable set from one key of a Secret's value (spec 026). */
export interface ComponentSecretEnv {
  env: string;
  /** The Secret's ID. */
  secret: string;
  key: string;
}

export interface ComponentEndpoint {
  name: string;
  url: string;
}

export interface ComponentStatus extends BaseStatus {
  endpoints?: ComponentEndpoint[];
  /** The built image a source Component runs, once a build has succeeded. */
  image?: string;
  /** The port that image says it listens on; absent when it doesn't say. */
  imagePort?: number;
}

export type Component = Resource<ComponentSpec, ComponentStatus>;

// --- Nodes (spec 031): core/resource/infra.go, joininvitation.go, topologyplan.go ---

export type NodeRole = "controlPlane" | "worker";
export type NodePhase = "Requested" | "Rejected" | "Joining" | "Joined" | "Draining" | "Removing" | "Removed" | "Failed";

/** Written by the server only: an executed approval, cordon or uncordon. */
export interface NodeSpec {
  role?: NodeRole;
  address?: string;
  /** False while cordoned; absent means true. */
  schedulable?: boolean;
  drain?: boolean;
  remove?: boolean;
}
export interface NodeReport {
  /** The platform, as Go names it ("linux"). */
  os?: string;
  /** The operating system's own name, such as "Ubuntu 24.04.5 LTS". */
  distribution?: string;
  kernel?: string;
  arch?: string;
  initSystem?: string;
  hostname?: string;
  addresses?: string[];
  dnsServers?: string[];
  freeDiskBytes?: number;
  clusterInstalled?: boolean;
  controlPlaneInstance?: string;
  reachesPrimary?: Record<string, boolean>;
  /** Set up for the replicated storage package; absent from an older agent. */
  replicatedStorage?: "prepared" | "notPrepared";
  agentVersion?: string;
}
export interface CompatibilityFinding {
  code: string;
  ok: boolean;
  blocking?: boolean;
  message: string;
}
export interface NodeRecommendation {
  role: NodeRole;
  reasons?: string[];
  /** A TopologyPlan to approve instead of a plain join. */
  planId?: string;
  address?: string;
  /** The machine is already in the cluster: the join adopts it in its role. */
  adopt?: boolean;
}
export interface NodeStatus extends BaseStatus {
  cpuCores?: number;
  memoryBytes?: number;
  diskType?: string;
  diskBytes?: number;
  networkMbps?: number;
  virtualizationSupport?: boolean;
  phase?: NodePhase;
  primary?: boolean;
  report?: NodeReport;
  compatibility?: CompatibilityFinding[];
  recommendation?: NodeRecommendation;
  invitationId?: string;
  planId?: string;
  clusterName?: string;
  clusterUid?: string;
  ready?: string;
  datastore?: string;
  membership?: { member?: boolean; activePeers?: number; hasLeader?: boolean };
  clusterVersion?: string;
  lastHeartbeat?: string;
  agentVersion?: string;
  /** Spec 034: when the agent first reached the agent channel over TLS; absent while it speaks plain HTTP. */
  agentTlsSince?: string;
}
export type NodeResource = Resource<NodeSpec, NodeStatus>;

export type InvitationPhase = "Active" | "Used" | "Expired" | "Revoked";
export interface JoinInvitationSpec {
  expiresAt: string;
  role?: NodeRole;
  note?: string;
}
export interface JoinInvitationStatus extends BaseStatus {
  phase: InvitationPhase;
  usedBy?: string;
  usedAt?: string;
}
export type JoinInvitation = Resource<JoinInvitationSpec, JoinInvitationStatus>;
/** POST /v1/joininvitations: the only answer that carries the code. */
export interface InvitationCreated {
  invitation: JoinInvitation;
  code: string;
  command?: string;
  commandNote?: string;
}

export type PlanAction = "snapshotObjects" | "backupDatastore" | "convertDatastore" | "compareObjects" | "refreshWatchers" | "joinControlPlane" | "promote" | "demote" | "remove" | "finalCheck" | "claimDefinitions" | "disableBundledIngress" | "prepareReplicatedStorage";
export type PlanPhase = "Proposed" | "Approved" | "Running" | "Succeeded" | "Failed" | "Superseded";
export interface PlanStep {
  n: number;
  action: PlanAction;
  nodeId?: string;
  why: string;
  risk?: string;
  check: string;
}
export interface TopologyPlanSpec {
  goal: "ha" | "oddMembers" | "removeBundledIngress" | "prepareReplicatedStorage";
  steps: PlanStep[];
  inventoryVersion: string;
}
export interface StepResult {
  n: number;
  phase: "Running" | "Succeeded" | "Failed";
  startedAt?: string;
  finishedAt?: string;
  message?: string;
}
export interface TopologyPlanStatus extends BaseStatus {
  phase: PlanPhase;
  current?: number;
  steps?: StepResult[];
  clusterState?: string;
  backup?: string;
}
export type TopologyPlan = Resource<TopologyPlanSpec, TopologyPlanStatus>;

export type AvailabilityLayerName = "clusterControlPlane" | "serendipControlPlane" | "platformServices" | "workloads" | "storage";
export interface LayerAvailability {
  layer: AvailabilityLayerName | string;
  level: AvailabilityLevel;
  faultTolerance: number;
  summary: string;
  details?: string[];
}
/** GET /v1/availability */
export interface AvailabilityAnswer {
  layers: LayerAvailability[];
  environment: AvailabilityLevel;
  reason?: string;
  /** Layers that couldn't be read. */
  unknown?: string[];
  /** How Serendip's own backups are doing (spec 038); absent on a server without them. */
  platformBackup?: PlatformBackupHealth;
}
/** Status True: good and on time; False: needs a person; Unknown: never backed up. */
export interface PlatformBackupHealth {
  status: ConditionStatus;
  reason: string;
  message: string;
  lastGood?: string;
  nextRun?: string;
}

/** GET /v1/readiness: capability name to its readiness. */
export interface CapabilityReadiness {
  ready: boolean;
  reason: string;
  message?: string;
  since: string;
}
export type Readiness = Record<string, CapabilityReadiness>;

/** GET /v1/session */
export interface SessionInfo {
  actor: string;
  method: "session" | "bearer";
  subject?: string;
  expiresAt?: string;
  idleExpiresAt?: string;
  /** What the sign-in page links to, for everyone (spec 040). */
  privacyUrl?: string;
  termsUrl?: string;
}

/** RFC 7807 problem+json, as api/problem.go writes it. */
export interface Problem {
  /** A name for the kind of problem, where a client acts on it. */
  type?: string;
  title: string;
  status: number;
  detail?: string;
  instance?: string;
  /** Every problem found, each naming its field (spec 027). */
  errors?: FieldError[];
}

export interface FieldError {
  field: string;
  detail: string;
}

// Authorization (spec 017): Azure-style roles at scopes.

/** "/" (the zero value: no kind, no id) or one resource. */
export interface Scope {
  kind?: string;
  id?: string;
}

export interface Permission {
  actions?: string[];
  notActions?: string[];
  dataActions?: string[];
  notDataActions?: string[];
}

export interface RoleDefinitionSpec {
  roleName: string;
  description?: string;
  permissions: Permission[];
  assignableScopes?: Scope[];
}

/**
 * GET /v1/authorization/roleDefinitions: built-ins are marked, and the
 * server says which roles an agent may hold (spec 018).
 */
export type RoleDefinition = Resource<RoleDefinitionSpec, BaseStatus> & { builtIn: boolean; assignableToAgents?: boolean; assignableToWorkloads?: boolean; assignableToPeople?: boolean; wholePlatformOnly?: boolean };

/** "workload" is a Deployment's own identity (spec 036); "node" a joined machine (spec 031). */
export type PrincipalType = "person" | "group" | "apiKey" | "agent" | "workload" | "node";

export interface PrincipalRef {
  type: PrincipalType;
  id: string;
  /** The person accountable for an agent; required for, and only on, an agent. */
  sponsor?: PrincipalRef;
}

export interface RoleAssignmentSpec {
  principal: PrincipalRef;
  roleDefinitionId: string;
  scope: Scope;
  description?: string;
}

/** Listed at a scope, an assignment made higher up is marked inherited. */
export type RoleAssignment = Resource<RoleAssignmentSpec, BaseStatus> & { inherited?: boolean };

/** GET /v1/authorization/permissions?scope= */
export interface PermissionsView {
  scope: string;
  permissions: Permission[];
}

/** GET /v1/authorization/principals */
export interface KnownPrincipal {
  type: PrincipalType;
  id: string;
  /** A workload's is "<component> in <environment>". */
  displayName?: string;
  groups?: string[];
  firstSeen: string;
  lastSeen: string;
  /** A workload's Deployment (spec 036). */
  deployment?: string;
  /** A person Serendip refuses (spec 040). */
  blocked?: boolean;
}

/** Where a directory answer came from: the identity provider now, or sign-ins. */
export type DirectorySource = "live" | "signedIn";

/** One person or group that can be granted a role. */
export interface DirectoryItem {
  type: PrincipalType;
  id: string;
  displayName?: string;
}

/** GET /v1/authorization/directory?type=&q= */
export interface DirectoryView {
  source: DirectorySource;
  truncated: boolean;
  items: DirectoryItem[];
}

/** GET /v1/authorization/principals/person/{id}/groups. A role names a group by its id. */
export interface GroupsView {
  source: DirectorySource;
  groups: Array<{ id: string; name: string }>;
}

// Approvals (spec 019): the record of every destructive action.

export type ApprovalPhase = "Pending" | "Approved" | "Rejected" | "Expired" | "Executed" | "Failed";

export type ApprovalVerb = "delete" | "join" | "drain" | "remove" | "apply" | "restore";

export interface ApprovalAction {
  verb: ApprovalVerb;
  target: Scope;
  cascade?: boolean;
  /** A join's: the role and the address the cluster reaches the machine on. */
  role?: NodeRole;
  address?: string;
  /** A remove's: the local volumes whose data the requester accepts losing. */
  acknowledgeVolumes?: string[];
  /** A restore's: the backup whose files replace the volume's. */
  recoveryPoint?: string;
}

/** A node verb's or plan apply's effect, as of the request (spec 031). */
export interface ApprovalPreview {
  consequence?: string;
  controlPlaneMembers?: number;
  faultTolerance?: number;
  pods?: string[];
  volumes?: string[];
  /** The apps' volumes whose data is only on the Node (spec 032). One the caller may not read has only its volume. */
  appVolumes?: ApprovalVolume[];
  /** The backup a restore uses, and what it does to the volume (spec 032). */
  restore?: {
    recoveryPoint: { id: string; name?: string };
    takenAt?: string;
    sizeBytes?: number;
    files?: number;
    consistent?: boolean;
    otherVolume?: boolean;
    restartsApp?: boolean;
    lastBackup?: string;
  };
  steps?: number;
  unknown?: string[];
}

/** An app's volume a drain or remove affects: volume is the cluster's name for its storage. */
export interface ApprovalVolume {
  id?: string;
  volume: string;
  name?: string;
  component?: { id: string; name?: string };
  environment?: { id: string; name?: string };
  lastBackup?: string;
}

export interface ApprovalSpec {
  action: ApprovalAction;
  reason?: string;
}

/** Who asked or decided: the audit actor, and the principal behind it when there is one. */
export interface ApprovalActor {
  actor: string;
  principal?: PrincipalRef;
  subject?: string;
  sponsor?: string;
}

/** One resource the action removes. Its last spec never leaves the server. */
export interface ApprovalRef {
  kind: string;
  id: string;
  name?: string;
  cleanedUp?: boolean;
}

export interface ApprovalDecision {
  byPolicy?: boolean;
  by?: ApprovalActor;
  at: string;
  comment?: string;
  evidence?: string;
}

export interface ApprovalStatus extends BaseStatus {
  phase: ApprovalPhase;
  requestedBy: ApprovalActor;
  requestedAt: string;
  expiresAt?: string;
  requestDecision?: string;
  targetName?: string;
  targetVersion?: number;
  ownerChain?: Scope[];
  blastRadius?: ApprovalRef[];
  preview?: ApprovalPreview;
  decision?: ApprovalDecision;
  executedAt?: string;
  settled?: boolean;
}

export type Approval = Resource<ApprovalSpec, ApprovalStatus>;

/** GET /v1/graph/{kind}/{id}/children: core/graph.ResourceRef has no JSON tags. */
export interface GraphRef {
  Kind: string;
  ID: string;
}

export type SecretSpec = { path: string };

/** Who wrote a Secret's current value (core/resource ValueWriter). "workload" without a principal is inferred. */
export interface ValueWriter {
  type: "serendip" | "workload";
  principalId?: string;
}

export interface SecretStatus extends BaseStatus {
  /** When a value was last written or noticed. */
  lastSyncedAt?: string;
  /** Where the secrets store keeps the value, for an application reading it itself (spec 036): a location, never a value. */
  providerPath?: string;
  valueVersion?: number;
  lastWrittenBy?: ValueWriter;
}

export type Secret = Resource<SecretSpec, SecretStatus>;

/** GET/PUT /v1/secrets/settings (spec 036): a singleton at "/", Owner-only writes. */
export type SecretsSettings = Resource<{ workloadAudit: boolean }, BaseStatus>;

/** One audited access to a Secret's value (core/reconcile SecretAccessEntry): never a value. */
export interface SecretAccessEntry {
  time: string;
  operation: "read" | "write" | "delete" | "other";
  outcome: "allowed" | "denied" | "failed";
  /** deployment is named only to a caller who may read it. */
  by: { type: "serendip" | "workload" | "other"; principalId?: string; deployment?: string };
}

/** GET /v1/secrets/{id}/accesslog: a page, newest first, and whether the audit records now. */
export interface SecretAccessPage {
  entries: SecretAccessEntry[] | null;
  next?: string;
  truncated?: boolean;
  audit: { state: "on" | "off" | "unknown"; since?: string };
}

// Environments and deployments (spec 020): a Project is the subscription
// and an Environment the resource group a Component is deployed into.

export interface PromotionPath {
  from: string;
  to: string[];
}

export interface Pipeline {
  paths?: PromotionPath[];
}

export type Project = Resource<{ pipeline?: Pipeline }, BaseStatus>;

export type AvailabilityLevel = "single-instance" | "ha";
export type Environment = Resource<{ capabilityOverrides?: Record<string, string>; /** Real users depend on it: a person says so. */ production?: boolean; /** People may open a terminal in what runs here. */ terminals?: boolean }, BaseStatus & { availability?: AvailabilityLevel }>;

/** What differs in one Environment for the same release. */
export interface DeploymentOverrides {
  env?: Record<string, string>;
  /** Sets or replaces the Component's secret variables in this Environment. */
  secretEnv?: ComponentSecretEnv[];
  /** Replaces or adds the Component's secret files by name, and may move their directory (spec 036). */
  secretFiles?: SecretFiles;
  /** Other sizes for the Component's volumes in this Environment (spec 032). */
  volumes?: VolumeOverride[];
  config?: Record<string, unknown>;
  traits?: Record<string, Record<string, unknown>>;
}

/** A Deployment's identity setting (spec 036). Azure: a system-assigned managed identity. */
export type IdentityType = "None" | "SystemAssigned";

export interface DeploymentSpec {
  component: string;
  /** Empty means the Component's latest release. */
  release?: string;
  overrides?: DeploymentOverrides;
  /** Absent or None: no identity. */
  identity?: { type: IdentityType };
}

export interface DeploymentStatus extends BaseStatus {
  release?: string;
  /** Asked for, and not run here yet. */
  rollingOut?: string;
  endpoints?: ComponentEndpoint[];
  /** Releases it ran before, newest first: what it may roll back to. */
  history?: string[];
  /** The version of the secret variables last delivered: metadata only. */
  secretEnvVersion?: string;
  /** The identity Serendip made (spec 036). The principal ID stays until a turned-off identity is cleaned up. */
  identity?: { principalId?: string; platformIdentity?: string; accessVersion?: string };
  /** When a value of a Secret the files name last changed. */
  secretFiles?: { valueChangedAt?: string };
}

/** GET /v1/secrets/status (spec 026): never names a value. */
export interface SecretsStatus {
  ready: boolean;
  encryptionAtRest: "on" | "off" | "unknown";
  reason: string;
  message: string;
  /** Pods without a workload identity can't connect to the secrets store at all (spec 036). */
  podAccessRestricted?: boolean;
}

export type Deployment = Resource<DeploymentSpec, DeploymentStatus>;

// Volumes and their backups (spec 032): core/resource storage.go,
// backup.go, backuppolicy.go, recoverypoint.go and restore.go.

export interface VolumeSpec {
  sizeBytes: number;
  /** The three are the server's, together; absent on a Volume made on its own (spec 007). */
  component?: string;
  environment?: string;
  name?: string;
  /** Absent: local. */
  storage?: VolumeStorage;
}

export type RestorePhase = "Queued" | "Filling" | "Starting" | "Succeeded" | "Failed";

/** The last restore into a Volume. Until switchedAt the Volume has the data it had. */
export interface VolumeRestore {
  id: string;
  recoveryPoint: string;
  approval?: string;
  requestedBy?: ApprovalActor;
  requestedAt: string;
  phase: RestorePhase;
  startedAt?: string;
  switchedAt?: string;
  appReadyAt?: string;
  finishedAt?: string;
  settled?: boolean;
}

export interface VolumeStatus extends BaseStatus {
  claim?: string;
  /** The Deployment using it; absent means unattached. */
  attachedTo?: string;
  nodes?: string[];
  /** How many machines hold the data. Never about backups. */
  protection?: { copies: number; wanted?: number };
  /** false: files can grow past the size. */
  sizeEnforced?: boolean;
  expandable?: boolean;
  usage?: { bytes: number; measuredAt: string };
  lastBackup?: string;
  restore?: VolumeRestore;
}
export type Volume = Resource<VolumeSpec, VolumeStatus>;

export interface BackupVaultSpec {
  endpoint: string;
  bucket: string;
  prefix?: string;
  region?: string;
  caCertificate?: string;
  /** IDs of Secrets, never values. */
  accessKeySecretId: string;
  secretKeySecretId: string;
  encryptionKeySecretId?: string;
}
export interface BackupVaultStatus extends BaseStatus {
  lastVerified?: string;
  /** No backup starts until a person shows they saved the key. */
  keyConfirmed: boolean;
  keyConfirmation?: { at: string; by: string };
  /** The last search of the vault; only for who may search. */
  search?: VaultSearch;
}
export interface VaultSearch {
  project?: string;
  requestedAt: string;
  phase: "Queued" | "Running" | "Succeeded" | "Failed";
  finishedAt?: string;
  reason?: string;
  message?: string;
  found?: FoundVolume[];
  skipped?: number;
  settled?: boolean;
}
export interface FoundVolume {
  /** The ID its backups are under in the vault. */
  volume: string;
  source?: BackupSource;
  backups: number;
  /** How many of them this Serendip has a record of. */
  recorded: number;
  oldest?: string;
  newest?: string;
  reason?: string;
  message?: string;
}
/** Where a backup came from, by the names things had then. */
export interface BackupSource {
  project?: string;
  application?: string;
  component?: string;
  environment?: string;
  volume?: string;
  mountPath?: string;
  volumeSizeBytes?: number;
}
export type BackupVault = Resource<BackupVaultSpec, BackupVaultStatus>;

/** POST /v1/backupvaults/{id}/key: the only answer that holds the key. */
export interface BackupKeyCreated {
  vault: BackupVault;
  key: string;
}

export type BackupConsistency = "stop" | "live";

export interface BackupSchedule {
  frequency: "daily" | "weekly";
  weekday?: string;
  /** Local time, "02:30". */
  at: string;
  timeZone: string;
}
export interface BackupPolicySpec {
  vault: string;
  schedule: BackupSchedule;
  keep: number;
  consistency: BackupConsistency;
  /** Absent: true. */
  enabled?: boolean;
}
export interface BackupPolicyStatus extends BaseStatus {
  savedBy?: ApprovalActor;
  lastDue?: string;
  missedAt?: string;
  nextRun?: string;
}
export type BackupPolicy = Resource<BackupPolicySpec, BackupPolicyStatus>;

export interface RecoveryPointSpec {
  volume: string;
  vault: string;
  consistency: BackupConsistency;
  component?: string;
  environment?: string;
  volumeName?: string;
  /** The policy that made it; absent for one a person asked for. */
  policy?: string;
}
export interface RecoveryPointStatus extends BaseStatus {
  phase?: "Queued" | "Stopping" | "Running" | "Succeeded" | "Failed";
  startedAt?: string;
  finishedAt?: string;
  sizeBytes?: number;
  files?: number;
  addedBytes?: number;
  consistent?: boolean;
  /** The app's outage, for a backup that stopped it. */
  stoppedAt?: string;
  startedAgainAt?: string;
  stopApproval?: string;
  requestedBy?: ApprovalActor;
  source?: BackupSource;
  /** When a search found it in its vault; absent for one made here. */
  foundAt?: string;
}
export type RecoveryPoint = Resource<RecoveryPointSpec, RecoveryPointStatus>;

/** GET /v1/deployments/{id}/runtime */
export interface RuntimeObject {
  kind: string;
  name: string;
  /** Healthy, Progressing, Degraded, Suspended or Unknown. */
  health: string;
  message?: string;
}

/** GET /v1/deployments/{id}/events */
export interface RuntimeEvent {
  time: string;
  type: string;
  reason: string;
  message: string;
  objectKind: string;
  objectName: string;
  count?: number;
}

/** GET /v1/deployments/{id}/logs, and each line of ?follow=true. */
export interface LogLine {
  time: string;
  instance: string;
  line: string;
}

/** How a followed log stream ended on its own. */
export type LogEnd = "idle" | "maxDuration" | "ended" | "error";

/** A JSON Schema, as the platform publishes it. Only what the console reads is typed. */
export interface JSONSchema {
  $ref?: string;
  $defs?: Record<string, JSONSchema>;
  definitions?: Record<string, JSONSchema>;
  type?: string | string[];
  title?: string;
  description?: string;
  properties?: Record<string, JSONSchema>;
  required?: string[];
  enum?: unknown[];
  default?: unknown;
  minimum?: number;
  maximum?: number;
  minLength?: number;
  maxLength?: number;
  pattern?: string;
  items?: JSONSchema;
  examples?: unknown[];
  /** "Secret" marks a template parameter as a Secret's ID (spec 027). */
  "x-serendip-ref"?: string;
}

/** GET /v1/components/{id}/schemas */
export interface ConfigSchemas {
  environment?: JSONSchema;
  traits?: Record<string, JSONSchema>;
}

/** GET /v1/components/{id}/dependencies */
export interface ComponentLink {
  from: string;
  to: string;
  port: string;
  env: string;
}

export interface DependenciesView {
  calls: ComponentLink[];
  calledBy: ComponentLink[];
}

/** GET /v1/applications/{id}/topology: declared, not live traffic. */
export interface TopologyView {
  components: Array<{ id: string; name: string; ports: ComponentPort[] }>;
  dependencies: ComponentLink[];
}

/** GET /v1/platform */
export interface PlatformComponent {
  name: string;
  description?: string;
  parameters?: JSONSchema;
  environment?: JSONSchema;
  allowedTraits?: string[];
}

export interface PlatformView {
  runtimes: Array<{ name: string; ready: boolean; message?: string }>;
  componentTypes: PlatformComponent[];
  traits: PlatformComponent[];
}

/** GET /v1/packages */
export interface Package {
  provider: string;
  capability: string;
  description: string;
  available: boolean;
  /** Its measured cost; null until it's measured (spec 022). */
  requirements?: Requirements | null;
  /** What removing it loses, said before the request. */
  removal?: string;
  installable?: boolean;
  notInstallable?: string;
  /** An installed package's current disk use (spec 023), or why it couldn't be read. */
  usage?: DiskUsage;
  usageError?: string;
  /** What a storage package can hold (spec 032), installed or not, or why it couldn't be read. */
  storage?: StorageSpace;
  storageError?: string;
  /** What uses it now, for a package whose removal waits for them (spec 036); [] when nothing does. */
  users?: PackageUser[];
  /** For a package that takes settings, those in effect. PUT /v1/packages/{name} changes them. */
  settings?: Record<string, unknown>;
}

/** What a storage package can hold, always after replication (core/reconcile StorageSpace). */
export interface StorageSpace {
  copies: number;
  usableBytes: number;
  freeBytes: number;
  largestVolumeBytes: number;
  /** The package isn't installed: this is what it would get. */
  estimate?: boolean;
  /** What about the nodes is below the recommended hardware. */
  warnings?: string[];
  readAt: string;
}

/** One user of a package (core/reconcile PackageUser). */
export interface PackageUser {
  kind: string;
  id: string;
  name: string;
}

/** How much of its volumes an installed package uses now (core/reconcile.DiskUsage). capacityMiB 0: not known. */
export interface DiskUsage {
  usedMiB: number;
  capacityMiB: number;
  readAt: string;
}

/** What a package that keeps data writes to disk (core/provider.DiskRequirements). */
export interface DiskRequirements {
  growthMiBPerDay: number;
  retentionDays: number;
  budgetMiB: number;
}

/** A package's measured cost on the reference machine (core/provider.Requirements). */
export interface Requirements {
  idleMemoryMiB: number;
  idleCPUMillicores: number;
  peakMemoryMiB: number;
  peakCPUMillicores: number;
  measuredOn: string;
  results: string;
  note?: string;
  disk?: DiskRequirements;
}

export type BuildPhase = "Queued" | "Running" | "Succeeded" | "Failed" | "Cancelled";

export interface BuildStep {
  name: string;
  phase: BuildPhase;
  startedAt?: string;
  finishedAt?: string;
  message?: string;
}

/** GET /v1/components/{id}/builds and GET /v1/builds/{id} (spec 022). */
export type Build = Resource<
  { commit?: string; cancel?: boolean },
  BaseStatus & {
    phase?: BuildPhase;
    commit?: string;
    image?: string;
    startedAt?: string;
    finishedAt?: string;
    steps?: BuildStep[];
    source?: ComponentSource;
    started?: boolean;
  }
>;

/** GET /v1/capabilities: a service Serendip needs, and what can provide it. */
export type Capability = Resource<{ required: boolean; providers?: string[]; default?: string; title?: string; recommendation?: string; chosenAt?: "setup" | "bootstrap" }, BaseStatus>;
/** GET /v1/providers. availability is empty for one that's built. */
export type Provider = Resource<{ capabilities?: string[]; summary?: string; availability?: "built" | "planned" | "rejected"; reason?: string }, BaseStatus>;

export type ProviderInstance = Resource<{ capabilityId?: string; providerId?: string; environmentId?: string }, BaseStatus>;

/** A stored log line (spec 023, core/reconcile.StoredLogLine). component is the Component's ID. */
export interface StoredLogLine {
  time: string;
  component: string;
  instance: string;
  container?: string;
  line: string;
}

/**
 * One page of a stored-log search, newest first. Only an empty next ends a
 * search: a page can be short, or empty, with next set. omitted is on an
 * Application's search: Deployments left out because the caller may not
 * read their logs.
 */
export interface LogSearchPage {
  lines: StoredLogLine[];
  next?: string;
  truncated?: boolean;
  omitted?: number;
}

export interface MetricPoint {
  time: string;
  value: number;
}

export interface SeriesSummary {
  min: number;
  avg: number;
  max: number;
  latest: number;
  points: number;
}

/** A Deployment's CPU (millicores) and memory (MiB) over a range (GET /v1/deployments/{id}/metrics). */
export interface Metrics {
  cpu: MetricPoint[];
  memory: MetricPoint[];
  cpuRequest?: number;
  cpuLimit?: number;
  memoryRequest?: number;
  memoryLimit?: number;
  /** HTTP requests (spec 025), absent where they can't be read: unavailable says why. */
  requests?: RequestSeries;
  /** What the backend can't provide, each with the reason. */
  unavailable?: string[];
  from: string;
  to: string;
  summary: Partial<Record<"cpu" | "memory", SeriesSummary>>;
}

/** Requests and 5xx answers per second, and latency percentiles in milliseconds (core/reconcile RequestSeries). */
export interface RequestSeries {
  rate: MetricPoint[];
  errorRate: MetricPoint[];
  latencyP50: MetricPoint[];
  latencyP95: MetricPoint[];
  latencyP99: MetricPoint[];
}

// --- Networking and traces (spec 025): core/reconcile networking.go, tracing.go ---

/** GET /v1/networking */
export interface NetworkFacts {
  plugin: string;
  version?: string;
  policyEnforcement: "enforced" | "notEnforced" | "unknown";
  policyReason?: string;
  flows: boolean;
  requestMetrics: boolean;
  podRanges?: string[];
  unavailable?: string[];
  readAt: string;
}

/** One end of a connection record. */
export interface FlowEnd {
  component?: string;
  environment?: string;
  namespace?: string;
  workload?: string;
  external?: boolean;
  /** An end the caller isn't allowed to see: nothing else is set. */
  outside?: boolean;
}

export interface Flow {
  time: string;
  verdict: string;
  reason?: string;
  source: FlowEnd;
  destination: FlowEnd;
  protocol: string;
  port?: number;
  count: number;
}

/** GET /v1/deployments/{id}/flows */
export interface FlowPage {
  flows: Flow[] | null;
  next?: string;
  truncated?: boolean;
  from: string;
  to: string;
}

/** Requests and 5xx answers per second between two Components. */
export interface TrafficEdge {
  from: string;
  to: string;
  rate: number;
  errorRate: number;
}

/** GET /v1/applications/{id}/traffic */
export interface TrafficView {
  edges: TrafficEdge[] | null;
  from: string;
  to: string;
  omitted: number;
}

export interface TraceSummary {
  traceId: string;
  start: string;
  durationNs: number;
  root?: string;
  spans: number;
  hasErrors: boolean;
}

/** GET /v1/deployments/{id}/traces */
export interface TracePage {
  traces: TraceSummary[] | null;
  next?: string;
  truncated?: boolean;
  from: string;
  to: string;
}

export interface Span {
  spanId: string;
  parentId?: string;
  name: string;
  kind?: string;
  start: string;
  durationNs: number;
  failed: boolean;
  status?: string;
  component: string;
  environment: string;
  attributes?: Record<string, string>;
}

/** GET /v1/deployments/{id}/traces/{traceId} */
export interface TraceView {
  traceId: string;
  spans: Span[] | null;
  /** Some spans are from Components the caller can't read, and aren't shown. */
  partial: boolean;
  truncated?: boolean;
}

// --- Alerting (spec 024): core/resource/alerting.go ---

export type Severity = "info" | "warning" | "critical";

export interface MetricCondition {
  metric: "cpu" | "memory";
  as: "value" | "percentOfRequest" | "percentOfLimit";
  above: number;
  forMinutes: number;
}
export interface CountCondition {
  above: number;
  windowMinutes: number;
}
export interface AlertCondition {
  type: "metric" | "restarts" | "logMatch" | "packageDisk" | "requestErrorRate" | "requestLatency" | "traceErrors" | "nodeHealth" | "backupHealth" | "platformBackupHealth" | "certificateHealth";
  metric?: MetricCondition;
  restarts?: CountCondition;
  logMatch?: CountCondition & { text: string };
  packageDisk?: { percentOfBudget: number };
  /** Spec 025: the network layer's request metrics. */
  requestErrorRate?: { abovePercent: number; minRequests?: number; windowMinutes: number };
  requestLatency?: { percentile: 95 | 99; aboveMs: number; windowMinutes: number };
  /** Spec 025: the tracing package. */
  traceErrors?: CountCondition;
  /** Spec 031: a Node (or, with no nodeId, every joined Node) unhealthy for forMinutes. */
  nodeHealth?: { nodeId?: string; forMinutes: number };
  /** Spec 032: a volume's last backup failed or is overdue; with no volume, any of the app's. */
  backupHealth?: { volume?: string };
  /** Spec 038: Serendip's own backup failed, is overdue, or needs a person. No settings. */
  platformBackupHealth?: Record<string, never>;
  /** Spec 034: a served certificate can't be renewed, nears its end or ended. No settings. */
  certificateHealth?: Record<string, never>;
}

export interface AlertRuleSpec {
  environmentId?: string;
  condition: AlertCondition;
  severity: Severity;
  summary: string;
  channelIds?: string[];
  intervalMinutes?: number;
  enabled?: boolean;
  builtIn?: boolean;
  /** Spec 028: whether this rule's Alerts open Incidents, and how they group. */
  incidents?: AlertRuleIncidents;
}
export type IncidentGrouping = "none" | "applicationEnvironment" | "rule";
export interface AlertRuleIncidents {
  /** Absent: a critical rule's Alerts open Incidents, others don't. */
  create?: boolean;
  grouping?: IncidentGrouping;
  windowMinutes?: number;
}
export interface AlertSilence {
  by: string;
  reason: string;
  until: string;
}
export interface AlertRuleStatus extends BaseStatus {
  active: boolean;
  activeReason?: string;
  lastEvaluated?: string;
  lastValue?: number;
  silence?: AlertSilence;
}
export type AlertRule = Resource<AlertRuleSpec, AlertRuleStatus>;

export interface AlertSpec {
  ruleId: string;
  componentId?: string;
  environmentId?: string;
  /** A nodeHealth rule's Alert names its Node instead (spec 031). */
  nodeId?: string;
  severity: Severity;
  summary: string;
  fingerprint: string;
}
export interface AlertDelivery {
  channelId: string;
  event: "firing" | "resolved";
  state: "pending" | "sent" | "failed" | "silenced" | "belowMinSeverity";
  attempts?: number;
  lastError?: string;
  at: string;
  nextAttempt?: string;
}
export interface AlertStatus extends BaseStatus {
  state: "firing" | "resolved";
  startedAt: string;
  resolvedAt?: string;
  resolvedReason?: string;
  value: number;
  threshold: number;
  acknowledged?: { by: string; at: string };
  deliveries?: AlertDelivery[];
  /** The Incident it's in (spec 028), set by the server. */
  incidentId?: string;
}
export type Alert = Resource<AlertSpec, AlertStatus>;

/** GET /v1/alerts/summary: the caller's firing Alerts. */
export interface AlertSummary {
  firing: Partial<Record<Severity, number>>;
  total: number;
  unacknowledged: number;
}

export type ChannelType = "telegram" | "email" | "webhook";
export interface Allowance {
  reason: string;
}
export interface NotificationChannelSpec {
  type: ChannelType;
  telegram?: { chatId: string; botTokenSecretId: string };
  email?: { smtpServerId: string; to: string[] };
  webhook?: { url?: string; urlSecretId?: string; host?: string; signingSecretId?: string };
  minSeverity?: Severity;
  default?: boolean;
  allowPrivateDestination?: Allowance;
  allowPlainHTTP?: Allowance;
}
export interface NotificationChannelStatus extends BaseStatus {
  lastTest?: string;
  lastTestResult?: string;
}
/** A channel as the API shows it: each Secret only as whether it holds a value. */
export type NotificationChannel = Resource<NotificationChannelSpec, NotificationChannelStatus> & { secretSet?: Record<string, boolean> };
/** A platform default channel shown below "/": its settings hidden. */
export interface PlatformChannel {
  metadata: Metadata;
  spec: { type: ChannelType; minSeverity?: Severity; default: boolean };
  platformChannel: true;
}
export type ChannelListItem = NotificationChannel | PlatformChannel;

export interface SMTPServerSpec {
  host: string;
  port: number;
  tls: "starttls" | "implicit";
  from: string;
  usernameSecretId: string;
  passwordSecretId: string;
}
export type SMTPServer = Resource<SMTPServerSpec, BaseStatus> & { secretSet?: Record<string, boolean> };

export interface HeartbeatSpec {
  urlSecretId: string;
  host: string;
  method?: "GET" | "POST";
  intervalMinutes?: number;
  allowPrivateDestination?: Allowance;
}
export interface HeartbeatStatus extends BaseStatus {
  lastSent?: string;
  lastResult?: string;
}
export type Heartbeat = Resource<HeartbeatSpec, HeartbeatStatus> & { secretSet?: Record<string, boolean> };

/** POST /v1/secrets/{id}/telegramchats: chats the bot has seen a message from. */
export interface TelegramChat {
  id: string;
  type: string;
  title: string;
}

// Templates (spec 027): Azure's templateSpecs and templateSpecs/versions.

export type Template = Resource<{ displayName?: string; description?: string }, BaseStatus> & { builtIn?: boolean };

export interface TemplateVersionSpec {
  template: string;
  version: string;
  parameters?: JSONSchema;
  body: { requires?: string[]; components: Array<Record<string, unknown>> };
}

export type TemplateVersion = Resource<TemplateVersionSpec, BaseStatus> & { builtIn?: boolean; latest?: boolean };

/** The body of POST /v1/templates/{id}/preview and /create. */
export interface TemplateUseRequest {
  version?: string;
  parameters?: Record<string, unknown>;
  project?: string;
  application?: string;
  applicationName?: string;
  prefix?: string;
  environment?: string;
}

/** What preview would make, or create made. */
export interface TemplateResult {
  application?: Application;
  components: Component[];
  deployments: Deployment[];
}

// ---- Spec 028: Incidents ----

export type IncidentSeverity = "high" | "medium" | "low" | "informational";
export type IncidentState = "new" | "active" | "resolved" | "closed";
export type Classification = "truePositive" | "benignPositive" | "falsePositive" | "undetermined";
export interface IncidentResolution {
  summary?: string;
  overrideReason?: string;
}
export interface PostmortemAction {
  text: string;
  owner?: string;
  done?: boolean;
}
export interface Postmortem {
  summary?: string;
  impact?: string;
  rootCause?: string;
  actions?: PostmortemAction[];
}
export interface IncidentSpec {
  title: string;
  description?: string;
  severity: IncidentSeverity;
  status: IncidentState;
  owner?: string;
  classification?: Classification;
  classificationComment?: string;
  resolution?: IncidentResolution;
  affected?: Scope[];
  postmortem?: Postmortem;
}
export interface IncidentAlert {
  alertId: string;
  ruleId: string;
  componentId?: string;
  applicationId?: string;
  environmentId?: string;
  nodeId?: string;
  severity: Severity;
  summary: string;
  state: "firing" | "resolved";
  startedAt: string;
  resolvedAt?: string;
  joinedAt: string;
  byHand?: boolean;
}
export interface IncidentDelivery {
  channelId: string;
  event: string;
  state: AlertDelivery["state"];
  attempts?: number;
  lastError?: string;
  at: string;
}
export interface IncidentStatus extends BaseStatus {
  number: number;
  alerts?: IncidentAlert[];
  affected?: Scope[];
  severityPinned?: boolean;
  openedAt: string;
  resolvedAt?: string;
  closedAt?: string;
  openedBy?: string;
  deliveries?: IncidentDelivery[];
}
export type Incident = Resource<IncidentSpec, IncidentStatus>;
export interface IncidentCommentStatus extends BaseStatus {
  author: string;
  editedAt?: string;
}
export type IncidentComment = Resource<{ text: string }, IncidentCommentStatus>;

/** POST /v1/incidents/{id}/status's body. */
export interface IncidentStatusRequest {
  status?: IncidentState;
  take?: boolean;
  owner?: string;
  classification?: Classification;
  classificationComment?: string;
  resolution?: IncidentResolution;
}

export interface TimelineFieldChange {
  field: string;
  from?: unknown;
  to?: unknown;
}
export type TimelineEntryType =
  | "opened"
  | "changed"
  | "alertFired"
  | "alertJoined"
  | "alertAdded"
  | "alertRemoved"
  | "alertFiredAgain"
  | "alertResolved"
  | "comment"
  | "change"
  | "full";
export interface TimelineEntry {
  at: string;
  type: TimelineEntryType | string;
  actor?: string;
  interface?: string;
  alertId?: string;
  ruleId?: string;
  componentId?: string;
  severity?: Severity;
  summary?: string;
  commentId?: string;
  text?: string;
  editedAt?: string;
  resource?: Scope;
  name?: string;
  relation?: "affected" | "rule" | "related" | string;
  change?: string;
  fields?: TimelineFieldChange[];
  hidden?: boolean;
  detail?: string;
}
/** GET /v1/incidents/{id}/timeline. */
export interface IncidentTimeline {
  incidentId: string;
  from: string;
  to: string;
  related?: Scope[];
  omittedResources?: number;
  truncated?: boolean;
  entries: TimelineEntry[];
}

// ---- Spec 029: AI diagnosis ----

export type InvestigationPurpose = "diagnosis" | "postmortem";
export type InvestigationState = "pending" | "running" | "succeeded" | "failed" | "cancelled";
export type AccessLevel = "stored" | "cluster";
export type Confidence = "high" | "medium" | "low";
export interface InvestigationSpec {
  purpose: InvestigationPurpose;
  trigger: "onDemand" | "automatic";
  windowMinutes?: number;
  notes?: string;
  runner?: string;
  /** Absent: stored. */
  access?: AccessLevel;
  /** The finished investigation this one continues at cluster access. */
  continues?: string;
}
export interface InvestigationRead {
  n: number;
  operation: string;
  target?: Scope;
  status: number;
  bytes: number;
  at: string;
}
/** A read, finding or unreadable entry the caller couldn't make themselves (plan decision 12). */
export interface HiddenEntry {
  n?: number;
  read?: number;
  hidden: true;
  kind?: string;
}
export interface InvestigationUnreadable {
  read: number;
  target?: Scope;
  why: string;
  reason?: "needsClusterAccess" | string;
}
export interface Finding {
  read: number;
  excerpt?: string;
  note?: string;
  /** The excerpt wasn't found in the read it names. */
  unverified?: boolean;
}
export interface RootCause {
  id: string;
  statement: string;
  confidence: Confidence;
  analysis?: string;
  findings?: Array<Finding | HiddenEntry>;
}
export interface ExcludedCause {
  statement: string;
  reason?: string;
  findings?: Array<Finding | HiddenEntry>;
}
export interface PreparedAction {
  operation: string;
  args?: unknown;
}
/** What apply would send for a prepared action, built by the server, or why it won't. */
export interface PreparedRequest {
  method?: string;
  path?: string;
  body?: unknown;
  refused?: string;
}
export interface Recommendation {
  id: string;
  title: string;
  rationale?: string;
  addresses?: string[];
  target?: Scope;
  action?: PreparedAction;
  request?: PreparedRequest;
}
export type Judgement = "accepted" | "rejected" | "applied" | "dismissed" | "suggested";
export interface InvestigationReport {
  summary: string;
  result: "rootCauseIdentified" | "noRootCauseIdentified";
  outcome?: "noAnomaly" | "insufficientData" | "transient" | "externalDependency";
  explanation?: string;
  rootCauses?: RootCause[];
  excludedCauses?: ExcludedCause[];
  recommendations?: Recommendation[];
  draft?: Postmortem;
}
export interface InvestigationStatus extends BaseStatus {
  state: InvestigationState;
  requestedBy?: string;
  requestedAt: string;
  runner?: { type: string; name?: string; principal: string };
  startedAt?: string;
  finishedAt?: string;
  reason?: string;
  message?: string;
  path?: Array<InvestigationRead | HiddenEntry>;
  unreadable?: Array<InvestigationUnreadable | HiddenEntry>;
  report?: InvestigationReport;
  validation?: Array<{ path: string; problem: string }>;
  judgements?: { rootCauses?: Record<string, Judgement>; recommendations?: Record<string, Judgement>; by?: string; at?: string };
  usage?: { promptTokens?: number; completionTokens?: number };
  needsClusterAccess?: boolean;
  accessBy?: string;
  accessAt?: string;
}
export type Investigation = Resource<InvestigationSpec, InvestigationStatus>;
/** POST /v1/incidents/{id}/investigations's body. */
export interface StartInvestigation {
  notes?: string;
  windowMinutes?: number;
  runner?: string;
  access?: AccessLevel;
}
/** Apply's answer: what was sent, and the route's own answer. */
/** An Incident's chat card (spec 029 plan decision 16): only its owner ever reads it. */
export interface IncidentConversationSpec {
  title: string;
  /** Absent: stored. Only its owner raises it. */
  access?: AccessLevel;
}
export type IncidentConversation = Resource<IncidentConversationSpec, BaseStatus & { owner: string }>;
export type MessageState = "pending" | "streaming" | "done" | "failed" | "cancelled";
export interface IncidentMessageSpec {
  role: "user" | "assistant";
  text: string;
  /** Read numbers in the answer's own read log. */
  citations?: number[];
  actions?: PreparedAction[];
}
export interface IncidentMessageStatus extends BaseStatus {
  state: MessageState;
  reason?: string;
  message?: string;
  runner?: string;
  finishedAt?: string;
  path?: InvestigationRead[];
}
/** A message as its owner reads it: each action's request, built by the server, in the same order. */
export type IncidentMessage = Resource<IncidentMessageSpec, IncidentMessageStatus> & { requests?: PreparedRequest[] };
/** POST …/conversations/{cid}/messages's answer. */
export interface AskResponse {
  question: IncidentMessage;
  answer: IncidentMessage;
}
/** One line of …/messages/{mid}/stream. */
export interface ChatStreamLine {
  delta?: string;
  done?: boolean;
  message?: IncidentMessage;
}
export interface ApplyResult {
  operation: string;
  method: string;
  path: string;
  status: number;
  response?: unknown;
}
export interface PastCause {
  incidentId: string;
  name: string;
  title: string;
  closedAt: string;
  shared: string[];
  acceptedCauses?: string[];
  postmortemRootCause?: string;
}

export interface AIConnectionTest {
  at: string;
  latencyMs: number;
  toolCalls: boolean;
  error?: string;
}
export interface AIConnectionSpec {
  enabled: boolean;
  baseURL?: string;
  model?: string;
  apiKeySecret?: string;
  contextTokens?: number;
  timeoutMinutes?: number;
  source?: "manual" | "package";
}
export type AIConnection = Resource<AIConnectionSpec, BaseStatus & { lastTest?: AIConnectionTest }>;
export interface AIMaskClasses {
  emails: boolean;
  publicIPs: boolean;
  tokens: boolean;
}
export type AISettings = Resource<{ mask: AIMaskClasses }, BaseStatus>;
export interface AIWatcher {
  name: string;
  principal: string;
  actor: string;
  version?: string;
  scopes?: string[];
  lastSeen: string;
}
/** GET /v1/ai. */
export interface AIStatus {
  tier: "fitsUseful" | "tooSmall" | string;
  hardware?: { memoryBytes: number; cpuMillis: number; gpus: number; gpuMemoryBytes: number };
  runnerConnected: boolean;
  builtIn: { enabled: boolean; model?: string; source?: string; lastTest?: AIConnectionTest };
  watchers: AIWatcher[];
  hint?: string;
}

// Spec 030: cost insights (api/costs_handler.go, core/resource/insights.go,
// expense.go, budget.go). Amounts are in the settings' currency, for
// display.

/** Where a number comes from (core/cost Label). */
export type CostLabel = "measured" | "entered" | "estimated" | "unavailable";

export interface CostUnits {
  cpuCoreHours: number;
  memoryGiBHours: number;
  storageGiBHours?: number;
}

export interface CostUsage {
  requested: CostUnits;
  reconciled?: CostUnits;
  overcommitted?: boolean;
  used?: CostUnits;
  requestedWhileMeasured?: CostUnits;
  useAboveRequest?: string[];
}

export interface CostMoney {
  amount: number;
  cpu?: number;
  memory?: number;
  label: CostLabel;
  partial?: boolean;
}

export interface CostRef {
  id: string;
  name: string;
}

export interface CostGroup {
  id: string;
  kind: string;
  name: string;
  deleted?: boolean;
  project?: CostRef;
  application?: CostRef;
  environment?: CostRef;
  usage: CostUsage;
  cost?: CostMoney;
  /** Its own days, with partDays; a day it has nothing on is left out. */
  days?: CostDay[];
}

export interface CostLine {
  usage?: CostUsage;
  cost?: CostMoney;
  days?: CostDay[];
}

export interface CostDay {
  day: string;
  usage: CostUnits;
  amount?: number;
  /** Parts of amount, with partDays. */
  cpu?: number;
  memory?: number;
}

/** This month's end, with forecast; no amounts when there's too little data. */
export interface CostForecast {
  quality: "complete" | "partial" | "insufficient";
  /** The month's last day. */
  until: string;
  label: CostLabel;
  total?: number;
  observed?: number;
  estimatedGaps?: number;
  projected?: number;
  projectionOnly?: number;
}

export interface CostAnswer {
  scope: string;
  from: string;
  to: string;
  groupBy: string;
  currency?: string;
  moneyNote?: string;
  usage: CostUsage;
  cost?: CostMoney;
  rates?: { cpuCoreHour: number; memoryGiBHour: number };
  groups: CostGroup[];
  lines?: Record<string, CostLine>;
  categories?: Array<{ category: string; records: number; noneRecorded?: boolean; amount: number; days?: CostDay[] }>;
  electricityEstimated?: number;
  electricityEstimatedDays?: CostDay[];
  forecast?: CostForecast;
  days: CostDay[];
  coverage: { hours: number; observedHours: number; pricedHours: number; pricedShare: number };
  policy: { name: string; cpuWeightPercent: number; memoryWeightPercent: number; note: string };
  storageNote: string;
  labels: Record<string, CostLabel>;
}

export interface CostNode {
  uid: string;
  name: string;
  seen: boolean;
  running: boolean;
  firstSeen?: string;
  lastSeen?: string;
  capacity: CostUnits;
  allocatable: CostUnits;
  overcommitment: CostUnits;
  coveredHours: number;
  pricedHours: number;
  lines: Record<string, CostUnits>;
  cost?: { hardware: number; other: number; electricity: Record<string, number>; comparisonEstimate?: number; total: number; observed: number; unobserved: number; noRunningNode?: number };
}

export interface CostNodesAnswer {
  from: string;
  to: string;
  currency?: string;
  moneyNote?: string;
  nodes: CostNode[];
  storageNote: string;
  labels: Record<string, CostLabel>;
}

export interface InsightsSettingsSpec {
  currency?: string;
  kWhPrice?: number;
  nodeWatts?: Record<string, number>;
  cpuWeightPercent?: number;
  completeCoveragePercent?: number;
  minForecastHours?: number;
  deployReadyMinutes?: number;
}
export type InsightsSettings = Resource<InsightsSettingsSpec, BaseStatus>;

export type ExpenseType = "asset" | "oneOff" | "recurring" | "bill";

export interface NodeLink {
  nodeName: string;
  nodeUID: string;
  from: string;
  until?: string;
}

export interface ExpenseSpec {
  type: ExpenseType;
  category: string;
  description?: string;
  amount: number;
  salvage?: number;
  lifetimeMonths?: number;
  from: string;
  until?: string;
  nodeLinks?: NodeLink[];
}
export type Expense = Resource<ExpenseSpec, BaseStatus>;

export interface BudgetThreshold {
  percent: number;
  type: "actual" | "forecast";
}

export interface BudgetSpec {
  amount: number;
  thresholds: BudgetThreshold[];
  channelIds?: string[];
}

export interface BudgetStatus extends BaseStatus {
  month?: string;
  spend: number;
  forecast?: { observed: number; estimatedGaps: number; projected: number; total: number; projectionOnly: number };
  quality?: "complete" | "partial" | "insufficient";
  notified?: Array<{ month: string; threshold: BudgetThreshold; at: string; value: number }>;
  deliveries?: Array<{ channelId: string; event: string; state: string; at: string; ref?: string; attempts?: number; lastError?: string; nextAttempt?: string }>;
}
export type Budget = Resource<BudgetSpec, BudgetStatus>;

// Spec 030: delivery insights (api/delivery_handler.go).

export interface DeliveryRecord {
  id: string;
  deployment: string;
  component: CostRef;
  environment?: string;
  release?: string;
  requestedRelease?: string;
  build?: { id: string; link: string };
  kind?: string;
  source: string;
  via?: string;
  outcome: string;
  failed?: boolean;
  requestedAt: string;
  committedAt?: string;
  readyAt?: string;
  deadlineAt?: string;
  failedAt?: string;
  supersededAt?: string;
  supersedeCause?: string;
  rolledBackBy?: string;
  counted: boolean;
  notCounted?: string;
}

export interface AppInsight {
  application: CostRef;
  limitations: Array<{ code: string; text: string }>;
  deploymentFrequency: { deploymentDays: number; days: string[]; perWeek: number; medianBetweenSeconds?: number; perComponent: Array<{ component: CostRef; deploys: number }>; records: string[] };
  leadTime: { count: number; medianSeconds?: number; p90Seconds?: number; valuesSeconds?: number[]; records: string[]; withoutCommit: string[] };
  rolloutFailureRate: { failed: number; settled: number; rate?: number; label: string; failures: Array<{ record: string; failureAt: string; selfRecovered?: boolean; toReadySeconds?: number }> };
  changeFailRate: { failed: number; settled: number; rate?: number; label: string; records: string[]; unresolved: string[] };
  settled: string[];
  superseded: string[];
  inProgress: string[];
  recovery: { medianSeconds?: number; recovered: Array<{ record: string; from: string; readyAt: string; seconds: number; by: string }>; open: string[]; note: string };
  incidentResolution: { medianSeconds?: number; resolved: string[]; open: string[] };
  context: { label: string; deploys: Record<string, string[]> };
  records: DeliveryRecord[];
  incidents: Array<{ id: string; number: number; title: string; openedAt: string; resolvedAt?: string; link: string }>;
}

export interface InsightsAnswer {
  scope: string;
  from: string;
  to: string;
  environment: { id: string; name: string; chosen: boolean };
  applications: AppInsight[];
}

// ---- Serendip's own backup (spec 038) ----

export interface PlatformBackupPolicySpec {
  vault: string;
  schedule: BackupSchedule;
  keep: number;
  /** Absent: true. */
  enabled?: boolean;
}
export interface KitValue {
  secret: string;
  writtenAt: string;
}
/** What a confirmed recovery kit was made from: versions only, never the kit. */
export interface RecoveryKitRecord {
  confirmedAt: string;
  confirmedBy: string;
  from: { install: string; vault: string; endpoint: string; bucket: string; prefix?: string };
}
export interface PlatformBackupPolicyStatus extends BaseStatus {
  since?: string;
  savedBy?: ApprovalActor;
  lastDue?: string;
  lastRecoveryPoint?: string;
  nextRun?: string;
  missedAt?: string;
  kit?: RecoveryKitRecord;
  kitShownAt?: string;
  kitShownTo?: string;
}
export type PlatformBackupPolicy = Resource<PlatformBackupPolicySpec, PlatformBackupPolicyStatus>;

/** POST /v1/platformbackup/policy/kit: the only answer that holds the kit. */
export interface RecoveryKitCreated {
  policy: PlatformBackupPolicy;
  kit: string;
}

export type PlatformPart = "secrets" | "identity" | "host";
export interface PlatformPartResult {
  part: PlatformPart | string;
  snapshot?: string;
  sizeBytes?: number;
  files?: number;
  error?: string;
}
export type PlatformBackupPhase = "Queued" | "Preparing" | "Copying" | "Uploading" | "Succeeded" | "Failed";
export interface PlatformRecoveryPointSpec {
  vault: string;
  scheduled?: boolean;
  install?: string;
}
export interface PlatformRecoveryPointStatus extends BaseStatus {
  phase?: PlatformBackupPhase;
  startedAt?: string;
  finishedAt?: string;
  install?: string;
  parts?: PlatformPartResult[];
  versions?: { format: number; storeSchema: number; secrets?: string; identity?: string };
  addedBytes?: number;
  /** Sign-in and Secrets stopped for the copy. */
  stop?: { approval: string; since: string; deadline: string; startedAgainAt?: string };
  requestedBy?: ApprovalActor;
  place?: string;
  settled?: boolean;
}
export type PlatformRecoveryPoint = Resource<PlatformRecoveryPointSpec, PlatformRecoveryPointStatus>;

export type VolumeChoice = "restore" | "empty" | "later";
export type RestoreImageState = "Checking" | "Present" | "Rebuilding" | "Rebuilt" | "Lost";
export interface RestoreImage {
  component: string;
  image: string;
  commit?: string;
  pinned?: boolean;
  releases?: string[];
  since: string;
  build?: string;
  state: RestoreImageState;
  message?: string;
}
export interface PlatformRestore {
  recoveryPoint: string;
  backupAt: string;
  fromInstall: string;
  restoredAt: string;
  resumedAt?: string;
  resumedBy?: string;
  volumes?: Array<{ volume: string; choice: VolumeChoice; recoveryPoint?: string }>;
  images?: RestoreImage[];
  version: number;
}
export interface ReviewRef {
  kind: string;
  id: string;
  name?: string;
  message?: string;
}
export interface ReviewApproval {
  id: string;
  verb: ApprovalVerb;
  target: Scope;
  targetName?: string;
  phase: ApprovalPhase;
  requestedBy: string;
  requestedAt: string;
  cancellable: boolean;
}
export interface ReviewRebuild {
  deployment: string;
  name: string;
  component: string;
  release?: string;
}
export interface ReviewVolume {
  id: string;
  name: string;
  component?: string;
  environment?: string;
  lastBackup?: { id: string; finishedAt: string };
  default?: VolumeChoice;
}
/** GET /v1/platform/restore: what a person reviews before resuming. */
export interface RestoreReview {
  paused: boolean;
  version: number;
  restore: PlatformRestore;
  cannotKnow: string;
  approvals: ReviewApproval[] | null;
  lostNodes: ReviewRef[] | null;
  endedByRestore: ReviewRef[] | null;
  rebuild: ReviewRebuild[] | null;
  volumes: ReviewVolume[] | null;
  missingReleases: ReviewRebuild[] | null;
}

/** GET /v1/projects/{id}/overview: what runs where, as far as the caller may read. */
export interface ProjectOverview {
  id: string;
  /** Absent for someone who may not read the Project itself. */
  name?: string;
  /** In the order versions move. */
  environments: Array<{ id: string; name: string; production?: boolean }>;
  applications: Array<{ id: string; name: string }>;
  components: Array<{ id: string; name: string; application: string }>;
  deployments: OverviewDeployment[];
  /** At most 20 of each are listed; the counts are complete. */
  attention: {
    firingAlerts: number;
    openIncidents: number;
    alerts: Array<{ id: string; severity: Severity; summary: string; component?: string; environment?: string; incident?: string; startedAt: string }>;
    incidents: Array<{ id: string; number: number; title: string; severity: "high" | "medium" | "low"; status: string; openedAt: string }>;
  };
}
export interface OverviewDeployment {
  id: string;
  name: string;
  component: string;
  environment: string;
  release?: string;
  /** The release's number in the app's own history. */
  version?: number;
  releasedAt?: string;
  /** Asked for, and not run here yet: on its way, or failing to start. */
  rollingOut?: ReleaseRef;
  /** What ran here before, newest first: what it may go back to. */
  history?: ReleaseRef[];
  ready: Condition | null;
  /** Only when it runs with nothing listening on an open port. */
  answering?: Condition;
  endpoints?: ComponentEndpoint[];
}
export interface ReleaseRef {
  release: string;
  /** Its number in the app's own history; absent until it has run somewhere. */
  version?: number;
}

/** One entry of the activity log (GET /v1/activity, spec 035). */
export interface ActivityEntry {
  id: string;
  at: string;
  actor: string;
  actorType: "person" | "agent" | "serendip" | "other";
  /** For whom an agent acted. */
  sponsor?: string;
  interface: string;
  verb: "create" | "update" | "delete" | "action" | "read" | "session";
  result: "done" | "refused" | "needsApproval";
  resource?: { kind: string; id?: string; name?: string };
  statusOnly?: boolean;
  decision?: string;
  cause?: string;
  requestId?: string;
  changes?: ActivityChange[];
  /** How many changes were left out. */
  moreChanges?: number;
}
export interface ActivityChange {
  field: string;
  from?: unknown;
  to?: unknown;
  /** It changed, and its values aren't shown. */
  hidden?: boolean;
}
export interface ActivityList {
  entries: ActivityEntry[];
  /** Only its absence ends the log: a page can be short, or empty, and have one. */
  next?: string;
  olderPending?: boolean;
}
