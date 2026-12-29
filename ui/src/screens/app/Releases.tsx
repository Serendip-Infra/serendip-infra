import { useEffect, useState, type ReactNode } from "react";
import { ApiError, apiFetch, isShown, type NetworkError } from "../../api/client";
import type { Component, Deployment, DeploymentSpec, OverviewDeployment, ProjectOverview, ReleaseRef } from "../../api/types";
import { ActionConfirm } from "../../components/ActionConfirm";
import { DeleteConfirm } from "../../components/Delete";
import { SelectField } from "../../components/Field";
import { Guarded } from "../../components/Guarded";
import { More } from "../../components/Menu";
import { RequestError } from "../../components/RequestError";
import { say } from "../../components/Small";
import { usePermissions, usePermissionsAt } from "../../hooks/usePermissions";
import { cellState } from "../../lib/attention";
import { action } from "../../lib/permissions";
import { navigate } from "../../lib/router";
import { goBackTo, runningRef, versionWords } from "../../lib/rollout";
import { putSpec } from "../../lib/specWrite";

const enc = encodeURIComponent;
export interface Named {
  id: string;
  name: string;
  production?: boolean | undefined;
}

type Open =
  | { kind: "deploy"; env: Named }
  | { kind: "promote"; from: OverviewDeployment; fromEnv: Named; to: Named }
  | { kind: "rollback"; d: OverviewDeployment; env: Named }
  | { kind: "latest"; d: OverviewDeployment; env: Named }
  | { kind: "undeploy"; d: OverviewDeployment; env: Named; volumes: boolean };

/**
 * Moving versions: deploy, promote, roll back, follow new versions again,
 * and stop running somewhere. The same dialogs from an app's Overview and
 * its Deployments. The server decides what may move where; the console
 * offers only what it would accept (spec 020).
 */
export function useReleaseActions({ project, comp, overview, refresh }: { project: string; comp: Component; overview: ProjectOverview | undefined; refresh: () => void }) {
  const [open, setOpen] = useState<Open>();
  const close = () => setOpen(undefined);
  const done = (what: string) => () => {
    close();
    refresh();
    say(what);
  };
  const name = comp.metadata.name;
  let dialog: ReactNode = null;
  if (open?.kind === "deploy")
    dialog = (
      <ActionConfirm<Deployment>
        label={`Deploy to ${open.env.name}`}
        request={{ method: "POST", path: "/v1/deployments", body: { metadata: { name, ownerRefs: [{ kind: "Environment", id: open.env.id }] }, spec: { component: comp.metadata.id } } }}
        confirm="Deploy"
        busyLabel="Deploying…"
        onDone={done("Requested")}
        onCancel={close}
      >
        <p>
          Run the newest version of {name} in {open.env.name}?
        </p>
      </ActionConfirm>
    );
  else if (open?.kind === "promote" && overview) dialog = <Promote project={project} name={name} from={open.from} fromEnv={open.fromEnv} to={open.to} overview={overview} onDone={(what) => done(what)()} onCancel={close} />;
  else if (open?.kind === "rollback") dialog = <RollBack d={open.d} env={open.env} onDone={done("Requested")} onCancel={close} />;
  else if (open?.kind === "latest") dialog = <FollowLatest d={open.d} env={open.env} name={name} onDone={done("Requested")} onCancel={close} />;
  else if (open?.kind === "undeploy")
    dialog = (
      <DeleteConfirm
        target={{ kind: "Deployment", id: open.d.id, name: `${name} in ${open.env.name}` }}
        cascade={false}
        noun="deployment"
        note={`${name} stops running in ${open.env.name}. The app itself stays${open.volumes ? ", and so do its volumes there, with their files" : ""}.`}
        onDeleted={(approval) => (approval ? navigate(`/approvals/${enc(approval)}`) : done("Removed")())}
        onCancel={close}
      />
    );
  return { open: setOpen, dialog };
}

