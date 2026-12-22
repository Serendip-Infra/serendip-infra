import { useState, type FormEvent } from "react";
import { apiFetch, apiList } from "../api/client";
import type { AvailabilityAnswer, Environment, JSONSchema, NetworkFacts, Package, PlatformComponent, PlatformView, Project, ProviderInstance, Readiness, Requirements } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { TextField } from "../components/Field";
import { DeleteConfirm } from "../components/Delete";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState } from "../components/States";
import { findCondition, ReadyStatus, StatusText } from "../components/Status";
import { listPackages } from "../hooks/useOptional";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll, useNow } from "../hooks/usePoll";
import { availability, availabilityWords } from "../lib/health";
import { action } from "../lib/permissions";
import { orderEnvironments, promotionTargets } from "../lib/pipeline";
import { Link, navigate } from "../lib/router";
import { healthWords, platformBackupPath } from "../lib/platformbackup";
import { schemaFields } from "../lib/schemaForm";
import { fileRefresh, intervalShapeOK } from "../lib/secretFiles";
import { formatAge } from "../lib/time";
import { spaceText } from "../lib/volumes";
import { notAvailableReason, unavailableFor } from "../lib/networking";
import { Failure, UpdatedLine, useWrite } from "./common";
import { NotAvailable } from "./Networking";
import { splitUnavailable } from "./Observability";

const enc = encodeURIComponent;

/** A schema's settings in words: "replicas, resources.limits.cpu (optional)". */
function settings(schema: JSONSchema | undefined): string {
  const fields = schemaFields(schema);
  if (fields.length === 0) return "None";
  return fields.map((f) => `${f.path}${f.required ? "" : " (optional)"}`).join(", ");
}

function PlatformItems({ items, id, title, empty, traits }: { items: PlatformComponent[]; id: string; title: string; empty: string; traits: boolean }) {
  return (
    <section className="section" aria-labelledby={id}>
      <h2 id={id} className="section-title">
        {title}
      </h2>
      {items.length === 0 ? (
        <p className="state-body">{empty}</p>
      ) : (
        items.map((t) => (
          <div key={t.name} className="panel rows">
            <h3 className="pipeline-name mono" translate="no">
              {t.name}
            </h3>
            {t.description && <p>{t.description}</p>}
            <KeyValueList
              items={[
                ["Parameters", settings(t.parameters)],
                ["Per environment", settings(t.environment)],
                ...(traits ? [] : [["Allowed traits", (t.allowedTraits ?? []).length > 0 ? t.allowedTraits!.join(", ") : "None"] as [string, string]]),
              ]}
            />
          </div>
        ))
      )}
    </section>
  );
}

const enforcementWords: Record<NetworkFacts["policyEnforcement"], { kind: "ok" | "warn" | "unknown"; word: string }> = {
  enforced: { kind: "ok", word: "Enforced" },
  notEnforced: { kind: "warn", word: "Not enforced" },
  unknown: { kind: "unknown", word: "Unknown" },
};

/**
 * NetworkLayer: the cluster's network layer as Serendip reads it (spec 025
 * criteria 1 and 2): what it is, whether network policies hold, and what it
 * can't provide, with the reasons. Read-only: Serendip doesn't install or
 * change the network layer.
 */
