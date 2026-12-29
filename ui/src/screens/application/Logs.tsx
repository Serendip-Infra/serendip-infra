import { PageHeader } from "../../components/Shell";
import { ApplicationLogSearch } from "../Observability";
import { InApplication, useApps } from "./pages";

export function ApplicationLogs({ project, id, env }: { project: string; id: string; env: string | undefined }) {
  const comps = useApps(id);
  return (
    <InApplication project={project} id={id}>
      {(app) => (
        <>
          <PageHeader title="Logs" />
          <ApplicationLogSearch app={app} comps={comps} env={env} />
        </>
      )}
    </InApplication>
  );
}
