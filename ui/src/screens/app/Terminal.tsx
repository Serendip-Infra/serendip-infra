import { useEffect, useRef, useState } from "react";
import { ApiError, apiFetch, isShown } from "../../api/client";
import { ApiEquivalent } from "../../components/ApiEquivalent";
import { SelectField } from "../../components/Field";
import { RequestError } from "../../components/RequestError";
import { WithPanel } from "../../components/SidePanel";
import { Expand } from "../../components/Small";
import { EmptyState, LoadingState } from "../../components/States";
import { StatusText } from "../../components/Status";
import { usePermissions } from "../../hooks/usePermissions";
import { usePoll } from "../../hooks/usePoll";
import { projectPath } from "../../lib/addresses";
import { reloadAfterUpgrade } from "../../lib/lazy";
import { openTerminal } from "../../lib/permissions";
import { askPassword, backFor, needsPassword } from "../../lib/passwordAgain";
import { Link, navigate } from "../../lib/router";
import { closeShell, joinShell, openShell, terminalsPath, type OpenedShell, type ShellEnd, type ShellInstance } from "../../lib/shell";
import type { ShellScreen } from "../../lib/shellScreen";
import { appPath, inEnv } from "./data";
import { Observed, type ObservedProps, type Place } from "./Observed";

/** Where to open it. */
interface Chosen {
  instance: string;
  container: string;
}

/** TerminalPage opens a shell in a running instance of an app (spec 035 items 17 to 23, ADR 0036). */
export function TerminalPage(p: ObservedProps) {
  const path = (section: string) => appPath(p.project, p.app.metadata.id, p.comp.metadata.id, section);
  return (
    <Observed {...p} title="Terminal" section="terminal">
      {(at) => <TerminalAt key={at.id} at={at} project={p.project} deployments={path("deployments")} here={inEnv(path("terminal"), at.env.id)} />}
    </Observed>
  );
}

function TerminalAt({ at, project, deployments, here }: { at: Place; project: string; deployments: string; here: string }) {
  // Asked first: the server records a request that isn't allowed, and this page would repeat it.
  const access = usePermissions({ kind: "Deployment", id: at.id });
  const allowed = access.can(openTerminal);
  const [chosen, setChosen] = useState<Chosen>();
  const [run, setRun] = useState(0);
  function open(c: Chosen) {
    // With all environments chosen, an app deployed to an earlier one would take this one's place.
    navigate(here, { replace: true });
    setChosen(c);
  }
  if (chosen) return <Shell key={run} deployment={at.id} at={chosen} onAgain={() => setRun(run + 1)} onBack={() => setChosen(undefined)} />;
  if (allowed === false) return <EmptyState title="You can't open a terminal here">You need a role that allows it: Terminal User or Owner.</EmptyState>;
  if (allowed === undefined && !access.failed) return <LoadingState what="your access" />;
  return <Choose at={at} project={project} deployments={deployments} onOpen={open} />;
}

/** What tells one instance from the others: the end of its name, where they differ. */
function apart(name: string, all: ShellInstance[]): string {
  const parts = all.map((i) => i.name.split("-"));
  let same = 0;
  while (parts.every((p) => p.length > same + 1 && p[same] === parts[0]![same])) same++;
  return name.split("-").slice(same).join("-");
}

/** What a person should know first, and which instance, when there's more than one. */
function Choose({ at, project, deployments, onOpen }: { at: Place; project: string; deployments: string; onOpen: (c: Chosen) => void }) {
  const path = terminalsPath(at.id);
  const list = usePoll((s) => apiFetch<{ instances: ShellInstance[] }>("GET", path, undefined, s), 10_000, `terminals-${at.id}`);
  const [picked, setPicked] = useState<Chosen>();
  const refused = list.error instanceof ApiError ? list.error : undefined;
  if (refused?.status === 403)
    return (
      <EmptyState title={`No terminals in ${at.env.name}`} action={<Link to={projectPath(project, "settings")}>Project settings</Link>}>
        {refused.detail}
      </EmptyState>
    );
  if (refused?.status === 409 || list.data?.instances.length === 0)
    return (
      <EmptyState title="Nothing is running" action={<Link to={deployments}>Deployments</Link>}>
        A terminal opens in a running instance. This page looks again by itself.
      </EmptyState>
    );
  if (list.error) return <RequestError error={list.error} what="running instances" />;
  if (!list.data) return <LoadingState what="the running instances" />;

  const instances = list.data.instances;
  const instance = instances.find((i) => i.name === picked?.instance) ?? instances[0]!;
  const container = instance.containers.find((c) => c === picked?.container) ?? instance.containers[0] ?? "";
  const chosen = { instance: instance.name, container };
  return (
    <section className="section" aria-labelledby="terminal-first">
      <h2 id="terminal-first" className="section-title">
        Before you open it
      </h2>
      <ul className="notes">
        <li>You enter your password again, unless you did in the last 5 minutes.</li>
        <li>That you open it is recorded. What you type and see isn't.</li>
        <li>It can read every secret given to this app.</li>
        <li>Changes to the app's own files are lost when it restarts.</li>
        <li>It closes when you leave this page, after 10 minutes without typing, and after 60 minutes at most.</li>
        <li>What you start in it ends with it. Not what runs as another user or with a cleared environment.</li>
      </ul>
      {(instances.length > 1 || instance.containers.length > 1) && (
        <div className="form-row">
          {instances.length > 1 && (
            <SelectField id="terminal-instance" label="Instance" value={instance.name} onChange={(e) => setPicked({ instance: e.target.value, container })} options={instances.map((i) => ({ value: i.name, label: apart(i.name, instances) }))} />
          )}
          {instance.containers.length > 1 && <SelectField id="terminal-container" label="Container" value={container} onChange={(e) => setPicked({ instance: instance.name, container: e.target.value })} options={instance.containers.map((c) => ({ value: c, label: c }))} />}
        </div>
      )}
      <div className="form-actions">
        <button type="button" className="button button--primary" onClick={() => onOpen(chosen)}>
          Open terminal
        </button>
      </div>
      <Expand title="From your own computer">
        <p>The same terminal, in yours:</p>
        <code translate="no">serendip deployments terminal {at.id}</code>
      </Expand>
      <ApiEquivalent request={{ method: "POST", path, body: chosen }} />
    </section>
  );
}