function NetworkLayer({ now }: { now: Date }) {
  const facts = usePoll((s) => apiFetch<NetworkFacts>("GET", "/v1/networking", undefined, s), 60_000, "networking");
  const f = facts.data;
  return (
    <section className="section" aria-labelledby="pf-network">
      <h2 id="pf-network" className="section-title">
        Network layer
      </h2>
      {facts.error ? (
        notAvailableReason(facts.error) ? (
          <NotAvailable why={notAvailableReason(facts.error)!} />
        ) : (
          <RequestError error={facts.error} what="the network layer" />
        )
      ) : !f ? (
        <LoadingState what="the network layer" />
      ) : (
        <>
          <KeyValueList
            items={[
              ["Network plugin (CNI)", f.plugin === "unknown" ? "Unknown: the cluster's network layer can't be told" : `${f.plugin}${f.version ? ` ${f.version}` : ""}`],
              [
                "Network policies",
                <>
                  <StatusText kind={enforcementWords[f.policyEnforcement]?.kind ?? "unknown"}>{enforcementWords[f.policyEnforcement]?.word ?? f.policyEnforcement}</StatusText>
                  {f.policyReason && ` ${f.policyReason}`}
                </>,
              ],
              ["Connection records", f.flows ? <StatusText kind="ok">Available</StatusText> : <NotAvailableInline why={unavailableFor(f, "flows")} />],
              ["Request metrics", f.requestMetrics ? <StatusText kind="ok">Available</StatusText> : <NotAvailableInline why={unavailableFor(f, "requests")} />],
              ["Pod address ranges", (f.podRanges ?? []).length > 0 ? <span className="mono">{f.podRanges!.join(", ")}</span> : "Not reported"],
              ["Read", formatAge(f.readAt, now)],
            ]}
          />
          {(f.unavailable ?? []).filter((u) => !u.startsWith("flows: ") && !u.startsWith("requests: ")).length > 0 && (
            <ul className="plain-list" aria-label="Not available">
              {f.unavailable!
                .filter((u) => !u.startsWith("flows: ") && !u.startsWith("requests: "))
                .map((item) => {
                  const { what, why } = splitUnavailable(item);
                  return (
                    <li key={item}>
                      <StatusText kind="unknown">Not available</StatusText> {what}
                      {why && `: ${why}`}
                    </li>
                  );
                })}
            </ul>
          )}
          <p className="field-hint">Serendip reads the network layer; it doesn't install or change it. Moving a cluster to another network plugin is a reinstall.</p>
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/networking" }} />
    </section>
  );
}

function NotAvailableInline({ why }: { why: string | undefined }) {
  return (
    <>
      <StatusText kind="unknown">Not available</StatusText>
      {why && ` ${why}`}
    </>
  );
}

/**
 * PlatformPage: the application platform, read-only (spec 020): where
 * workloads run, the component types and traits installed and what each
 * allows, and each Project's environments and pipeline.
 */
/** OwnBackup: how Serendip's own backups are doing, from the platform's availability, and where to set them up (spec 038). */
function OwnBackup({ now }: { now: Date }) {
  const avail = usePoll((s) => apiFetch<AvailabilityAnswer>("GET", "/v1/availability", undefined, s), 60_000, "pf-health");
  const h = avail.data?.platformBackup;
  const w = healthWords(h);
  return (
    <section className="section" aria-labelledby="pf-backup">
      <div className="pipeline-head">
        <h2 id="pf-backup" className="section-title">
          Serendip's own backup
        </h2>
        {avail.data && <StatusText kind={w.kind}>{w.word}</StatusText>}
      </div>
      <p>
        {h?.lastGood ? `Last good backup ${formatAge(h.lastGood, now)}.` : avail.data ? "Never backed up: if this machine is lost, its people, roles and Secrets go with it." : ""}{" "}
        <Link to={platformBackupPath}>Serendip's own backup</Link>
      </p>
    </section>
  );
}

export function PlatformPage() {
  const now = useNow();
  const platform = usePoll((s) => apiFetch<PlatformView>("GET", "/v1/platform", undefined, s), 30_000, "platform");
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 30_000, "platform-projects");
  const envs = usePoll((s) => apiList<Environment>("/v1/environments", s), 30_000, "platform-envs");

  return (
    <>
      <PageHeader title="Platform" meta={<UpdatedLine at={platform.updatedAt} now={now} />} />
      {platform.error ? (
        <RequestError error={platform.error} what="the platform" />
      ) : !platform.data ? (
        <LoadingState what="the platform" />
      ) : (
        <>
          <section className="section" aria-labelledby="pf-runtimes">
            <h2 id="pf-runtimes" className="section-title">
              Where workloads run
            </h2>
            {platform.data.runtimes.length === 0 ? (
              <p className="state-body">The platform reports nowhere to run workloads.</p>
            ) : (
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th scope="col">Name</th>
                      <th scope="col">Status</th>
                      <th scope="col">Message</th>
                    </tr>
                  </thead>
                  <tbody>
                    {platform.data.runtimes.map((r) => (
                      <tr key={r.name}>
                        <td className="mono" translate="no">
                          {r.name}
                        </td>
                        <td>{r.ready ? <StatusText kind="ok">Ready</StatusText> : <StatusText kind="warn">Not ready</StatusText>}</td>
                        <td>{r.message ?? ""}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
          <PlatformItems items={platform.data.componentTypes} id="pf-types" title="Component types" empty="No component types are installed." traits={false} />
          <PlatformItems items={platform.data.traits} id="pf-traits" title="Traits" empty="No traits are installed." traits />
        </>
      )}

      <OwnBackup now={now} />

      <NetworkLayer now={now} />

      <section className="section" aria-labelledby="pf-projects">
        <h2 id="pf-projects" className="section-title">
          Projects and environments
        </h2>
        {projects.error ? (
          <RequestError error={projects.error} what="projects" />
        ) : envs.error ? (
          <RequestError error={envs.error} what="environments" />
        ) : !projects.data || !envs.data ? (
          <LoadingState what="projects" />
        ) : projects.data.length === 0 ? (
          <p className="state-body">No projects yet.</p>
        ) : (
          projects.data.map((p) => {
            const own = envs.data!.filter((e) => e.metadata.ownerRefs?.some((o) => o.kind === "Project" && o.id === p.metadata.id));
            const names = new Map(own.map((e) => [e.metadata.id, e.metadata.name]));
            return (
              <div key={p.metadata.id} className="panel rows">
                <div className="pipeline-head">
                  <h3 className="pipeline-name">{p.metadata.name}</h3>
                  <ReadyStatus conditions={p.status.conditions} />
                </div>
                {own.length === 0 ? (
                  <p className="state-body">No environments.</p>
                ) : (
                  <div className="table-wrap">
                    <table className="table">
                      <thead>
                        <tr>
                          <th scope="col">Environment</th>
                          <th scope="col">Promotes to</th>
                          <th scope="col">Failure protection</th>
                        </tr>
                      </thead>
                      <tbody>
                        {orderEnvironments(p.spec.pipeline, own).map(({ env, inPipeline }) => {
                          const to = promotionTargets(p.spec.pipeline, env.metadata.id).map((t) => names.get(t) ?? t);
                          return (
                            <tr key={env.metadata.id}>
                              <td>{env.metadata.name}</td>
                              <td>{!inPipeline ? "Not in the pipeline" : to.length > 0 ? to.join(", ") : "Nothing (last)"}</td>
                              <td>
                                {env.status.availability === "ha" ? "High availability" : env.status.availability === "single-instance" ? "Single instance" : "Not reported"}
                                {findCondition(env.status.conditions, "HighlyAvailable")?.message && <span className="field-hint"> {findCondition(env.status.conditions, "HighlyAvailable")!.message}</span>}
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>
            );
          })
        )}
      </section>
      <ApiEquivalent request={{ method: "GET", path: "/v1/platform" }} />
    </>
  );
}

/** Millicores as cores: "0.25 CPU cores", "0.002 CPU cores" (a small package's idle never reads 0). */
const cores = (m: number) => `${Number((m / 1000).toFixed(3))} CPU cores`;

/**
 * The package's measured cost in words (spec 022 plan decision 4). Only
 * measured numbers are ever shown: without a measurement it reads "not
 * measured", with no number at all.
 */
export function costWords(pkg: Package): { idle: string; peak?: string; source?: string } {
  const r: Requirements | null | undefined = pkg.requirements;
  if (!r) return { idle: "Not measured. Serendip states no number for a package until its cost has been measured on the reference machine." };
  const busy = pkg.capability === "build" ? "While a build runs" : "At its peak";
  return {
    idle: `Idle: ${r.idleMemoryMiB} MiB of memory and ${cores(r.idleCPUMillicores)}.`,
    peak: `${busy}: up to ${r.peakMemoryMiB} MiB of memory and ${cores(r.peakCPUMillicores)}.`,
    source: `Measured on ${r.measuredOn} (${r.results}).`,
  };
}

/** An API message as a sentence: capitalised, with a full stop. */
const sentence = (m: string) => `${m.charAt(0).toUpperCase()}${m.slice(1)}${/[.!?]$/.test(m) ? "" : "."}`;

/**
 * A package that keeps data (spec 023): what it writes to disk, from its
 * measured requirements, and how much it uses now, when installed.
 */
export function diskWords(pkg: Package, now: Date): { stated?: string; inUse?: string } {
  const d = pkg.requirements?.disk;
  const out: { stated?: string; inUse?: string } = {};
  if (d) out.stated = `About ${d.growthMiBPerDay.toLocaleString()} MiB a day, kept ${d.retentionDays} ${d.retentionDays === 1 ? "day" : "days"}, at most ${d.budgetMiB.toLocaleString()} MiB.`;
  if (pkg.usage) {
    const u = pkg.usage;
    const of = u.capacityMiB > 0 ? ` of ${u.capacityMiB.toLocaleString()} MiB` : " (its volumes' size isn't known)";
    out.inUse = `${u.usedMiB.toLocaleString()} MiB${of}, read ${formatAge(u.readAt, now)}.`;
  } else if (pkg.usageError) {
    out.inUse = `Couldn't be read: ${pkg.usageError}`;
  }
  return out;
}

const genericRemoval = "Removing it uninstalls it and deletes what it stored. Features that need it are greyed out again.";

type Open = { kind: "install"; pkg: Package } | { kind: "remove"; pkg: Package; instance: ProviderInstance } | { kind: "settings"; pkg: Package };

/** What uses a package now (spec 036), for one whose removal waits for its users. */
function usersWords(pkg: Package): string | undefined {
  if (!pkg.users) return undefined;
  if (pkg.users.length === 0) return "Nothing now";
  return pkg.users.map((u) => `${u.name} (${u.kind})`).join(", ");
}

/** A package's settings in words: the file refresh (spec 036), or the settings as the API states them. */
function settingsItems(pkg: Package, installed: boolean): Array<[string, React.ReactNode]> {
  if (!pkg.settings) return [];
  const note = installed ? "" : " (the defaults an install gets)";
  const r = fileRefresh(pkg.settings);
  if (r) {
    return [
      [
        "File refresh",
        r.enabled
          ? `On: mounted files are read again every ${r.pollInterval}, so a changed value reaches them without a restart${note}.`
          : `Off: a mounted file keeps its value until its pod restarts${note}.`,
      ],
    ];
  }
  return [["Settings", <span className="mono">{JSON.stringify(pkg.settings)}</span>]];
}

/**
 * FileRefreshForm changes the secret-files package's refresh (spec 036
 * plan decision 6; AKS: --enable-secret-rotation and
 * --rotation-poll-interval). The server checks the interval's range.
 */
function FileRefreshForm({ pkg, onDone, onCancel }: { pkg: Package; onDone: () => void; onCancel: () => void }) {
  const current = fileRefresh(pkg.settings) ?? { enabled: true, pollInterval: "2m" };
  const [enabled, setEnabled] = useState(current.enabled);
  const [interval, setInterval_] = useState(current.pollInterval);
  const [submitted, setSubmitted] = useState(false);
  const w = useWrite();
  const path = `/v1/packages/${enc(pkg.provider)}`;
  const body = { settings: { rotation: { enabled, pollInterval: interval.trim() } } };
  const intervalError = submitted && !intervalShapeOK(interval) ? "A whole number of seconds, minutes or hours, such as 90s, 2m or 1h." : undefined;
  function submit(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    if (!intervalShapeOK(interval)) return;
    void w.run("PUT", path, body, onDone);
  }
  return (
    <form className="panel form" onSubmit={submit} noValidate aria-label={`Settings of ${pkg.provider}`}>
      <div className="field">
        <label className="checkbox">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} aria-describedby="refresh-hint" />
          Refresh mounted files
        </label>
        <span id="refresh-hint" className="field-hint">
          Off, a mounted file keeps its value until its pod restarts.
        </span>
      </div>
      <TextField
        id="refresh-interval"
        label="Read values again every"
        mono
        hint="From 1m to 1h. A change reaches a file within the interval plus about 90s, the cluster's own refresh of the volume."
        value={interval}
        onChange={(e) => setInterval_(e.target.value)}
        disabled={!enabled}
        {...(intervalError ? { error: intervalError } : {})}
      />
      <p className="field-hint">Saving applies it again: the package's pods on each node restart, no workload does, and files already mounted stay.</p>
      {w.failure && <Failure error={w.failure} what="The settings weren't saved." />}
      <div className="form-actions">
        <button type="submit" className="button button--primary" disabled={w.busy}>
          {w.busy ? "Saving…" : "Save settings"}
        </button>
        <button type="button" className="button" onClick={onCancel} disabled={w.busy}>
          Cancel
        </button>
      </div>
      <ApiEquivalent request={{ method: "PUT", path, body }} />
    </form>
  );
}

/**
 * PackagesPage: the optional packages (spec 020), whether each is
 * installed and ready, what it costs to run, and install or remove. A
 * package is a ProviderInstance; removing one is a delete, so it goes
 * through an Approval.
 */
export function PackagesPage() {
  const now = useNow();
  const packages = usePoll((s) => listPackages(s), 15_000, "packages-page");
  const readiness = usePoll((s) => apiFetch<Readiness>("GET", "/v1/readiness", undefined, s), 15_000, "readiness");
  const instances = usePoll((s) => apiList<ProviderInstance>("/v1/provider-instances", s), 15_000, "provider-instances");
  // Packages are installed platform-wide, so it's decided at "/".
  const access = usePermissions({});
  const canInstall = access.can(action("ProviderInstance", "write"));
  const canRemove = access.can(action("ProviderInstance", "delete"));
  const [open, setOpen] = useState<Open>();

  const done = () => {
    setOpen(undefined);
    instances.refresh();
    readiness.refresh();
  };

  return (
    <>
      <PageHeader title="Packages" meta={<UpdatedLine at={packages.updatedAt} now={now} />} />
      <p>Optional parts of the platform. Each is installed only when someone asks for it, and costs memory and CPU while it runs.</p>
      {packages.error ? (
        <RequestError error={packages.error} what="packages" />
      ) : !packages.data ? (
        <LoadingState what="packages" />
      ) : packages.data.length === 0 ? (
        <EmptyState title="No packages">This server offers no optional packages.</EmptyState>
      ) : (
        packages.data.map((pkg) => {
          const instance = instances.data?.find((i) => i.spec.providerId === pkg.provider);
          const state = availability(readiness.data?.[pkg.capability]);
          const { kind, word } = availabilityWords[state];
          const body = { metadata: { name: pkg.provider }, spec: { capabilityId: pkg.capability, providerId: pkg.provider } };
          const cost = costWords(pkg);
          const disk = diskWords(pkg, now);
          // Servers before spec 022 don't send installable: available alone decided.
          const installable = pkg.installable ?? pkg.available;
          return (
            <section key={pkg.provider} className={pkg.available ? "section panel" : "section unavailable"} aria-labelledby={`pkg-${pkg.provider}`}>
              <div className="pipeline-head">
                <h2 id={`pkg-${pkg.provider}`} className="section-title mono" translate="no">
                  {pkg.provider}
                </h2>
                <StatusText kind={kind}>{word}</StatusText>
              </div>
              <p>{pkg.description}</p>
              <KeyValueList
                items={[
                  ["Provides", pkg.capability],
                  [
                    "Cost",
                    <>
                      <span>{cost.idle}</span>
                      {cost.peak && (
                        <>
                          <br />
                          <span>{cost.peak}</span>
                        </>
                      )}
                    </>,
                  ],
                  ...(disk.stated ? [["Disk", disk.stated] as [string, string]] : []),
                  ...(disk.inUse ? [["Disk in use", disk.inUse] as [string, string]] : []),
                  ...(pkg.storage ? [["Space", spaceText(pkg.storage)] as [string, string]] : []),
                  ...(pkg.storageError ? [["Space", `Couldn't be read: ${pkg.storageError}`] as [string, string]] : []),
                  ...(pkg.storage?.warnings?.length
                    ? [
                        [
                          "About your nodes",
                          <ul>
                            {pkg.storage.warnings.map((w) => (
                              <li key={w}>{w}</li>
                            ))}
                          </ul>,
                        ] as [string, React.ReactNode],
                      ]
                    : []),
                  ...(cost.source ? [["Measured", cost.source] as [string, string]] : []),
                  ...(pkg.requirements?.note ? [["How it fits", pkg.requirements.note] as [string, string]] : []),
                  ...settingsItems(pkg, instance !== undefined),
                  ...(usersWords(pkg) ? [["Used by", usersWords(pkg)!] as [string, string]] : []),
                  ["Removing it", pkg.removal ?? genericRemoval],
                  ...(readiness.data?.[pkg.capability]?.message ? [["Status", readiness.data[pkg.capability]!.message!] as [string, string]] : []),
                ]}
              />

              {open?.pkg.provider === pkg.provider && open.kind === "install" && (
                <ActionConfirm<ProviderInstance>
                  label={`Install ${pkg.provider}`}
                  request={{ method: "POST", path: "/v1/provider-instances", body }}
                  confirm="Install package"
                  busyLabel="Installing…"
                  onDone={done}
                  onCancel={() => setOpen(undefined)}
                >
                  <p>Install {pkg.provider} for the whole platform? It runs, and uses memory and CPU, until it's removed.</p>
                  <p>{cost.idle}</p>
                  {cost.peak && <p>{cost.peak}</p>}
                  {disk.stated && <p>Disk: {disk.stated}</p>}
                  {pkg.storage && <p>Space: {spaceText(pkg.storage)}</p>}
                  {pkg.storage?.warnings?.map((w) => <p key={w}>{w}</p>)}
                </ActionConfirm>
              )}
              {open?.pkg.provider === pkg.provider && open.kind === "remove" && (
                <DeleteConfirm
                  target={{ kind: "ProviderInstance", id: open.instance.metadata.id, name: pkg.provider }}
                  cascade={true}
                  noun="package"
                  note={pkg.removal ?? genericRemoval}
                  onDeleted={(approval) => (approval ? navigate(`/approvals/${enc(approval)}`) : done())}
                  onCancel={() => setOpen(undefined)}
                />
              )}

              {open?.pkg.provider === pkg.provider && open.kind === "settings" && (
                <FileRefreshForm
                  pkg={pkg}
                  onDone={() => {
                    setOpen(undefined);
                    packages.refresh();
                  }}
                  onCancel={() => setOpen(undefined)}
                />
              )}

              {!open && (
                <div className="form-actions">
                  {instance && fileRefresh(pkg.settings) && (
                    <Guarded allowed={canInstall} label="Change settings" reason="Your roles don't allow changing packages.">
                      <button type="button" className="button" onClick={() => setOpen({ kind: "settings", pkg })}>
                        Change settings
                      </button>
                    </Guarded>
                  )}
                  {instance ? (
                    <Guarded allowed={canRemove} label="Remove package" reason="Your roles don't allow removing packages.">
                      <button type="button" className="button" onClick={() => setOpen({ kind: "remove", pkg, instance })}>
                        Remove package
                      </button>
                    </Guarded>
                  ) : !pkg.available ? (
                    <Guarded allowed={false} label="Install package" reason="Not available in this version of Serendip yet.">
                      {null}
                    </Guarded>
                  ) : !installable ? (
                    <Guarded allowed={false} label="Install package" reason={sentence(pkg.notInstallable ?? "It can't be installed until its cost is measured")}>
                      {null}
                    </Guarded>
                  ) : (
                    // Installing creates a ProviderInstance: offered only
                    // to those who may (ui/DESIGN.md).
                    canInstall && (
                      <button type="button" className="button button--primary" onClick={() => setOpen({ kind: "install", pkg })}>
                        Install package
                      </button>
                    )
                  )}
                </div>
              )}
            </section>
          );
        })
      )}
      <ApiEquivalent request={{ method: "GET", path: "/v1/packages" }} />
    </>
  );
}
