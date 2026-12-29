import { useState } from "react";
import { apiFetch, apiList } from "../api/client";
import type { DirectChange, ProtectionMode, ProtectionView } from "../api/protection";
import type { Application, Component, Condition, Deployment, Environment } from "../api/types";
import { ActionConfirm } from "../components/ActionConfirm";
import { ApiEquivalent } from "../components/ApiEquivalent";
import { ConditionsTable, KeyValueList } from "../components/Data";
import { Guarded } from "../components/Guarded";
import { RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Expand } from "../components/Small";
import { LoadingState, Notice } from "../components/States";
import { findCondition, StatusText, type StatusKind } from "../components/Status";
import { usePermissions } from "../hooks/usePermissions";
import { useNow, usePoll } from "../hooks/usePoll";
import { kindWord, knownFrom, resourceAddress } from "../lib/activity";
import { ownerOf } from "../lib/pipeline";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";
import { SettingsTabs } from "./SettingsTabs";
import { scrollable } from "../lib/scrollable";

// Settings › Protection (spec 035 plan decisions 10, 12 and 13): whether the
// cluster refuses changes to the platform's objects that aren't Serendip's,
// what it holds now, and what was changed around Serendip. The setting is
// stored and answered 202; the protection reconciler applies it.

const path = "/v1/platform/protection";
const changesPath = `${path}/changes`;
const writeAction = "serendip/platform/protection/write";

/** The protection in a few words: what the cluster does, not what was asked for. */
export function protectionWords(v: ProtectionView): { kind: StatusKind; word: string } {
  const { conditions, inCluster, observedGeneration = 0 } = v.status;
  const c = findCondition(conditions, "Protected");
  if (!c) return { kind: "unknown", word: "Not checked yet" };
  if (observedGeneration < v.generation) return { kind: "progress", word: "Applying the change" };
  if (c.status === "Unknown") return { kind: "unknown", word: "Can't tell" };
  if (c.reason === "NotAvailable") return { kind: "unknown", word: "Not available here" };
  if (c.reason === "NotAllowed" || c.reason === "ApplyFailed") return { kind: "error", word: "Couldn't be applied" };
  if (inCluster === "missing") return { kind: "error", word: "Not in place" };
  if (inCluster === "changed") return { kind: "error", word: "Altered in the cluster" };
  if (inCluster !== v.mode) return { kind: "error", word: "Not as set" };
  return inCluster === "enforce" ? { kind: "ok", word: "Refused" } : { kind: "warn", word: "Only warned about" };
}

function stateOf(c: Condition | undefined, yes: string, no: string): { kind: StatusKind; word: string } {
  if (!c || c.status === "Unknown") return { kind: "unknown", word: c?.reason === "NotInstalled" ? "Not installed" : "Can't tell" };
  if (c.reason === "NotAvailable") return { kind: "unknown", word: "Not available here" };
  return c.status === "True" ? { kind: "ok", word: yes } : { kind: "error", word: no };
}

