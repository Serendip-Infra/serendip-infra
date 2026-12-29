import { ApplicationAlerts } from "../Alerts";
import { InApplication, useApps } from "./pages";

export function ApplicationAlertsPage({ project, id }: { project: string; id: string }) {
  const comps = useApps(id);
  return (
    <InApplication project={project} id={id}>
      {(app) => <ApplicationAlerts app={app} comps={comps} />}
    </InApplication>
  );
}