/**
 * One terminal, from opening it until its end. What it showed stays until the person goes on.
 * Opening it takes the password again (spec 040 T011). That leaves the page, and the person presses
 * Open once more on the way back: that it's opened is recorded.
 */
function Shell({ deployment, at, onAgain, onBack }: { deployment: string; at: Chosen; onAgain: () => void; onBack: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const screen = useRef<ShellScreen>(undefined);
  const leave = useRef<() => void>(undefined);
  const [open, setOpen] = useState<OpenedShell>();
  const [end, setEnd] = useState<ShellEnd>();
  const [aloud, setAloud] = useState(false);

  useEffect(() => {
    const left = new AbortController();
    let gone = false;
    let shell: ReturnType<typeof joinShell> | undefined;
    let mine: ShellScreen | undefined;
    const finish = (e: ShellEnd) => {
      if (gone) return;
      mine?.stop();
      setEnd(e);
    };
    async function start() {
      let lib: typeof import("../../lib/shellScreen");
      try {
        lib = await import("../../lib/shellScreen");
      } catch {
        if (await reloadAfterUpgrade()) return;
        return finish({ reason: "failed", message: "The terminal's code couldn't be loaded. Reload the page." });
      }
      if (gone) return;
      mine = await lib.openShellScreen(box.current!, { input: (data, byItself) => shell?.type(data, byItself), resized: () => shell?.resized(), leave: () => button.current?.focus() });
      if (gone) return mine.dispose();
      screen.current = mine;
      const asked = mine.size();
      const pressed = `terminal ${deployment}`;
      const back = backFor(pressed);
      let opened: OpenedShell;
      try {
        opened = await openShell(deployment, { ...at, ...asked });
      } catch (err) {
        // Just back from there: the answer says why it wasn't enough.
        if (gone || back || !needsPassword(err)) throw err;
        return askPassword(pressed);
      }
      // The page was left meanwhile: nobody will read it.
      if (gone) return closeShell(deployment, opened.id);
      setOpen(opened);
      leave.current = () => left.abort();
      shell = joinShell(deployment, opened.id, mine, left.signal);
      const now = mine.size();
      if (now.cols !== asked.cols || now.rows !== asked.rows) shell.resized();
      mine.focus();
      finish(await shell.ended);
    }
    start().catch((err: unknown) => {
      if (!isShown(err)) {
        finish({ reason: "failed", message: "The terminal couldn't be shown in this browser." });
        throw err;
      }
      finish({ reason: "failed", message: err instanceof ApiError ? (err.detail ?? err.title) : err.message });
    });
    return () => {
      gone = true;
      left.abort(); // the server ends it when nobody reads it
      mine?.dispose();
      screen.current = undefined;
    };
  }, []);

  // Ctrl+W deletes a word in a shell, and closes the tab in a browser.
  const running = open !== undefined && end === undefined;
  useEffect(() => {
    if (!running) return;
    const ask = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", ask);
    return () => window.removeEventListener("beforeunload", ask);
  }, [running]);
  // The keyboard was in the terminal, which takes nothing more.
  useEffect(() => {
    if (end) button.current?.focus();
  }, [end]);

  const elsewhere = end?.reason === "instanceGone" || end?.reason === "failed" || end?.reason === "noShell";
  return (
    <WithPanel fill panel={undefined}>
      <div className="shell-bar">
        <div role="status">
          {end ? <StatusText kind={end.reason === "exited" || end.reason === "closed" ? "unknown" : "warn"}>{end.message}</StatusText> : open ? <StatusText kind="ok">Connected</StatusText> : <StatusText kind="progress">Opening…</StatusText>}
        </div>
        <span className="field-hint shell-place" translate="no">
          {at.instance}, {at.container}
        </span>
        {!end && (
          <button
            type="button"
            className="button"
            aria-pressed={aloud}
            disabled={!open}
            onClick={() => {
              screen.current?.readAloud(!aloud);
              setAloud(!aloud);
            }}
          >
            Screen reader mode
          </button>
        )}
        {!end ? (
          <button ref={button} type="button" className="button" onClick={() => (open ? void closeShell(deployment, open.id).catch(() => leave.current?.()) : onBack())}>
            {open ? "Close terminal" : "Cancel"}
          </button>
        ) : (
          <button ref={button} type="button" className="button button--primary" onClick={elsewhere ? onBack : onAgain}>
            {elsewhere ? "Back" : "Open again"}
          </button>
        )}
      </div>
      <div className="shell-box" role="group" aria-label="Terminal">
        <div ref={box} />
      </div>
      <p className="field-hint">
        <kbd>Ctrl+Shift+Enter</kbd> takes the keyboard out of the terminal.
      </p>
    </WithPanel>
  );
}