/** ProtectionPage: /settings/protection. */
export function ProtectionPage() {
  const now = useNow();
  const view = usePoll((s) => apiFetch<ProtectionView>("GET", path, undefined, s), 10_000, "protection");
  const canWrite = usePermissions({}).can(writeAction);
  // The change as it was asked for: the page polls on under the dialog, and
  // a change someone else saves meanwhile makes the PUT a 409.
  const [asking, setAsking] = useState<{ mode: ProtectionMode; generation: number }>();
  const v = view.data;
  const other: ProtectionMode = v?.mode === "enforce" ? "report" : "enforce";
  const label = other === "enforce" ? "Refuse them" : "Only warn";
  return (
    <>
      <PageHeader
        crumbs={[{ label: "Settings", to: "/settings/notifications" }]}
        title="Protection"
        actions={
          v && (
            <Guarded allowed={canWrite} label={label} reason="Only an Owner of the whole platform can change this.">
              <button type="button" className={other === "enforce" ? "button button--primary" : "button"} onClick={() => setAsking({ mode: other, generation: v.generation })}>
                {label}
              </button>
            </Guarded>
          )
        }
      />
      <SettingsTabs current="protection" />
      {view.error ? <RequestError error={view.error} what="the protection" /> : !v ? <LoadingState what="the protection" /> : <Now v={v} now={now} />}
      {asking && (
        <ActionConfirm<ProtectionView>
          label={asking.mode === "enforce" ? "Refuse changes around Serendip" : "Only warn about changes around Serendip"}
          request={{ method: "PUT", path, body: asking }}
          confirm={asking.mode === "enforce" ? "Refuse them" : "Only warn"}
          busyLabel="Saving…"
          onDone={() => {
            setAsking(undefined);
            view.refresh();
          }}
          onCancel={() => setAsking(undefined)}
        >
          {asking.mode === "enforce" ? (
            <p>Scripts and tools that change the platform's objects themselves stop working. Running apps aren't touched.</p>
          ) : (
            <p>Anyone with rights in the cluster can then change the platform's objects. They see a warning.</p>
          )}
        </ActionConfirm>
      )}
      <Changes now={now} />
    </>
  );
}

function Now({ v, now }: { v: ProtectionView; now: Date }) {
  const conds = v.status.conditions;
  const words = protectionWords(v);
  const identity = findCondition(conds, "Identity");
  const api = findCondition(conds, "PlatformAPIClosed");
  const known = stateOf(identity, "Its own", "Not its own");
  const closed = stateOf(api, "Closed by a network rule", "Open to other pods");
  // What's wrong is said where it's seen; what's as it should be isn't.
  const wrong = [words.kind === "error" || words.word === "Can't tell" ? findCondition(conds, "Protected") : undefined, known.kind === "error" ? identity : undefined, closed.kind === "error" ? api : undefined].filter((c) => c?.message);
  return (
    <section className="section" aria-labelledby="protection-now">
      <h2 id="protection-now" className="section-title">
        Changes around Serendip
      </h2>
      <p className="state-body">Changes to the platform's objects in the cluster, made without Serendip.</p>
      <KeyValueList
        items={[
          ["Now", <StatusText kind={words.kind}>{words.word}</StatusText>],
          ["Serendip's name in the cluster", <StatusText kind={known.kind}>{known.word}</StatusText>],
          ["The platform's own API", <StatusText kind={closed.kind}>{closed.word}</StatusText>],
          ["Setting changed", v.updatedAt && v.updatedBy ? `${formatAge(v.updatedAt, now)} by ${v.updatedBy}` : "Never"],
        ]}
      />
      {wrong.map((c) => (
        <Notice key={c!.type} tone="danger">
          <p>{c!.message}</p>
        </Notice>
      ))}
      <p className="field-hint">It stops mistakes and side doors. An administrator of the cluster can still remove it.</p>
      <Expand title="If Serendip is broken">
        <p>An administrator of the cluster can make one fix in Serendip's name, with the protection left on:</p>
        <p className="mono">kubectl --as serendip:control-plane …</p>
        <p>The steps, and the way back, are under "Break-glass" in docs/architecture/operations.md.</p>
      </Expand>
      <Expand title="Technical details">
        <ConditionsTable conditions={conds} now={now} />
      </Expand>
      <ApiEquivalent request={{ method: "GET", path }} />
    </section>
  );
}

interface Where {
  to?: string | undefined;
  /** The environment a Deployment is in. */
  environment?: string | undefined;
}

