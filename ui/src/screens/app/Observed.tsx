import { useState, type ReactNode } from "react";
import type { Application, Component } from "../../api/types";
import { AvailabilityGate } from "../../components/Availability";
import { RequestError } from "../../components/RequestError";
import { PageHeader } from "../../components/Shell";
import { EnvironmentName } from "../../components/Small";
import { EmptyState, LoadingState } from "../../components/States";
import { useOptional } from "../../hooks/useOptional";
import { usePermissions } from "../../hooks/usePermissions";
import { availability } from "../../lib/health";
import { readTraces } from "../../lib/networking";
import { Link, navigate } from "../../lib/router";
import { FlowsSection, TracesSection } from "../Networking";
import { MetricsSection, RangeField, readObservability } from "../Observability";
import { appPath, inEnv, useOverview } from "./data";

/** One place an app runs. */
export interface Place {
  /** The Deployment. */
  id: string;
  env: { id: string; name: string; production?: boolean | undefined };
}
export interface ObservedProps {
  project: string;
  app: Application;
  comp: Component;
  env: string | undefined;
  /** The trace that's open. */
  item?: string | undefined;
}

/**
 * Observed is a page about what an app does in one environment: the menu's
 * switch says which. With "All environments" and more than one to look at,
 * the first is shown and the others are a click away, which moves the switch.
 */
export function Observed({ title, section, project, app, comp, env, actions, children }: ObservedProps & { title: string; section: string; actions?: ReactNode; children: (at: Place) => ReactNode }) {
  const o = useOverview(project);
  const page = appPath(project, app.metadata.id, comp.metadata.id, section);
  if (!o.data)
    return (
      <>
        <PageHeader title={title} />
        {o.error ? <RequestError error={o.error} what="where it runs" /> : <LoadingState what="where it runs" />}
      </>
    );
  const places = o.data.environments.flatMap((e): Place[] => {
    const d = o.data!.deployments.find((x) => x.component === comp.metadata.id && x.environment === e.id);
    return d ? [{ id: d.id, env: e }] : [];
  });
  const at = env ? places.find((p) => p.env.id === env) : places[0];
  if (!at) {
    const name = o.data.environments.find((e) => e.id === env)?.name;
    return (
      <>
        <PageHeader title={title} />
        <EmptyState title={name ? `Not running in ${name}` : "Not running anywhere yet"} action={<Link to={appPath(project, app.metadata.id, comp.metadata.id, "deployments")}>Deployments</Link>} />
      </>
    );
  }
  const others = env ? [] : places.filter((p) => p !== at);
  return (
    <>
      <PageHeader
        title={title}
        actions={actions}
        meta={
          <>
            In <EnvironmentName {...at.env} />
            {others.map((p, i) => (
              <span key={p.id}>
                {i === 0 ? ". See " : ", "}
                <Link to={inEnv(page, p.env.id)}>{p.env.name}</Link>
              </span>
            ))}
          </>
        }
      />
      {children(at)}
    </>
  );
}

/** What needs the observability package: the page once it's ready, or why not. */
export function NeedsPackage({ what, title, children }: { what: string; title: string; children: ReactNode }) {
  const opt = useOptional("observability");
  if (!opt.loaded) return <LoadingState what="package availability" />;
  if (availability(opt.readiness) === "ready") return <>{children}</>;
  return <AvailabilityGate title={title} id="needs-package" readiness={opt.readiness} packageName={opt.packageName} what={what} />;
}

function useCan(at: Place) {
  return usePermissions({ kind: "Deployment", id: at.id });
}

export function MetricsPage(p: ObservedProps) {
  return (
    <Observed {...p} title="Metrics" section="metrics">
      {(at) => (
        <NeedsPackage title="CPU, memory and requests" what="metrics">
          <MetricsAt key={at.id} at={at} />
        </NeedsPackage>
      )}
    </Observed>
  );
}
function MetricsAt({ at }: { at: Place }) {
  const [range, setRange] = useState("1h");
  return <MetricsSection id={at.id} range={range} allowed={useCan(at).can(readObservability)} filters={<RangeField id="obs-range" value={range} onChange={setRange} />} />;
}

export function NetworkPage(p: ObservedProps) {
  return (
    <Observed {...p} title="Network" section="network">
      {(at) => (
        <NeedsPackage title="Connections" what="connections">
          <NetworkAt key={at.id} at={at} />
        </NeedsPackage>
      )}
    </Observed>
  );
}
function NetworkAt({ at }: { at: Place }) {
  const [range, setRange] = useState("1h");
  return <FlowsSection id={at.id} envId={at.env.id} range={range} allowed={useCan(at).can(readObservability)} filters={<RangeField id="obs-range" value={range} onChange={setRange} />} />;
}

export function TracesPage(p: ObservedProps) {
  const page = appPath(p.project, p.app.metadata.id, p.comp.metadata.id, "traces");
  return (
    <Observed {...p} title="Traces" section="traces">
      {(at) => <TracesAt key={at.id} at={at} item={p.item} onOpen={(t) => navigate(t ? `${inEnv(page, at.env.id)}&item=${encodeURIComponent(t)}` : inEnv(page, at.env.id))} />}
    </Observed>
  );
}
function TracesAt({ at, item, onOpen }: { at: Place; item: string | undefined; onOpen: (t: string | undefined) => void }) {
  const [range, setRange] = useState("1h");
  return <TracesSection id={at.id} range={range} allowed={useCan(at).can(readTraces)} open={item} onOpen={onOpen} filters={<RangeField id="obs-range" value={range} onChange={setRange} />} />;
}
