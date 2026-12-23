import type { ReactNode } from "react";
import { Icon } from "./Icon";

/**
 * SetupFrame is the setup wizard's page (spec 033): no rail, since nobody
 * is signed in yet, a title, and the steps with the current one marked.
 */
export function SetupFrame({ title, steps, current, children }: { title: string; steps?: string[]; current?: string; children: ReactNode }) {
  return (
    <main className="setup" id="main">
      <div className="setup-card">
        <div className="page-title-row">
          <Icon name="layers" size={20} />
          <span>Serendip setup</span>
        </div>
        {steps && (
          <ol className="setup-steps" aria-label="Setup steps">
            {steps.map((s) => (
              <li key={s} aria-current={s === current ? "step" : undefined}>
                {s}
              </li>
            ))}
          </ol>
        )}
        <h1 className="page-title">{title}</h1>
        {children}
      </div>
    </main>
  );
}