const runs = (d: OverviewDeployment | undefined) => [d?.release, d?.rollingOut?.release].join(" ");

/**
 * Promoting says from, to and version. The API moves whatever the source
 * runs, so both ends are read again just before: if either changed since
 * this opened, nothing is sent and the new state is shown instead. When the
 * target has this very version by now (promoted from another tab), it's done.
 */
function Promote({ project, name, from, fromEnv, to, overview, onDone, onCancel }: { project: string; name: string; from: OverviewDeployment; fromEnv: Named; to: Named; overview: ProjectOverview; onDone: (what: string) => void; onCancel: () => void }) {
  const ends = (o: ProjectOverview) => {
    const at = (env: string) => o.deployments.find((d) => d.component === from.component && d.environment === env);
    return { source: at(fromEnv.id), target: at(to.id) };
  };
  const [seen, setSeen] = useState(() => ends(overview));
  const moving = runningRef(seen.source);
  const now = runningRef(seen.target);
  const body = { to: to.id };
  const path = `/v1/deployments/${enc(from.id)}/promote`;

  async function send() {
    const fresh = ends(await apiFetch<ProjectOverview>("GET", `/v1/projects/${enc(project)}/overview`));
    const changed = runs(fresh.source) !== runs(seen.source) ? fromEnv : runs(fresh.target) !== runs(seen.target) ? to : undefined;
    if (changed === to && moving && (fresh.target?.rollingOut ?? runningRef(fresh.target))?.release === moving.release) return undefined;
    if (changed) {
      setSeen(fresh);
      const what = changed === to ? fresh.target : fresh.source;
      throw new ApiError(409, "changed", `${changed.name} changed while this was open: ${what ? `it has ${versionWords(what.rollingOut ?? runningRef(what))}` : "nothing runs there"} now. Nothing was sent. Check, then promote again.`);
    }
    return apiFetch<Deployment>("POST", path, body);
  }
  return (
    <ActionConfirm<Deployment | undefined>
      label={`Promote to ${to.name}`}
      request={{ method: "POST", path, body }}
      confirm={`Promote to ${to.name}`}
      busyLabel="Promoting…"
      send={send}
      refusals
      disabled={!moving}
      onDone={(sent) => onDone(sent ? "Requested" : `${to.name} already has ${versionWords(moving)}`)}
      onCancel={onCancel}
    >
      <p>
        {moving ? (
          <>
            Run {versionWords(moving)} of {name} in {to.name}
            {now ? `, instead of ${versionWords(now)}` : ""}? It's what {fromEnv.name} runs now.
          </>
        ) : (
          `Nothing runs in ${fromEnv.name} to promote.`
        )}
      </p>
      {now && <p className="field-hint">{to.name} keeps its own settings.</p>}
    </ActionConfirm>
  );
}

/** Reads the Deployment as it is now, which a change to it has to start from. */
function useFresh(id: string) {
  const [d, setD] = useState<Deployment>();
  const [error, setError] = useState<ApiError | NetworkError>();
  useEffect(() => {
    const ctrl = new AbortController();
    apiFetch<Deployment>("GET", `/v1/deployments/${enc(id)}`, undefined, ctrl.signal)
      .then(setD)
      .catch((err) => isShown(err) && setError(err));
    return () => ctrl.abort();
  }, [id]);
  return { d, error };
}

/** A change to a Deployment, from what it is now: held back until that's read. */
function ChangeRelease({ d, title, confirm, busyLabel, change, onDone, onCancel, children }: { d: OverviewDeployment; title: string; confirm: string; busyLabel: string; change: (spec: DeploymentSpec) => DeploymentSpec; onDone: () => void; onCancel: () => void; children: ReactNode }) {
  const { d: full, error } = useFresh(d.id);
  const path = `/v1/deployments/${enc(d.id)}`;
  const spec = full && change(full.spec);
  return (
    <ActionConfirm<Deployment>
      label={title}
      request={{ method: "PUT", path, ...(full ? { body: { ...full, spec } } : {}) }}
      confirm={confirm}
      busyLabel={busyLabel}
      disabled={!full}
      send={() => putSpec(path, full!, spec!)}
      onDone={onDone}
      onCancel={onCancel}
    >
      {error && <RequestError error={error} what="deployment" />}
      {children}
    </ActionConfirm>
  );
}

