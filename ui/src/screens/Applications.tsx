import { Suspense, useState, type FormEvent } from "react";
import { apiFetch, apiList, ApiError, isShown, NetworkError } from "../api/client";
import { FormFailure } from "../components/RequestError";
import type { Application, Component, Project } from "../api/types";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { ConditionsTable, SafeLink } from "../components/Data";
import { DeleteConfirm } from "../components/Delete";
import { Guarded } from "../components/Guarded";
import { SelectField, TextField } from "../components/Field";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { EmptyState, LoadingState } from "../components/States";
import { ReadyStatus } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { usePoll, useNow } from "../hooks/usePoll";
import { accessPath, action } from "../lib/permissions";
import { Link, navigate } from "../lib/router";
import { formatAge } from "../lib/time";
import { ApplicationAlerts } from "./Alerts";
import { ApplicationLogSearch } from "./Observability";
import { dnsLabelError, UpdatedLine } from "./common";
import { provenance } from "../lib/template";
import type { TemplateOrigin } from "../api/types";
import { templatesPath } from "./Templates";
import { lazyNamed } from "../lib/lazy";

// The cost and delivery views load on demand (RP-164).
const CostView = lazyNamed(() => import("./Costs").then((m) => m.CostView));
const ApplicationInsights = lazyNamed(() => import("./Insights").then((m) => m.ApplicationInsights));

