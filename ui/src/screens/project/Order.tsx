import { useState, type FormEvent, type ReactNode } from "react";
import { apiFetch, apiList, ApiError, isShown, NetworkError } from "../../api/client";
import type { Environment, Project, PromotionPath } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { Dialog } from "../../components/Dialog";
import { OrderList, type Ordered } from "../../components/OrderList";
import { FormFailure } from "../../components/RequestError";
import { say, Segmented } from "../../components/Small";
import { usePermissions } from "../../hooks/usePermissions";
import { action } from "../../lib/permissions";
import { orderEnvironments } from "../../lib/pipeline";
import { inARow, orderOf, orderProblem, pathsOf, rowsOf, saveOrder } from "../../lib/promotion";

/**
 * OrderForm changes the order versions move through a Project's
 * environments: in Settings, and in a dialog from an app that can't get
 * somewhere. Nothing is sent before Save.
 */
export function OrderForm({ project, envs, canSave, onSaved, onCancel, actions }: { project: Project; envs: Environment[]; canSave: boolean; onSaved: () => void; /** It's in a dialog, which this closes. */ onCancel?: () => void; actions?: (env: Environment) => ReactNode }) {
  const arranged = orderEnvironments(project.spec.pipeline, envs).map(({ env }) => env);
  const ids = arranged.map((e) => e.metadata.id);
  const saved = orderOf(project.spec.pipeline, envs);
  const before: Ordered = { order: saved, rows: rowsOf(saved, ids) };
  const had = (project.spec.pipeline?.paths ?? []).length > 0;
  const [changed, setChanged] = useState<Ordered | "free">();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const nameOf = (id: string) => envs.find((e) => e.metadata.id === id)?.metadata.name ?? "another environment";
  const free = changed === undefined ? !had : changed === "free";
  const value = changed === "free" || free ? undefined : (changed ?? before);
  const same = (o: Ordered) => had && o.rows.join() === before.rows.join() && ids.every((id) => (o.order[id] ?? []).join() === (saved[id] ?? []).join());
  const dirty = changed !== undefined && (changed === "free" ? had : !same(changed));
  const problem = dirty && value ? orderProblem(value.order, nameOf) : undefined;
  const paths = (now: PromotionPath[] | undefined) => (value ? pathsOf(value.order, now, value.rows) : []);
  // With no order yet, one to start from: production last.
  const suggested = [...arranged.filter((e) => !e.spec.production), ...arranged.filter((e) => e.spec.production)].map((e) => e.metadata.id);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!dirty || problem) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await saveOrder(project.metadata.id, paths);
      say("Order saved");
      onSaved();
    } catch (err) {
      if (isShown(err)) setFailure(err);
    }
    setBusy(false);
  }

  return (
    <form className="form" onSubmit={submit} aria-label="Promotion order">
      {canSave && !onCancel && envs.length > 1 && (
        <>
          <Segmented
            label="Versions move"
            value={free ? "free" : "order"}
            onChange={(v) => setChanged(v === "free" ? "free" : had ? undefined : { order: inARow(suggested), rows: suggested })}
            options={[
              { value: "order", label: "In an order" },
              { value: "free", label: "Between any environments" },
            ]}
          />
          {free && <p className="field-hint">Every environment also takes new versions directly, production too.</p>}
        </>
      )}
      <OrderList
        items={arranged.map((e) => ({ id: e.metadata.id, name: e.metadata.name, production: e.spec.production }))}
        value={value}
        onChange={canSave ? setChanged : undefined}
        disabled={busy}
        actions={actions && ((id) => actions(envs.find((e) => e.metadata.id === id)!))}
      />
      {problem && (
        <p className="field-error" role="alert">
          {problem}
        </p>
      )}
      {failure && <FormFailure error={failure} />}
      {(dirty || onCancel) && (
        <>
          <div className="form-actions">
            <button type="button" className="button" disabled={busy} onClick={() => (onCancel ? onCancel() : setChanged(undefined))}>
              {onCancel ? "Cancel" : "Undo"}
            </button>
            <button className="button button--primary" type="submit" disabled={busy || !dirty || problem !== undefined}>
              {busy ? "Saving…" : "Save order"}
            </button>
          </div>
          <ApiEquivalent request={{ method: "PUT", path: `/v1/projects/${project.metadata.id}`, body: { metadata: project.metadata, spec: { ...project.spec, pipeline: { paths: paths(project.spec.pipeline?.paths) } } } }} />
        </>
      )}
    </form>
  );
}

/** Changing the order from a page that needs it changed. It reads the Project when asked. */
export function useOrderChange(id: string | undefined, onSaved: () => void) {
  const access = usePermissions({ kind: "Project", id: id ?? "" });
  const [read, setRead] = useState<{ project: Project; envs: Environment[]; why: string }>();
  async function ask(why: string) {
    try {
      const [project, envs] = await Promise.all([apiFetch<Project>("GET", `/v1/projects/${encodeURIComponent(id!)}`), apiList<Environment>(`/v1/environments?ownerId=${encodeURIComponent(id!)}`)]);
      setRead({ project, envs, why });
    } catch (err) {
      if (!isShown(err)) throw err;
      say("The project couldn't be read. Try again.");
    }
  }
  const close = () => setRead(undefined);
  return {
    allowed: id ? access.can(action("Project", "write")) : false,
    ask: (why: string) => void ask(why),
    dialog: read && (
      <Dialog title="Change the order" onClose={close}>
        <p>{read.why}</p>
        <OrderForm
          project={read.project}
          envs={read.envs}
          canSave
          onCancel={close}
          onSaved={() => {
            onSaved();
            close();
          }}
        />
      </Dialog>
    ),
  };
}
