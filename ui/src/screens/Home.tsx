import { ApiError, apiFetch, apiList, apiPage } from "../api/client";
import type { CertificatesView } from "../api/https";
import type { Alert, Application, Approval, AvailabilityAnswer, CapabilityReadiness, Component, CostAnswer, Deployment, Environment, Incident, NodeResource, Project, Readiness } from "../api/types";
import { Needs } from "../components/Needs";
import { ProjectCards } from "../components/ProjectCards";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand } from "../components/Small";
import { EmptyState, LoadingState } from "../components/States";
import { StatusText } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll, type Poll } from "../hooks/usePoll";
import { listPage, needs } from "../lib/attention";
import { availability, availabilityWords } from "../lib/health";
import { money } from "../lib/money";
import { healthWords, isMember } from "../lib/nodes";
import { action } from "../lib/permissions";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";
import { topologySentence } from "../lib/topology";
import { scrollable } from "../lib/scrollable";

/** Refused means "not yours to see", which isn't a gap in what was checked. */
const failed = (p: Poll<unknown>) => p.error !== undefined && !(p.error instanceof ApiError && p.error.status === 403);

/** Home answers one question: does anything need me? Then the caller's Projects, then the platform in four facts. */
export function Home() {
  const now = useNow();
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 15_000, "home-projects");
  const envs = usePoll((s) => apiList<Environment>("/v1/environments", s), 30_000, "home-envs");
  const apps = usePoll((s) => apiList<Application>("/v1/applications", s), 30_000, "home-apps");
  const comps = usePoll((s) => apiList<Component>("/v1/components", s), 30_000, "home-comps");
  const deployments = usePoll((s) => apiList<Deployment>("/v1/deployments", s), 15_000, "home-deployments");
  const incidents = usePoll((s) => apiList<Incident>(`/v1/incidents?limit=${listPage}`, s), 30_000, "home-incidents");
  const alerts = usePoll((s) => apiList<Alert>(`/v1/alerts?state=firing&limit=${listPage}`, s), 30_000, "home-alerts");
  const certs = usePoll((s) => apiFetch<CertificatesView>("GET", "/v1/platform/certificates", undefined, s), 60_000, "home-certificates");
  const approvals = usePoll((s) => apiPage<Approval>("/v1/approvals?phase=Pending&limit=100", s), 30_000, "home-approvals");
  const nodes = usePoll((s) => apiList<NodeResource>("/v1/nodes", s), 60_000, "home-nodes");
  const readiness = usePoll((s) => apiFetch<Readiness>("GET", "/v1/readiness", undefined, s), 15_000, "home-readiness");
  const avail = usePoll((s) => apiFetch<AvailabilityAnswer>("GET", "/v1/availability", undefined, s), 60_000, "home-availability");
  const canCreate = usePermissions({}).can(action("Project", "write"));

  const asked: Array<[string, Poll<unknown>]> = [
    ["projects", projects],
    ["environments", envs],
    ["apps", deployments],
    ["incidents", incidents],
    ["alerts", alerts],
    ["approvals", approvals],
    ["machines", nodes],
    ["platform services", readiness],
    ["backups", avail],
    ["certificates", certs],
  ];
  const loading = asked.some(([, p]) => p.data === undefined && p.error === undefined);
  const unchecked = asked.filter(([, p]) => failed(p)).map(([what]) => what);
  const found = needs({
    projects: projects.data, envs: envs.data, apps: apps.data, comps: comps.data, deployments: deployments.data, incidents: incidents.data, alerts: alerts.data, certificates: certs.data,
    approvals: approvals.data, nodes: nodes.data, readiness: readiness.data, availability: avail.data,
  });
  const fresh = projects.data?.length === 0 && envs.data?.length === 0;
  const title = loading
    ? "Home"
    : found.length > 0
      ? found.length === 1 ? "One thing needs you" : `${found.length} things need you`
      : unchecked.length > 0
        ? "Not everything could be checked"
        : fresh ? "Welcome to Serendip" : "All good";
  const create = canCreate && (
    <Link className="button button--primary" to="/projects/new">
      New project
    </Link>
  );

  return (
    <>
      <PageHeader title={title} actions={fresh ? undefined : create} />
      {loading && found.length === 0 && <LoadingState what="what needs you" rows={2} />}
      <Needs items={found} now={now} />
      {!loading && unchecked.length > 0 && <p className="page-meta">Couldn't check: {unchecked.join(", ")}. Trying again.</p>}

      <section className="section" aria-labelledby="home-projects">
        <h2 id="home-projects" className="section-title">
          Projects
        </h2>
        {projects.data === undefined && projects.error ? (
          <RequestError error={projects.error} what="projects" />
        ) : projects.data === undefined || (envs.data === undefined && !envs.error) ? (
          <LoadingState what="projects" rows={2} />
        ) : fresh ? (
          <EmptyState title="No projects yet" action={create || undefined}>
            A project holds apps and the environments they run in.
          </EmptyState>
        ) : (
          <ProjectCards projects={projects.data} envs={envs.data ?? []} deployments={deployments.data} />
        )}
      </section>

      <Platform nodes={nodes.data} backup={avail.data} readiness={readiness.data} now={now} />
    </>
  );
}