/** Where the changes' resources are. The lists are only read when there's something to lead to. */
function useAddresses(changes: DirectChange[] | undefined): (c: DirectChange) => Where {
  const any = changes?.some((c) => c.resource?.exists) ?? false;
  const lists = usePoll(
    async (s) =>
      any
        ? await Promise.all([
            apiList<Environment>("/v1/environments", s),
            apiList<Application>("/v1/applications", s),
            apiList<Component>("/v1/components", s),
            apiList<Deployment>("/v1/deployments", s),
          ])
        : undefined,
    60_000,
    `protection-places-${any}`,
  );
  if (!lists.data) return () => ({});
  const [envs, apps, comps, deps] = lists.data;
  const k = knownFrom([], undefined, [...envs, ...apps, ...comps]);
  for (const c of comps) k.groups.set(c.metadata.id, ownerOf(c.metadata, "Application") ?? "");
  for (const d of deps) k.runs.set(d.metadata.id, { environment: ownerOf(d.metadata, "Environment") ?? "", component: d.spec.component });
  return (c) => {
    const r = c.resource;
    if (!r?.exists) return {};
    const run = r.kind === "Deployment" ? k.runs.get(r.id) : undefined;
    const comp = run?.component ?? r.id;
    const group = k.groups.get(comp) ?? r.id;
    const owned = r.kind === "Environment" ? envs.find((e) => e.metadata.id === r.id) : apps.find((a) => a.metadata.id === group);
    const to = resourceAddress({ id: "", at: c.at, actor: "", actorType: "other", interface: "", verb: "update", result: "done", resource: r }, k, owned && ownerOf(owned.metadata, "Project"));
    return { to, environment: run && k.names.get(run.environment) };
  };
}

function Changes({ now }: { now: Date }) {
  // The server reads every object of the platform's for this: not often, and with time.
  const list = usePoll((s) => apiFetch<{ changes: DirectChange[] }>("GET", changesPath, undefined, s, 35_000), 300_000, "protection-changes");
  const changes = list.data?.changes;
  const addressOf = useAddresses(changes);
  return (
    <section className="section" aria-labelledby="protection-changes">
      <h2 id="protection-changes" className="section-title">
        What was changed around Serendip
      </h2>
      {list.error ? (
        <RequestError error={list.error} what="the changes" />
      ) : !changes ? (
        <LoadingState what="the changes" rows={2} />
      ) : (
        <>
          <p className="state-body">
            {changes.length === 0 ? "None found." : "The cluster records the tool, not the person."}
          </p>
          <p className="field-hint">Deletions, changes written over since, and those by some tools (such as helm) don't show.</p>
          {changes.length > 0 && (
            <div className="table-wrap" ref={scrollable}>
              <table className="table" aria-label="What was changed around Serendip">
                <thead>
                  <tr>
                    <th scope="col">What</th>
                    <th scope="col">With</th>
                    <th scope="col">Fields</th>
                    <th scope="col">When</th>
                  </tr>
                </thead>
                <tbody>
                  {changes.map((c) => (
                    <Row key={`${c.object.kind}/${c.object.namespace ?? ""}/${c.object.name}/${c.tool}`} c={c} at={addressOf(c)} now={now} />
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
      <ApiEquivalent request={{ method: "GET", path: changesPath }} />
    </section>
  );
}

/** How many of a change's fields are shown before the rest is folded. */
const shownFields = 3;

function Row({ c, at, now }: { c: DirectChange; at: Where; now: Date }) {
  const r = c.resource;
  // A Deployment is an app in an environment, as everywhere in the console.
  const name = r && `${kindWord(r.kind === "Deployment" ? "Component" : r.kind)} ${r.name || r.id}${at.environment ? ` in ${at.environment}` : ""}`;
  const all = c.fields.length + (c.moreFields ?? 0);
  const fields = (list: string[]) => <span className="mono">{list.join(", ")}</span>;
  return (
    <tr>
      <td>
        {name && (at.to ? <Link to={at.to}>{name}</Link> : name)}
        {r && !r.exists && " (deleted in Serendip)"}
        <span className={name ? "cell-detail mono" : "mono"}>{`${c.object.kind} ${c.object.name}`}</span>
      </td>
      <td className="mono">{c.tool}</td>
      <td>
        {all <= shownFields ? (
          fields(c.fields)
        ) : (
          <Expand title={`${all} fields`}>
            {fields(c.fields)}
            {c.moreFields ? ` and ${c.moreFields} more` : ""}
          </Expand>
        )}
      </td>
      <td>
        <time dateTime={c.at} title={c.at}>
          {formatAge(c.at, now)}
        </time>
      </td>
    </tr>
  );
}