export function ApplicationList() {
  const now = useNow();
  const apps = usePoll((s) => apiList<Application>("/v1/applications", s), 15_000, "applications");
  // An application has no owner, so creating one is decided at "/".
  const canCreate = usePermissions({}).can(action("Application", "write"));
  return (
    <>
      <PageHeader
        title="Applications"
        actions={
          <>
            <Link className="button" to={templatesPath}>
              Templates
            </Link>
            {canCreate && (
              <Link className="button button--primary" to="/applications/new">
                Create application
              </Link>
            )}
          </>
        }
        meta={<UpdatedLine at={apps.updatedAt} now={now} />}
      />
      {apps.error ? (
        <RequestError error={apps.error} what="applications" />
      ) : !apps.data ? (
        <LoadingState what="applications" />
      ) : apps.data.length === 0 ? (
        <EmptyState title="No applications yet" action={<Link to={templatesPath}>Start from a template</Link>}>
          An application groups the components you deploy together. Create one to start, or start from a template that makes one and its components for you.
        </EmptyState>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Status</th>
                <th scope="col">Created</th>
              </tr>
            </thead>
            <tbody>
              {apps.data.map((a) => (
                <tr key={a.metadata.id}>
                  <td>
                    <Link to={`/applications/${encodeURIComponent(a.metadata.id)}`}>{a.metadata.name}</Link>
                  </td>
                  <td>
                    <ReadyStatus conditions={a.status.conditions} />
                  </td>
                  <td>
                    <time dateTime={a.metadata.createdAt} title={a.metadata.createdAt}>
                      {formatAge(a.metadata.createdAt, now)}
                    </time>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}

export function NewApplication() {
  const [name, setName] = useState("");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  // An application in a Project deploys through its Environments (spec 020).
  const projects = usePoll((s) => apiList<Project>("/v1/projects", s), 60_000, "new-app-projects");
  const [project, setProject] = useState("");
  const nameError = touched ? dnsLabelError(name, "name") : undefined;
  const body = { metadata: project ? { name, ownerRefs: [{ kind: "Project", id: project }] } : { name }, spec: {} };

  async function submit(e: FormEvent) {
    e.preventDefault();
    setTouched(true);
    if (dnsLabelError(name, "name")) return;
    setBusy(true);
    setFailure(undefined);
    try {
      const created = await apiFetch<Application>("POST", "/v1/applications", body);
      navigate(`/applications/${encodeURIComponent(created.metadata.id)}`);
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }

  return (
    <>
      <PageHeader crumbs={[{ label: "Applications", to: "/applications" }]} title="Create application" />
      <form className="form" onSubmit={submit} noValidate>
        <TextField
          id="app-name"
          name="name"
          label="Name"
          hint="Lowercase letters, digits and hyphens, for example storefront."
          value={name}
          onChange={(e) => setName(e.target.value)}
          onBlur={() => setTouched(true)}
          {...(nameError ? { error: nameError } : {})}
          required
        />
        {(projects.data?.length ?? 0) > 0 && (
          <SelectField
            id="app-project"
            label="Project"
            hint="Its components deploy to the Project's Environments, along its pipeline."
            value={project}
            onChange={(e) => setProject(e.target.value)}
            options={[{ value: "", label: "None" }, ...projects.data!.map((p) => ({ value: p.metadata.id, label: p.metadata.name }))]}
          />
        )}
        {projects.data?.length === 0 && (
          <p className="field-hint">
            There are no projects yet, so this application can't deploy anywhere. <Link to="/projects/new">Create a project</Link> and its environments first.
          </p>
        )}
        {failure && <FormFailure error={failure} />}
        <div className="form-actions">
          <button className="button button--primary" type="submit" disabled={busy}>
            {busy ? "Creating…" : "Create application"}
          </button>
          <Link className="button" to="/applications">
            Cancel
          </Link>
        </div>
        <ApiEquivalent request={{ method: "POST", path: "/v1/applications", body }} />
      </form>
    </>
  );
}

export function ApplicationDetail({ id }: { id: string }) {
  const now = useNow();
  const app = usePoll((s) => apiFetch<Application>("GET", `/v1/applications/${encodeURIComponent(id)}`, undefined, s), 5_000, `app-${id}`);
  const comps = usePoll((s) => apiList<Component>(`/v1/components?ownerId=${encodeURIComponent(id)}`, s), 5_000, `app-comps-${id}`);
  const scope = { kind: "Application", id };
  const access = usePermissions(scope);
  const canCreate = access.can(action("Component", "write"));
  // Deleting an application takes everything it owns with it, so the
  // server also checks delete on each of those; this is only the first gate.
  const canDelete = access.can(action("Application", "delete"));
  const [deleting, setDeleting] = useState(false);

  if (app.error) return <RequestError error={app.error} what="application" action={<Link to="/applications">Back to applications</Link>} />;
  if (!app.data) return <LoadingState what="the application" />;
  const a = app.data;

  return (
    <>
      <PageHeader
        crumbs={[{ label: "Applications", to: "/applications" }]}
        title={a.metadata.name}
        status={
          <span role="status">
            <ReadyStatus conditions={a.status.conditions} />
          </span>
        }
        actions={
          <>
            <Link className="button" to={accessPath(scope)}>
              Access control (IAM)
            </Link>
            <Link className="button" to={`/applications/${encodeURIComponent(id)}/topology`}>
              Topology
            </Link>
            <Link className="button" to={`/secrets?owner=${encodeURIComponent(id)}`}>
              Secrets
            </Link>
            <Guarded allowed={canDelete} label="Delete application" reason="Your roles here don't allow deleting this application.">
              <button type="button" className="button" onClick={() => setDeleting(true)} disabled={deleting}>
                Delete application
              </button>
            </Guarded>
            {canCreate && (
              <Link className="button button--primary" to={`/applications/${encodeURIComponent(id)}/components/new`}>
                Create component
              </Link>
            )}
          </>
        }
        meta={<UpdatedLine at={app.updatedAt} now={now} />}
      />

      {a.spec.createdFrom && <Provenance origin={a.spec.createdFrom} />}

      {deleting && (
        <DeleteConfirm
          target={{ kind: "Application", id, name: a.metadata.name }}
          cascade
          onDeleted={(approval) => navigate(approval ? `/approvals/${encodeURIComponent(approval)}` : "/applications")}
          onCancel={() => setDeleting(false)}
        />
      )}

      <section className="section" aria-labelledby="app-components">
        <h2 id="app-components" className="section-title">
          Components
        </h2>
        {comps.error ? (
          <RequestError error={comps.error} what="components" />
        ) : !comps.data ? (
          <LoadingState what="components" />
        ) : comps.data.length === 0 ? (
          <EmptyState title="No components yet">A component runs one container image. Add one to deploy something.</EmptyState>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">Image</th>
                  <th scope="col">Status</th>
                  <th scope="col">Endpoint</th>
                </tr>
              </thead>
              <tbody>
                {comps.data.map((c) => (
                  <tr key={c.metadata.id}>
                    <td>
                      <Link to={`/applications/${encodeURIComponent(id)}/components/${encodeURIComponent(c.metadata.id)}`}>{c.metadata.name}</Link>
                    </td>
                    <td className="mono" translate="no">
                      {c.spec.image}
                    </td>
                    <td>
                      <ReadyStatus conditions={c.status.conditions} />
                    </td>
                    <td>{c.status.endpoints?.[0] ? <SafeLink href={c.status.endpoints[0].url} /> : "None"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <ApplicationLogSearch app={a} comps={comps.data} />
      <ApplicationAlerts app={a} comps={comps.data} />

      {/* Loaded on demand: only these wait for their chunk, not the page. */}
      <Suspense fallback={<LoadingState what="delivery and cost" />}>
        <ApplicationInsights id={id} />
        <CostView scope={`Application/${id}`} groupBy="deployment" id="app-cost" title="Cost this month, by Deployment" />
      </Suspense>

      <section className="section" aria-labelledby="app-conditions">
        <h2 id="app-conditions" className="section-title">
          Conditions
        </h2>
        <ConditionsTable conditions={a.status.conditions} now={now} />
      </section>

      <ApiEquivalent request={{ method: "GET", path: `/v1/applications/${id}` }} />
    </>
  );
}

/** Which template made the application; it stays after the template is deleted (spec 027). */
function Provenance({ origin }: { origin: TemplateOrigin }) {
  return (
    <p>
      <Link to={`${templatesPath}/${encodeURIComponent(origin.template)}`}>{provenance(origin)}</Link>
    </p>
  );
}
