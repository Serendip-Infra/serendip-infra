import type { ReactNode } from "react";
import { apiFetch, apiList } from "../api/client";
import type { Application, Component, Environment } from "../api/types";
import { RequestError } from "../components/RequestError";
import { LoadingState } from "../components/States";
import { usePoll } from "../hooks/usePoll";
import type { Place } from "../lib/addresses";
import { rememberProject } from "../lib/oldAddresses";
import { ownerOf } from "../lib/pipeline";
import { NotFound } from "./common";

const enc = encodeURIComponent;

/**
 * InProject checks that an address is true before its page opens: the
 * Application is the Project's, the Component is the Application's, and the
 * environment is one of the Project's that the caller can read. Otherwise
 * it's "not found": never another environment, and no hint of one that's
 * hidden. What can't be read at all is left to the page to say.
 */
export function InProject({ place, env, children }: { place: Place; env: string | undefined; children: ReactNode }) {
  const { project, application: a, component: c } = place;
  const envs = usePoll((s) => (env ? apiList<Environment>(`/v1/environments?ownerId=${enc(project)}`, s) : Promise.resolve(undefined)), 60_000, `in-envs-${project}-${env !== undefined}`);
  const app = usePoll((s) => (a ? apiFetch<Application>("GET", `/v1/applications/${enc(a)}`, undefined, s) : Promise.resolve(undefined)), 60_000, `in-app-${a ?? ""}`);
  const comp = usePoll((s) => (c ? apiFetch<Component>("GET", `/v1/components/${enc(c)}`, undefined, s) : Promise.resolve(undefined)), 60_000, `in-comp-${c ?? ""}`);

  if (app.data && ownerOf(app.data.metadata, "Project") !== project) return <NotFound />;
  if (comp.data && ownerOf(comp.data.metadata, "Application") !== a) return <NotFound />;
  if (app.data) rememberProject(app.data.metadata.id, project);
  if (env) {
    if (envs.error) return <RequestError error={envs.error} what="environment" />;
    if (!envs.data) return <LoadingState what="the environment" />;
    if (!envs.data.some((e) => e.metadata.id === env)) return <NotFound />;
  }
  return children;
}