function RollBack({ d, env, onDone, onCancel }: { d: OverviewDeployment; env: Named; onDone: () => void; onCancel: () => void }) {
  const [choices] = useState(() => goBackTo(d));
  const [release, setRelease] = useState(choices[0]?.release ?? "");
  return (
    <ChangeRelease d={d} title={`Roll back ${env.name}`} confirm="Roll back" busyLabel="Rolling back…" change={(spec) => ({ ...spec, release })} onDone={onDone} onCancel={onCancel}>
      <SelectField id="rollback-to" label="Version" value={release} onChange={(e) => setRelease(e.target.value)} options={choices.map((r) => ({ value: r.release, label: optionLabel(r) }))} />
      <p>{env.name} keeps its settings, and stays on this version until someone deploys or promotes another.</p>
    </ChangeRelease>
  );
}

const optionLabel = (r: ReleaseRef) => (r.version ? `Version ${r.version}` : r.release);

/** After a rollback the environment stays where it was put. This lets new versions in again. */
function FollowLatest({ d, env, name, onDone, onCancel }: { d: OverviewDeployment; env: Named; name: string; onDone: () => void; onCancel: () => void }) {
  const follow = ({ release: _pinned, ...spec }: DeploymentSpec): DeploymentSpec => spec;
  return (
    <ChangeRelease d={d} title={`Run the newest version in ${env.name}`} confirm="Run the newest" busyLabel="Deploying…" change={follow} onDone={onDone} onCancel={onCancel}>
      <p>
        {env.name} runs the newest version of {name}, and each new one after it.
      </p>
    </ChangeRelease>
  );
}

/** Promoting needs deployments write at the target Environment, so it's checked there. */
export function PromoteButton({ to, d, main = true, onClick }: { to: Named; d: OverviewDeployment; main?: boolean; onClick: () => void }) {
  const allowed = usePermissions({ kind: "Environment", id: to.id }).can(action("Deployment", "write"));
  const label = `Promote to ${to.name}`;
  const ready = d.release !== undefined && cellState(d).kind === "ok";
  return (
    <Guarded allowed={allowed} label={label} reason={`Your roles don't allow deploying to ${to.name}.`}>
      <button type="button" className={main ? "button button--primary" : "button"} disabled={!ready} title={ready ? undefined : "It has to be running first."} onClick={onClick}>
        {label}
      </button>
    </Guarded>
  );
}

export const noEarlier = "No earlier version has run here.";

/** For an environment that no other promotes to, in a project with an order. */
export const notLinked = (env: string) => `Nothing can run here until ${env} is in the project's order.`;

/** One Promote button however many places it can go: with several, it asks which. */
export function PromoteTo({ targets, d, main = true, onPick }: { targets: Named[]; d: OverviewDeployment; main?: boolean; onPick: (to: Named) => void }) {
  const may = usePermissionsAt(targets.map((t) => ({ kind: "Environment", id: t.id })));
  if (targets.length === 0) return null;
  if (targets.length === 1) return <PromoteButton to={targets[0]!} d={d} main={main} onClick={() => onPick(targets[0]!)} />;
  const waiting = d.release !== undefined && cellState(d).kind === "ok" ? undefined : "It has to be running first.";
  const reason = (id: string) => {
    const allowed = may(id)(action("Deployment", "write"));
    return allowed ? waiting : allowed === undefined ? "Checking your access…" : "Your roles don't allow deploying there.";
  };
  return <More text="Promote to" main={main} items={targets.map((t) => ({ label: t.name, production: t.production, onSelect: () => onPick(t), reason: reason(t.id) }))} />;
}
