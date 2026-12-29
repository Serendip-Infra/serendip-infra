import type { ReactNode } from "react";
import type { AvailabilityAnswer, CapabilityReadiness, PlatformBackupHealth } from "../api/types";
import { healthWords, platformBackupPath } from "../lib/platformbackup";
import { availability, availabilityWords } from "../lib/health";
import { layerWord, levelWords, toleranceText } from "../lib/nodes";
import { Link } from "../lib/router";
import { Expand } from "./Small";
import { StatusText } from "./Status";

/**
 * AvailabilityGate shows a feature that needs an optional package (spec 020
 * acceptance criterion 10): the feature itself once the package is ready,
 * otherwise the section greyed out, saying why from GET /v1/readiness and
 * naming the package. Installed but not ready reads "installing" or "not
 * ready", never "unavailable". Nothing is mocked in its place.
 */
export function AvailabilityGate({
  title,
  id,
  readiness,
  packageName,
  what,
  bare,
  children,
}: {
  title: string;
  id: string;
  readiness: CapabilityReadiness | undefined;
  packageName: string;
  what: string;
  /** The page says what this is already: once it's ready, no heading of its own. */
  bare?: boolean;
  children?: ReactNode;
}) {
  const state = availability(readiness);
  if (state === "ready" && children) {
    if (bare) return <>{children}</>;
    return (
      <section className="section" aria-labelledby={id}>
        <h2 id={id} className="section-title">
          {title}
        </h2>
        {children}
      </section>
    );
  }
  const { kind, word } = availabilityWords[state];
  const why =
    state === "ready"
      ? `The ${packageName} package is ready, but this console doesn't show ${what} yet.`
      : state === "installing"
        ? `The ${packageName} package is installing. This section works once it's ready.`
        : state === "removing"
          ? `The ${packageName} package is being removed.`
        : state === "notReady"
          ? `The ${packageName} package is installed but not ready${readiness?.message ? `: ${readiness.message}` : "."}`
          : state === "notInstalled"
            ? `This needs the ${packageName} package, which isn't installed.`
            : `This needs the ${packageName} package, which isn't available in this version of Serendip yet.`;
  return (
    <section className="section unavailable" aria-labelledby={id}>
      <div className="pipeline-head">
        <h2 id={id} className="section-title">
          {title}
        </h2>
        <StatusText kind={kind}>{word}</StatusText>
      </div>
      <p>{why}</p>
      {(state === "notInstalled" || state === "unavailable") && <Link to="/packages">See packages</Link>}
    </section>
  );
}

/**
 * LayerAvailability shows GET /v1/availability (spec 031 plan decision
 * 14): each layer's level, how many machines it survives losing now, its
 * summary and its per-item details, and what that makes every
 * Environment. A layer the server couldn't read says so; nothing is
 * claimed for it. High availability is said only when the server says ha.
 */
export function LayerAvailability({ answer }: { answer: AvailabilityAnswer }) {
  const env = levelWords(answer.environment);
  const unknown = answer.unknown ?? [];
  return (
    <>
      <p>
        <StatusText kind={env.kind}>{answer.environment === "ha" ? "Everything keeps working if a machine fails" : "Not everything keeps working if a machine fails"}</StatusText>
      </p>
      <ul className="plain-list" aria-label="What losing a machine would stop">
        {answer.layers.map((l) => {
          const unread = unknown.includes(l.layer);
          const w = levelWords(l.level);
          return (
            <li key={l.layer} className="panel rows">
              <div className="pipeline-head">
                <h3 className="subsection-title">{layerWord[l.layer] ?? l.layer}</h3>
                {unread ? <StatusText kind="unknown">Not read</StatusText> : <StatusText kind={w.kind}>{l.faultTolerance > 1 ? toleranceText(l.faultTolerance).replace(/\.$/, "") : w.word}</StatusText>}
              </div>
              <p>{unread ? "The cluster couldn't be read, so don't count on this." : l.summary}</p>
              {(l.details?.length ?? 0) > 0 && (
                <Expand title={`Details (${l.details!.length})`}>
                  <ul className="plain-list" aria-label={`${layerWord[l.layer] ?? l.layer}: details`}>
                    {l.details!.map((d) => (
                      <li key={d}>{d}</li>
                    ))}
                  </ul>
                </Expand>
              )}
            </li>
          );
        })}
      </ul>
      {answer.platformBackup && <OwnBackupLine health={answer.platformBackup} />}
    </>
  );
}

/** Serendip's own backups, as the availability reports them (spec 038 item 5): the last good one, or "never backed up". */
function OwnBackupLine({ health }: { health: PlatformBackupHealth }) {
  const w = healthWords(health);
  return (
    <div className="panel rows">
      <div className="pipeline-head">
        <h3 className="subsection-title">Serendip's own backup</h3>
        <StatusText kind={w.kind}>{w.word}</StatusText>
      </div>
      <p>
        {health.lastGood ? `Last good backup: ${new Date(health.lastGood).toLocaleString()}.` : "Never backed up."} <Link to={platformBackupPath}>Serendip's own backup</Link>
      </p>
    </div>
  );
}
