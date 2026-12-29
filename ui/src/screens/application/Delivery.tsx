import { DeliveryReport } from "../Insights";
import { InApplication } from "./pages";

export function ApplicationDelivery({ project, id, env }: { project: string; id: string; env: string | undefined }) {
  return (
    <InApplication project={project} id={id}>
      {() => <DeliveryReport project={project} application={id} env={env} />}
    </InApplication>
  );
}
