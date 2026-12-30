import { useState } from "react";
import { apiFetch, apiList } from "../../api/client";
import type { Application, Component, DependenciesView } from "../../api/types";
import { DeleteConfirm } from "../../components/Delete";
import { DeleteSection, NameForm } from "../../components/Settings";
import { PageHeader } from "../../components/Shell";
import { usePermissions } from "../../hooks/usePermissions";
import { usePoll } from "../../hooks/usePoll";
import { action } from "../../lib/permissions";
import { navigate } from "../../lib/router";
import { dnsLabelError } from "../common";
import { useOverview } from "./data";

const enc = encodeURIComponent;

/** Deleting an app: from its settings, or from its page when it's in no Project. */
export function useAppDelete(project: string | undefined, app: Application, comp: Component) {
  const { id, name } = comp.metadata;
  const [asking, setAsking] = useState(false);
  const callers = useCallers(app.metadata.id, id);
  const allowed = usePermissions({ kind: "Component", id }).can(action("Component", "delete"));
  const dialog = asking && (
    <DeleteConfirm
      target={{ kind: "Component", id, name }}
      cascade
      noun="app"
      warning={callers.length > 0 && <p>{`${callers.join(", ")} ${callers.length === 1 ? "calls" : "call"} it, and will stop getting an answer.`}</p>}
      onDeleted={(approval) => navigate(approval ? `/approvals/${enc(approval)}` : project ? `/projects/${enc(project)}` : `/applications/${enc(app.metadata.id)}`)}
      onCancel={() => setAsking(false)}
    />
  );
  return { allowed, ask: () => setAsking(true), dialog, reason: "Your roles here don't allow deleting this app." };
}

/** An app's settings (spec 035 item 55): its name, and deleting it. What it runs with is beside this, under Configuration. */
export function AppSettings({ project, app, comp, onSaved }: { project: string; app: Application; comp: Component; onSaved: () => void }) {
  const id = comp.metadata.id;
  const overview = useOverview(project);
  const canWrite = usePermissions({ kind: "Component", id }).can(action("Component", "write"));
  const remove = useAppDelete(project, app, comp);
  const others = overview.data?.components.filter((c) => c.id !== id && c.application === app.metadata.id) ?? [];
  return (
    <>
      <PageHeader title="App settings" />
      <NameForm
        key={comp.metadata.name}
        of={comp}
        path={`/v1/components/${enc(id)}`}
        problem={(name) => dnsLabelError(name, "name") ?? (others.some((c) => c.name === name) ? `There's already an app named ${name} here.` : undefined)}
        hint="Nothing restarts. Its address gets the new name; the old one keeps working."
        allowed={canWrite}
        onSaved={() => {
          onSaved();
          overview.refresh();
        }}
      />
      <DeleteSection what="app" allowed={remove.allowed} reason={remove.reason} onAsk={remove.ask}>
        It's removed from every environment.
      </DeleteSection>
      {remove.dialog}
    </>
  );
}

/** The apps that stop getting an answer once this one is gone. */
function useCallers(appId: string, id: string): string[] {
  const deps = usePoll((s) => apiFetch<Partial<DependenciesView>>("GET", `/v1/components/${enc(id)}/dependencies`, undefined, s), 15_000, `deps-${id}`);
  const calledBy = [...new Set((deps.data?.calledBy ?? []).map((l) => l.from))];
  const comps = usePoll((s) => (calledBy.length > 0 ? apiList<Component>(`/v1/components?ownerId=${enc(appId)}`, s) : Promise.resolve([])), 30_000, `deps-comps-${appId}-${calledBy.length > 0}`);
  return calledBy.map((cid) => comps.data?.find((c) => c.metadata.id === cid)?.metadata.name ?? cid);
}
