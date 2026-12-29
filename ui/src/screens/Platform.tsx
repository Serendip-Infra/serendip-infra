import { useState } from "react";
import { apiFetch, apiList } from "../api/client";
import type { JSONSchema, NetworkFacts, Package, PlatformComponent, PlatformView, ProviderInstance, Readiness, Requirements } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { KeyValueList } from "../components/Data";
import { TextField } from "../components/Field";
import { DeleteConfirm } from "../components/Delete";
import { DialogForm } from "../components/DialogForm";
import { Guarded } from "../components/Guarded";
import { More } from "../components/Menu";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { StatusText } from "../components/Status";
import { listPackages } from "../hooks/useOptional";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll, useNow } from "../hooks/usePoll";
import { availability, availabilityWords } from "../lib/health";
import { action } from "../lib/permissions";
import { Link, navigate } from "../lib/router";
import { schemaFields } from "../lib/schemaForm";
import { packageLine, packageNames, sentence, serviceName } from "../lib/packages";
import { fileRefresh, intervalShapeOK } from "../lib/secretFiles";
import { formatAge } from "../lib/time";
import { spaceText } from "../lib/volumes";
import { notAvailableReason, unavailableFor } from "../lib/networking";
import { Failure, useWrite } from "./common";
import { NotAvailable } from "./Networking";
import { DefaultProviders } from "./DefaultProviders";
import { splitUnavailable } from "./Observability";
import { SettingsTabs } from "./SettingsTabs";
import { scrollable } from "../lib/scrollable";

const enc = encodeURIComponent;

/** A schema's settings in words: "replicas, resources.limits.cpu (optional)". */
function settings(schema: JSONSchema | undefined): string {
  const fields = schemaFields(schema);
  if (fields.length === 0) return "None";
  return fields.map((f) => `${f.path}${f.required ? "" : " (optional)"}`).join(", ");
}

