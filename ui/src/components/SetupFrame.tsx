import { useEffect, useRef, type ReactNode } from "react";
import { Icon } from "./Icon";

/**
 * SetupFrame is the setup wizard's page (spec 033): no menu, since nobody
 * is signed in yet, a title, and the steps with the current one marked. A
 * step already done leads back to it, where the page allows that (onStep).
 */
export function SetupFrame({ title, steps, current, onStep, children }: { title: string; steps?: string[]; current?: string; onStep?: ((step: number) => void) | undefined; children: ReactNode }) {
  // A new step is read out from its title, and Tab goes on from there.
  const heading = useRef<HTMLHeadingElement>(null);
  const shown = useRef(title);
  useEffect(() => {
    if (shown.current !== title) heading.current?.focus();
    shown.current = title;
  }, [title]);
  const at = steps && current ? steps.indexOf(current) : -1;
  return (
    <main className="setup" id="main">
      <div className="setup-card">
        <div className="page-title-row setup-brand">
          <Icon name="layers" size={20} />
          <span>Serendip setup</span>
        </div>
        {steps && (
          <ol className="setup-steps" aria-label="Setup steps">
            {steps.map((s, i) => {
              const step = (
                <>
                  <span className="setup-step-mark">{i < at ? <Icon name="check" /> : i + 1}</span>
                  <span className="setup-step-name">{s}</span>
                </>
              );
              return (
                <li key={s} aria-current={i === at ? "step" : undefined} data-done={i < at || undefined}>
                  {i < at && onStep ? (
                    <button type="button" aria-label={`Back to ${s}`} onClick={() => onStep(i)}>
                      {step}
                    </button>
                  ) : (
                    step
                  )}
                </li>
              );
            })}
          </ol>
        )}
        <h1 className="page-title" ref={heading} tabIndex={-1}>
          {title}
        </h1>
        {children}
      </div>
    </main>
  );
}
