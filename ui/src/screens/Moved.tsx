import { useEffect, type ReactNode } from "react";
import { ApiError, apiFetch } from "../api/client";
import type { Application, Component, Environment, Project, RecoveryPoint, Secret, Volume } from "../api/types";
import { RequestError } from "../components/RequestError";
import { LoadingState } from "../components/States";
import { usePoll } from "../hooks/usePoll";
import { applicationPath, componentPath, projectPath, secretPath } from "../lib/addresses";
import { inProject, rememberProject, withQuery } from "../lib/oldAddresses";
import { ownerOf } from "../lib/pipeline";
import { navigate } from "../lib/router";
import { backupPath, volumePath } from "../lib/volumes";

type Find = (signal: AbortSignal) => Promise<string | undefined>;

const enc = encodeURIComponent;
const get = <T,>(path: string, signal: AbortSignal) => apiFetch<T>("GET", path, undefined, signal);

/** The Project an Application belongs to, or undefined for one made without any. */
async function projectOf(app: string, signal: AbortSignal): Promise<string | undefined> {
  const project = ownerOf((await get<Application>(`/v1/applications/${enc(app)}`, signal)).metadata, "Project");
  if (project) rememberProject(app, project);
  return project;
}

/** An old address under /applications/{app}. */
export const findApplication =
  (app: string, path: string, query: URLSearchParams): Find =>
  async (signal) => {
    const project = await projectOf(app, signal);
    return project && inProject(project, path, query);
  };

/** An old /access?scope= of a Component, an Application, an Environment or a Secret. */
export const findAccess =
  (kind: string, id: string, query: URLSearchParams): Find =>
  async (signal) => {
    const q = new URLSearchParams(query);
    q.delete("scope");
    if (kind === "Secret") return withQuery(secretPath(id, undefined, "access"), q);
    if (kind === "Environment") {
      const project = ownerOf((await get<Environment>(`/v1/environments/${enc(id)}`, signal)).metadata, "Project");
      q.set("env", id);
      return project && withQuery(projectPath(project, "access"), q);
    }
    const app = kind === "Component" ? ownerOf((await get<Component>(`/v1/components/${enc(id)}`, signal)).metadata, "Application") : id;
    const project = app && (await projectOf(app, signal));
    return project && withQuery(kind === "Component" ? componentPath(project, app, id, "access") : applicationPath(project, app, "access"), q);
  };

/** An old /secrets?owner=, which named an Application or a Project. */
export const findOwner =
  (id: string): Find =>
  async (signal) => {
    try {
      const project = await projectOf(id, signal);
      return project && applicationPath(project, id, "secrets");
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 404)) throw err;
      await get<Project>(`/v1/projects/${enc(id)}`, signal);
      return projectPath(id, "secrets");
    }
  };

/** A Secret's page, in the Project it belongs to. One of the platform's own stays where it is. */
export const findSecret =
  (id: string, section: string, query: URLSearchParams): Find =>
  async (signal) => {
    const { metadata } = await get<Secret>(`/v1/secrets/${enc(id)}`, signal);
    const app = ownerOf(metadata, "Application");
    const project = ownerOf(metadata, "Project") ?? (app && (await projectOf(app, signal)));
    return project && withQuery(secretPath(id, project, section), query);
  };

/** A volume's page, in the Project of its environment. */
export const findVolume =
  (id: string): Find =>
  async (signal) => {
    const v = await get<Volume>(`/v1/volumes/${enc(id)}`, signal);
    const env = v.spec.environment ?? ownerOf(v.metadata, "Environment");
    const project = env && ownerOf((await get<Environment>(`/v1/environments/${enc(env)}`, signal)).metadata, "Project");
    return project && volumePath(id, project);
  };

/** A backup's page, in the Project it belongs to. */
export const findBackup =
  (id: string): Find =>
  async (signal) => {
    const project = ownerOf((await get<RecoveryPoint>(`/v1/recoverypoints/${enc(id)}`, signal)).metadata, "Project");
    return project && backupPath(id, project);
  };

/**
 * Moved leads an old address to the new one. When there is none, because an
 * Application belongs to no Project or the caller can't read its owner, the
 * page opens where it always was (children), and says itself what's wrong.
 */
export function Moved({ from, find, children }: { from: string; find: Find; children: ReactNode }) {
  const to = usePoll<{ to: string | undefined }>(
    async (signal) => {
      try {
        return { to: await find(signal) };
      } catch (err) {
        if (err instanceof ApiError && (err.status === 403 || err.status === 404)) return { to: undefined };
        throw err;
      }
    },
    600_000,
    `moved-${from}`,
  );
  const target = to.data?.to;
  useEffect(() => {
    if (target) navigate(target, { replace: true });
  }, [target]);
  if (to.error) return <RequestError error={to.error} what="page" />;
  if (!to.data || target) return <LoadingState what="the page" />;
  return children;
}
