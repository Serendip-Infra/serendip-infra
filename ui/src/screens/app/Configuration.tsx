import type { ReactNode } from "react";
import type { Component } from "../../api/types";
import { KeyValueList } from "../../components/Data";
import { PageHeader } from "../../components/Shell";
import { LoadingState } from "../../components/States";
import { Tabs } from "../../components/Tabs";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow } from "../../hooks/usePoll";
import { action } from "../../lib/permissions";
import { defaultSecretFilesPath } from "../../lib/secretFiles";
import { SecretFilesTable } from "../SecretFiles";
import { ComponentVolumes } from "../VolumeFields";
import { appPath, useOverview } from "./data";
import { EnvironmentForm } from "./EnvironmentForm";
import { AppForm } from "./Form";

const enc = encodeURIComponent;

/**
 * An app's Configuration: what holds everywhere, and beside it what's
 * different in each environment it runs in. Someone who can't change it
 * reads it instead of getting a form that would be refused.
 */
export function AppConfiguration({ project, appId, comp, deployment }: { project: string | undefined; appId: string; comp: Component; deployment?: string | undefined }) {
  const id = comp.metadata.id;
  const o = useOverview(project).data;
  const access = usePermissions(deployment ? { kind: "Deployment", id: deployment } : { kind: "Component", id });
  const allowed = access.can(action(deployment ? "Deployment" : "Component", "write"));
  const base = appPath(project, appId, id, project ? "configuration" : "edit");
  const places = (o?.environments ?? []).flatMap((e) => {
    const d = o!.deployments.find((x) => x.component === id && x.environment === e.id);
    return d ? [{ id: d.id, label: e.name, to: appPath(project, appId, id, `deployments/${enc(d.id)}/configure`) }] : [];
  });
  return (
    <>
      <PageHeader title="Configuration" />
      {places.length > 0 && <Tabs inside label="Where it applies" base={base} current={deployment ?? "all"} tabs={[{ id: "all", label: "Everywhere", to: base }, ...places]} />}
      {allowed === undefined && !access.failed ? (
        <LoadingState what="your access" />
      ) : deployment ? (
        allowed ? (
          <EnvironmentForm key={deployment} project={project} appId={appId} compId={id} id={deployment} />
        ) : (
          <p className="state-body">{access.failed ? "Your access couldn't be checked." : "Your roles don't allow changing its settings here."} What it runs with is under Deployments.</p>
        )
      ) : allowed ? (
        <AppForm project={project} appId={appId} id={id} />
      ) : (
        <>
          <p className="field-hint">{access.failed ? "Your access couldn't be checked, so this is only to read." : "Your roles here don't allow changing this app."}</p>
          <Settings comp={comp} />
        </>
      )}
    </>
  );
}

const Mono = ({ children }: { children: string }) => (
  <span className="mono" translate="no">
    {children}
  </span>
);

/** The configuration, to read. */
function Settings({ comp: c }: { comp: Component }) {
  const src = c.spec.source;
  return (
    <>
      <KeyValueList
        items={[
          ...(src
            ? ([
                ["Built from", <Mono>{src.repository}</Mono>],
                ["Branch", <Mono>{src.branch || "main"}</Mono>],
                ["Path", <Mono>{src.path || "."}</Mono>],
                src.homePage ? ["Plain website, opening with", <Mono>{src.homePage}</Mono>] : ["Dockerfile", <Mono>{src.dockerfile || "Dockerfile"}</Mono>],
                ["Credential", src.credentialSecret ? <>Secret <Mono>{src.credentialSecret}</Mono></> : "None (a public repository)"],
                ["Builds each new commit", src.autoBuild ? "Yes" : "No"],
                ["Newest image", c.status.image ? <Mono>{c.status.image}</Mono> : "None yet: no build has succeeded"],
              ] as Array<[string, ReactNode]>)
            : [["Image", <Mono>{c.spec.image}</Mono>] as [string, ReactNode]]),
          ...(c.spec.ports ?? []).map((p): [string, ReactNode] => [`Port ${p.name}`, `${p.port || `${c.status.imagePort ?? 8080}, from its image`}, ${p.expose ? "open to the outside" : "inside the cluster only"}`]),
        ]}
      />
      <SecretFilesSection comp={c} />
    </>
  );
}

/** The secrets it reads as files, never their values. */
function SecretFilesSection({ comp }: { comp: Component }) {
  const files = comp.spec.secretFiles?.files ?? [];
  if (files.length === 0) return null;
  return (
    <section className="section" aria-labelledby="app-secretfiles">
      <h2 id="app-secretfiles" className="section-title">
        Secret files
      </h2>
      <p className="field-hint">
        In <Mono>{comp.spec.secretFiles?.mountPath || defaultSecretFilesPath}</Mono>
      </p>
      <SecretFilesTable files={files} caption="Secret files" />
    </section>
  );
}

export function AppVolumes({ comp }: { comp: Component }) {
  const now = useNow();
  return (
    <>
      <PageHeader title="Volumes" />
      <ComponentVolumes comp={comp} now={now} />
    </>
  );
}
