import { CostReport } from "../costs/Report";
import { InApplication } from "./pages";

export function ApplicationCosts({ project, id }: { project: string; id: string }) {
  return (
    <InApplication project={project} id={id}>
      {() => <CostReport place={{ project, application: id }} />}
    </InApplication>
  );
}