/** The platform's essentials. What the caller may not read isn't mentioned. */
function Platform({ nodes, backup, readiness, now }: { nodes: NodeResource[] | undefined; backup: AvailabilityAnswer | undefined; readiness: Readiness | undefined; now: Date }) {
  const costs = usePoll((s) => apiFetch<CostAnswer>("GET", "/v1/costs?scope=%2F", undefined, s), 300_000, "home-costs");
  if (!nodes && !backup && !readiness) return null;
  const members = Array.isArray(nodes) ? nodes.filter(isMember) : undefined;
  const well = members?.filter((n) => healthWords(n).kind === "ok").length ?? 0;
  const own = backup?.platformBackup;
  const services = Object.entries(readiness ?? {});
  return (
    <section className="section" aria-labelledby="home-platform">
      <h2 id="home-platform" className="section-title">
        Platform
      </h2>
      <dl className="facts">
        {members && (
          <div>
            <dt>Machines</dt>
            <dd>
              <Link to="/nodes">{members.length === 0 ? "None registered" : well === members.length ? `${well}, healthy` : `${well} of ${members.length} healthy`}</Link>
            </dd>
          </div>
        )}
        {own && (
          <div>
            <dt>Serendip's last backup</dt>
            <dd>
              <Link to="/backup">{own.lastGood ? formatAge(own.lastGood, now) : "Never"}</Link>
            </dd>
          </div>
        )}
        {costs.data?.cost && (
          <div>
            <dt>Cost this month</dt>
            <dd>
              <Link to="/costs">
                {costs.data.cost.partial ? "At least " : ""}
                {money(costs.data.cost.amount, costs.data.currency)}
              </Link>
            </dd>
          </div>
        )}
      </dl>
      {members && <p className="page-meta">{topologySentence(members.length)}</p>}
      {services.length > 0 && (
        <Expand title={`Platform services: ${services.filter(([, r]) => r.ready).length} of ${services.length} ready`}>
          <div className="table-wrap" ref={scrollable}>
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Service</th>
                  <th scope="col">Status</th>
                  <th scope="col">Detail</th>
                  <th scope="col">Since</th>
                </tr>
              </thead>
              <tbody>
                {services.map(([name, r]) => (
                  <tr key={name}>
                    <td>{name}</td>
                    <td>
                      <ServiceStatus r={r} />
                    </td>
                    <td>{r.message || r.reason}</td>
                    <td>
                      <time dateTime={r.since} title={r.since}>
                        {formatAge(r.since, now)}
                      </time>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Expand>
      )}
    </section>
  );
}

// Optional services (packages, spec 020) say why they aren't ready in their
// own words: not installed isn't "in progress".
const packageReasons = new Set(["NotInstalled", "Installing", "InstallFailed", "Unavailable", "noRunner"]);

function ServiceStatus({ r }: { r: CapabilityReadiness }) {
  if (!r.ready && packageReasons.has(r.reason)) {
    const { kind, word } = availabilityWords[availability(r)];
    return <StatusText kind={kind}>{word}</StatusText>;
  }
  return <StatusText kind={r.ready ? "ok" : r.reason === "SetupFailed" ? "error" : "progress"}>{r.ready ? "Ready" : "Not ready"}</StatusText>;
}
