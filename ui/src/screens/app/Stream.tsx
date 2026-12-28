import { useState } from "react";
import { apiFetch } from "../../api/client";
import type { LogLine, RuntimeEvent, RuntimeObject } from "../../api/types";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { RequestError } from "../../components/RequestError";
import { say } from "../../components/Small";
import { LoadingState } from "../../components/States";
import { StatusText } from "../../components/Status";
import { usePermissions } from "../../hooks/usePermissions";
import { useNow, usePoll } from "../../hooks/usePoll";
import { healthKind } from "../../lib/health";
import { readRuntime } from "../../lib/permissions";
import { formatAge } from "../../lib/time";
import { scrollable } from "../../lib/scrollable";

const enc = encodeURIComponent;

/** What one Deployment runs as on the platform (spec 020): its objects, their health and recent events. */
export function Running({ id }: { id: string }) {
  const now = useNow();
  const access = usePermissions({ kind: "Deployment", id });
  const canRead = access.can(readRuntime);
  const objects = usePoll(
    (s) => (canRead ? apiFetch<{ objects: RuntimeObject[] }>("GET", `/v1/deployments/${enc(id)}/runtime`, undefined, s) : Promise.resolve(undefined)),
    10_000,
    `runtime-${id}-${canRead}`,
  );
  const events = usePoll(
    (s) => (canRead ? apiFetch<{ events: RuntimeEvent[] }>("GET", `/v1/deployments/${enc(id)}/events`, undefined, s) : Promise.resolve(undefined)),
    10_000,
    `events-${id}-${canRead}`,
  );

  return (
    <>
      <section className="section" aria-labelledby="rt-objects">
        <h2 id="rt-objects" className="section-title">
          Objects
        </h2>
        {canRead === false ? (
          <p className="state-body">Your roles here don't allow reading what this deployment runs as.</p>
        ) : objects.error ? (
          <RequestError error={objects.error} what="runtime objects" />
        ) : !objects.data ? (
          <LoadingState what="runtime objects" />
        ) : objects.data.objects.length === 0 ? (
          <p className="state-body">The platform reports nothing running for this deployment yet.</p>
        ) : (
          <div className="table-wrap" ref={scrollable}>
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Kind</th>
                  <th scope="col">Name</th>
                  <th scope="col">Health</th>
                  <th scope="col">Message</th>
                </tr>
              </thead>
              <tbody>
                {objects.data.objects.map((o) => (
                  <tr key={`${o.kind}/${o.name}`}>
                    <td>{o.kind}</td>
                    <td className="mono" translate="no">
                      {o.name}
                    </td>
                    <td>
                      <StatusText kind={healthKind(o.health)}>{o.health || "Unknown"}</StatusText>
                    </td>
                    <td>{o.message ?? ""}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <ApiEquivalent request={{ method: "GET", path: `/v1/deployments/${id}/runtime` }} />
      </section>

      <section className="section" aria-labelledby="rt-events">
        <h2 id="rt-events" className="section-title">
          Events
        </h2>
        {canRead === false ? null : events.error ? (
          <RequestError error={events.error} what="events" />
        ) : !events.data ? (
          <LoadingState what="events" />
        ) : (
          <EventsTable events={events.data.events} now={now} />
        )}
      </section>
    </>
  );
}

/** Events, newest first, with the rest on request. */
export function EventsTable({ events, now }: { events: RuntimeEvent[]; now: Date }) {
  const [allEvents, setAllEvents] = useState(false);
  if (events.length === 0) return <p className="state-body">No recent events.</p>;
  return (
    <>
      <div className="table-wrap" ref={scrollable}>
        <table className="table">
          <thead>
            <tr>
              <th scope="col">When</th>
              <th scope="col">Type</th>
              <th scope="col">Reason</th>
              <th scope="col">Object</th>
              <th scope="col">Message</th>
            </tr>
          </thead>
          <tbody>
            {(allEvents ? events : events.slice(0, EVENTS_SHOWN)).map((e, i) => (
              <tr key={i}>
                <td>
                  <time dateTime={e.time} title={e.time}>
                    {formatAge(e.time, now)}
                  </time>
                  {(e.count ?? 0) > 1 && ` (${e.count} times)`}
                </td>
                <td>{e.type === "Warning" ? <StatusText kind="warn">Warning</StatusText> : e.type}</td>
                <td className="mono">{e.reason}</td>
                <td className="mono" translate="no">{`${e.objectKind} ${e.objectName}`}</td>
                <td>{e.message}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {events.length > EVENTS_SHOWN && (
        <div>
          <button type="button" className="button" onClick={() => setAllEvents(!allEvents)}>
            {allEvents ? `Show the newest ${EVENTS_SHOWN}` : `Show all ${events.length} events`}
          </button>
        </div>
      )}
    </>
  );
}

/** Events shown before "Show all": the newest, which is what explains the state now. */
const EVENTS_SHOWN = 10;

/** Only the lines in view are in the page, so selecting them all needs a button. */
export function CopyLines({ lines }: { lines: LogLine[] }) {
  return (
    <button
      type="button"
      className="button"
      onClick={() =>
        void navigator.clipboard.writeText(lines.map((l) => `${l.time} ${l.instance} ${l.line}`).join("\n")).then(
          () => say("Copied"),
          () => say("The browser didn't allow copying"),
        )
      }
    >
      Copy
    </button>
  );
}