function PlatformItems({ items, title, empty, traits }: { items: PlatformComponent[]; title: string; empty: string; traits: boolean }) {
  return (
    <Expand title={`${title} (${items.length})`}>
      {items.length === 0 ? (
        <p>{empty}</p>
      ) : (
        items.map((t) => (
          <div key={t.name} className="rows">
            <h3 className="subsection-title mono" translate="no">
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
    </Expand>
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
        Network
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
              ["Network plugin", f.plugin === "unknown" ? "Unknown" : `${f.plugin}${f.version ? ` ${f.version}` : ""}`],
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

/** A service's name as people say it: "container-runtime" is "Container runtime". */

/** The services Serendip needs, worst first: what Home's "isn't ready" leads to. */
function Services() {
  const readiness = usePoll((s) => apiFetch<Readiness>("GET", "/v1/readiness", undefined, s), 10_000, "pf-services");
  if (readiness.error) return <RequestError error={readiness.error} what="the platform's services" />;
  if (!readiness.data) return <LoadingState what="the platform's services" />;
  const rows = Object.entries(readiness.data)
    .map(([name, r]) => ({ name, r, state: availability(r) }))
    .filter((x) => x.state !== "notInstalled" && x.state !== "unavailable")
    .sort((a, b) => Number(a.r.ready) - Number(b.r.ready) || a.name.localeCompare(b.name));
  if (rows.length === 0) return <EmptyState title="Serendip has no cluster">Only the API works. Set SERENDIP_KUBECONFIG to run apps.</EmptyState>;
  return (
    <div className="table-wrap" ref={scrollable}>
      <table className="table" aria-label="Services">
        <thead>
          <tr>
            <th scope="col">Service</th>
            <th scope="col">State</th>
            <th scope="col">What it says</th>
          </tr>
        </thead>
        <tbody>
          {rows.map(({ name, r, state }) => (
            <tr key={name}>
              <td>{serviceName(name)}</td>
              <td>
                <StatusText kind={availabilityWords[state].kind}>{availabilityWords[state].word}</StatusText>
              </td>
              <td>
                {state === "notSetUp" ? (
                  <>
                    Optional. Connect a model in <Link to="/settings/ai">AI settings</Link>.
                  </>
                ) : state === "ready" || !r.message ? (
                  ""
                ) : (
                  sentence(r.message)
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** PlatformPage (Settings, Platform): the services, where apps run, the network, and the types and traits installed. Read-only. */
export function PlatformPage() {
  const now = useNow();
  const platform = usePoll((s) => apiFetch<PlatformView>("GET", "/v1/platform", undefined, s), 30_000, "platform");
  const notReady = platform.data?.runtimes.filter((r) => !r.ready) ?? [];
  return (
    <>
      <PageHeader crumbs={[{ label: "Settings", to: "/settings/notifications" }]} title="Platform" />
      <SettingsTabs current="platform" />
      <Services />
      <NetworkLayer now={now} />
      <section className="section" aria-labelledby="pf-apps">
        <h2 id="pf-apps" className="section-title">
          Running apps
        </h2>
        {platform.error ? (
          <RequestError error={platform.error} what="the platform" />
        ) : !platform.data ? (
          <LoadingState what="the platform" />
        ) : (
          <>
            <KeyValueList
              items={[
                [
                  "Where apps run",
                  platform.data.runtimes.length === 0 ? (
                    <StatusText kind="warn">Nowhere yet</StatusText>
                  ) : notReady.length === 0 ? (
                    <StatusText kind="ok">{platform.data.runtimes.map((r) => r.name).join(", ")}</StatusText>
                  ) : (
                    <StatusText kind="warn">{notReady.map((r) => `${r.name} isn't ready${r.message ? `: ${r.message}` : ""}`).join("; ")}</StatusText>
                  ),
                ],
              ]}
            />
            <PlatformItems items={platform.data.componentTypes} title="App types" empty="None installed." traits={false} />
            <PlatformItems items={platform.data.traits} title="Traits" empty="None installed." traits />
          </>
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
  if (!r) return { idle: "Not measured yet, so there's no number to show." };
  const busy = pkg.capability === "build" ? "While a build runs" : "At its peak";
  return {
    idle: `Idle: ${r.idleMemoryMiB} MiB of memory and ${cores(r.idleCPUMillicores)}.`,
    peak: `${busy}: up to ${r.peakMemoryMiB} MiB of memory and ${cores(r.peakCPUMillicores)}.`,
    source: `Measured on ${r.measuredOn} (${r.results}).`,
  };
}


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

const genericRemoval = "What it stored is deleted, and features that need it stop working.";

/** A package's name as people say it; the rest go by their own. */
const packageName = (pkg: Package) => packageNames[pkg.capability] ?? pkg.provider;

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
          ? `On: a changed value reaches mounted files within ${r.pollInterval}, plus about 90s${note}.`
          : `Off: a mounted file keeps its value until its app restarts${note}.`,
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
  function submit() {
    setSubmitted(true);
    if (!intervalShapeOK(interval)) return;
    void w.run("PUT", path, body, onDone);
  }
  return (
    <DialogForm
      title={`Settings of ${packageName(pkg)}`}
      submit="Save settings"
      busyLabel="Saving…"
      busy={w.busy}
      failure={w.failure && <Failure error={w.failure} what="The settings weren't saved." />}
      request={{ method: "PUT", path, body }}
      onSubmit={submit}
      onCancel={onCancel}
    >
      <div className="field">
        <label className="checkbox">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} aria-describedby="refresh-hint" />
          Refresh mounted files
        </label>
        <span id="refresh-hint" className="field-hint">
          Off, a mounted file keeps its value until its app restarts.
        </span>
      </div>
      <TextField
        id="refresh-interval"
        label="Read values again every"
        mono
        hint="From 1m to 1h. A change arrives within this, plus about 90s."
        value={interval}
        onChange={(e) => setInterval_(e.target.value)}
        disabled={!enabled}
        {...(intervalError ? { error: intervalError } : {})}
      />
      <p className="field-hint">No app restarts, and files already mounted stay.</p>
    </DialogForm>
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

  const all = packages.data ?? [];
  const isInstalled = (p: Package) => instances.data?.some((i) => i.spec.providerId === p.provider) ?? false;
  const groups = [
    { title: "Installed", list: all.filter(isInstalled) },
    { title: "Available", list: all.filter((p) => !isInstalled(p)) },
  ].filter((g) => g.list.length > 0);
  const o = open?.pkg;
  const cost = o && costWords(o);
  const disk = o && diskWords(o, now);

  return (
    <>
      <PageHeader title="Packages" meta="Optional parts of Serendip. Each uses memory and CPU while it's installed." />
      {packages.error ? (
        <RequestError error={packages.error} what="packages" />
      ) : instances.error ? (
        <RequestError error={instances.error} what="installed packages" />
      ) : !packages.data || !instances.data ? (
        <LoadingState what="packages" />
      ) : all.length === 0 ? (
        <EmptyState title="No packages">This server offers no optional packages.</EmptyState>
      ) : (
        groups.map((g) => (
          <section key={g.title} className="section" aria-labelledby={`pkgs-${g.title}`}>
            <h2 id={`pkgs-${g.title}`} className="section-title">
              {g.title}
            </h2>
            {g.list.map((pkg) => (
              <PackageRow
                key={pkg.provider}
                pkg={pkg}
                now={now}
                instance={instances.data!.find((i) => i.spec.providerId === pkg.provider)}
                readiness={readiness.data?.[pkg.capability]}
                canInstall={canInstall}
                canRemove={canRemove}
                onOpen={setOpen}
              />
            ))}
          </section>
        ))
      )}
      {open?.kind === "install" && (
        <ActionConfirm<ProviderInstance>
          label={`Install ${packageName(open.pkg)}`}
          request={{ method: "POST", path: "/v1/provider-instances", body: { metadata: { name: open.pkg.provider }, spec: { capabilityId: open.pkg.capability, providerId: open.pkg.provider } } }}
          confirm="Install package"
          busyLabel="Installing…"
          onDone={done}
          onCancel={() => setOpen(undefined)}
        >
          <p>It's installed for the whole platform, and uses this until it's removed:</p>
          <KeyValueList
            items={[
              ["Cost", <CostText cost={cost!} />],
              ...(disk?.stated ? [["Disk", disk.stated] as [string, string]] : []),
              ...(open.pkg.storage ? [["Space", spaceText(open.pkg.storage)] as [string, string]] : []),
            ]}
          />
          {open.pkg.storage?.warnings?.map((w) => (
            <Notice key={w}>
              <p>{w}</p>
            </Notice>
          ))}
        </ActionConfirm>
      )}
      {open?.kind === "remove" && (
        <DeleteConfirm
          target={{ kind: "ProviderInstance", id: open.instance.metadata.id, name: open.pkg.provider }}
          cascade={true}
          noun="package"
          note={open.pkg.removal ?? genericRemoval}
          onDeleted={(approval) => (approval ? navigate(`/approvals/${enc(approval)}`) : done())}
          onCancel={() => setOpen(undefined)}
        />
      )}
      {open?.kind === "settings" && (
        <FileRefreshForm
          pkg={open.pkg}
          onDone={() => {
            setOpen(undefined);
            packages.refresh();
          }}
          onCancel={() => setOpen(undefined)}
        />
      )}
      <DefaultProviders canChange={access.can(action("Capability", "write"))} />
      <ApiEquivalent request={{ method: "GET", path: "/v1/packages" }} />
    </>
  );
}

function CostText({ cost }: { cost: ReturnType<typeof costWords> }) {
  return (
    <>
      <span>{cost.idle}</span>
      {cost.peak && (
        <>
          <br />
          <span>{cost.peak}</span>
        </>
      )}
    </>
  );
}

/** One package: what it's for, what it costs and its one action. The rest opens in place. */
function PackageRow({
  pkg,
  now,
  instance,
  readiness,
  canInstall,
  canRemove,
  onOpen,
}: {
  pkg: Package;
  now: Date;
  instance: ProviderInstance | undefined;
  readiness: Readiness[string] | undefined;
  canInstall: boolean | undefined;
  canRemove: boolean | undefined;
  onOpen: (o: Open) => void;
}) {
  const { kind, word } = availabilityWords[availability(readiness)];
  const cost = costWords(pkg);
  const disk = diskWords(pkg, now);
  // Servers before spec 022 don't send installable: available alone decided.
  const installable = pkg.installable ?? pkg.available;
  const why = !pkg.available ? "Not available in this version of Serendip yet." : !installable ? sentence(pkg.notInstallable ?? "It can't be installed until its cost is measured") : "Your roles don't allow installing packages.";
  const users = usersWords(pkg);
  return (
    <section className="panel rows" aria-labelledby={`pkg-${pkg.provider}`}>
      <div className="card-head">
        <h3 id={`pkg-${pkg.provider}`} className="subsection-title">
          {packageName(pkg)}
        </h3>
        {instance && <StatusText kind={kind}>{word}</StatusText>}
        <div className="page-actions">
          {instance ? (
            <More
              of={packageName(pkg)}
              items={[
                ...(fileRefresh(pkg.settings) ? [{ label: "Change settings", onSelect: () => onOpen({ kind: "settings", pkg }), reason: canInstall ? undefined : "Your roles don't allow changing packages." }] : []),
                { label: "Remove package", danger: true, onSelect: () => onOpen({ kind: "remove", pkg, instance }), reason: canRemove ? undefined : "Your roles don't allow removing packages." },
              ]}
            />
          ) : (
            <Guarded allowed={pkg.available && installable ? canInstall : false} label="Install package" reason={why}>
              <button type="button" className="button" aria-label={`Install package: ${packageName(pkg)}`} onClick={() => onOpen({ kind: "install", pkg })}>
                Install package
              </button>
            </Guarded>
          )}
        </div>
      </div>
      <p>{packageLine(pkg.capability, pkg.description)}</p>
      {instance && kind !== "ok" && readiness?.message && <p>{readiness.message}</p>}
      <p className="field-hint">{cost.idle}</p>
      {disk.inUse && <p className="field-hint">Disk in use: {disk.inUse}</p>}
      <Expand title={`About ${packageName(pkg)}`}>
        <KeyValueList
          items={[
            ["Package", <span className="mono">{pkg.provider}</span>],
            ...(pkg.description && packageLine(pkg.capability, pkg.description) !== sentence(pkg.description) ? [["What it does", sentence(pkg.description)] as [string, string]] : []),
            ...(cost.peak ? [["At its busiest", cost.peak] as [string, string]] : []),
            ...(disk.stated ? [["Disk", disk.stated] as [string, string]] : []),
            ...(pkg.storage ? [["Space", spaceText(pkg.storage)] as [string, string]] : []),
            ...(pkg.storageError ? [["Space", `Couldn't be read: ${pkg.storageError}`] as [string, string]] : []),
            ...(pkg.storage?.warnings?.length
              ? [
                  [
                    "About your machines",
                    <ul>
                      {pkg.storage.warnings.map((w) => (
                        <li key={w}>{w}</li>
                      ))}
                    </ul>,
                  ] as [string, React.ReactNode],
                ]
              : []),
            ...(pkg.requirements?.note ? [["How it fits", pkg.requirements.note] as [string, string]] : []),
            ...settingsItems(pkg, instance !== undefined),
            ...(users ? [["Used by", users] as [string, string]] : []),
            ["Removing it", pkg.removal ?? genericRemoval],
            ...(cost.source ? [["Measured", cost.source] as [string, string]] : []),
          ]}
        />
      </Expand>
    </section>
  );
}
