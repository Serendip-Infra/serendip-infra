import { useState, type ReactNode } from "react";
import { apiList, isShown } from "../../api/client";
import type { Component, Deployment, Scope, Secret } from "../../api/types";
import { ActionConfirm } from "../../components/ActionConfirm";
import type { ApiRequest } from "../../components/ApiEquivalent";
import { DialogForm } from "../../components/DialogForm";
import { SelectField, TextAreaField, TextField } from "../../components/Field";
import { Guarded } from "../../components/Guarded";
import { Icon } from "../../components/Icon";
import { More, type MenuItem } from "../../components/Menu";
import { NeedsOfficer, createSecretRequest, useMakeSecret, useMaySecret } from "../../components/NewSecret";
import { FormFailure, RequestError } from "../../components/RequestError";
import { ReplaceValue, SavedAlready, freeSecretName, makeNamed } from "../../components/SecretItem";
import { strayHint } from "../../components/SecretValue";
import { PageHeader } from "../../components/Shell";
import { EnvironmentName, Expand, say } from "../../components/Small";
import { EmptyState, LoadingState, Notice } from "../../components/States";
import { usePermissions, usePermissionsAt } from "../../hooks/usePermissions";
import { useAfterWrites, usePoll } from "../../hooks/usePoll";
import { projectPath } from "../../lib/addresses";
import { action } from "../../lib/permissions";
import { Link } from "../../lib/router";
import { secretKeyOK } from "../../lib/secretEnv";
import { shownValueRequest, usualKey, valueErrors, valueRow } from "../../lib/secretValue";
import { ChangedMeanwhile, changed, gotBy, holderPath, mayBeBehind, nameProblem, reaches, saveVariable, variablesOf, type Held, type Variable, type VariablePlace } from "../../lib/variables";
import { SecretPeek } from "../../components/SecretPeek";
import { findCondition, StatusText } from "../../components/Status";
import { UnusedSecret } from "../../components/UnusedSecret";
import { SecretFrom, useFormSecrets } from "../SecretEnv";
import { appPath, environmentOf, useOverview } from "./data";

/** What's open: a dialog for a new one (like another, in one environment), for one there is, or a question. */
type Open = { kind: "add"; like?: Variable } | { kind: "edit" | "replace" | "remove"; v: Variable } | { kind: "leftover"; v: Variable; secret: Secret };

/**
 * AppVariables is everything an app gets as a variable, plain and secret
 * together (spec 035 T053), as Vercel lists a project's and Azure an app's
 * settings. Each is saved by itself. With an environment chosen in the
 * menu it's what the app gets there.
 */
export function AppVariables({ project, appId, comp, env }: { project: string | undefined; appId: string; comp: Component; env?: string | undefined }) {
  const id = comp.metadata.id;
  const name = comp.metadata.name;
  const o = useOverview(project);
  const deps = usePoll((s) => apiList<Deployment>("/v1/deployments", s), 5_000, `variables-${id}`);
  useAfterWrites(deps);
  const mine = (deps.data ?? []).filter((d) => d.spec.component === id);
  const places = (o.data?.environments ?? []).flatMap((e): VariablePlace[] => {
    const d = mine.find((x) => environmentOf(x) === e.id);
    return d ? [{ id: d.metadata.id, env: e, follows: !d.spec.release, release: d.status.release }] : [];
  });
  const everywhere = usePermissions({ kind: "Component", id }).can(action("Component", "write"));
  const canAt = usePermissionsAt(places.map((p): Scope => ({ kind: "Deployment", id: p.id })));
  const may = (at: string | undefined) => (at ? canAt(at)(action("Deployment", "write")) : everywhere);
  const secrets = useFormSecrets(project);
  const maySecret = useMaySecret(project ? { kind: "Project", id: project } : {});
  const [open, setOpen] = useState<Open>();
  const [find, setFind] = useState("");

  const secretOf = (v: Variable) => {
    const held = v.held;
    return held && "secret" in held ? secrets.known.find((s) => s.metadata.id === held.secret) : undefined;
  };

  const failed = (o.data ? undefined : o.error) ?? (deps.data ? undefined : deps.error);
  if (failed || (project && !o.data) || !deps.data)
    return (
      <>
        <PageHeader title="Variables" />
        {failed ? <RequestError error={failed} what="where it runs" /> : <LoadingState what="the variables" />}
      </>
    );

  const here = env ? places.find((p) => p.env.id === env) : undefined;
  const chosen = env ? o.data?.environments.find((e) => e.id === env) : undefined;
  const all = variablesOf(comp, mine.filter((d) => places.some((p) => p.id === d.metadata.id)));
  const list = chosen ? gotBy(all, here?.id) : all;
  const shown = list.filter((v) => v.name.toLowerCase().includes(find.trim().toLowerCase()));
  const targets = [undefined, ...places.map((p) => p.id)];
  const mayAny = targets.some((t) => may(t)) ? true : targets.some((t) => may(t) === undefined) ? undefined : false;
  const close = () => setOpen(undefined);
  const placeName = (at: string | undefined) => places.find((p) => p.id === at)?.env.name;

  const where = (v: Variable): ReactNode => {
    const p = places.find((x) => x.id === v.at);
    if (p) return <>Only <EnvironmentName {...p.env} /></>;
    return !chosen && all.some((x) => x.at && x.name === v.name) ? "Everywhere else" : "Everywhere";
  };
  /** Where the app can't be updated because the secret has no such key, as each Deployment says. */
  const keyless = (v: Variable) =>
    v.held && "secret" in v.held
      ? places.filter((p) => {
          const c = findCondition(mine.find((d) => d.metadata.id === p.id)?.status.conditions, "SecretEnvDelivered");
          const gets = v.at ? v.at === p.id : !all.some((x) => x.name === v.name && x.at === p.id);
          return gets && c?.status === "False" && c.reason === "SecretKeyNotFound" && c.message?.endsWith(`(for ${v.name})`);
        })
      : [];
  const items = (v: Variable): MenuItem[] => {
    const allowed = may(v.at);
    const reason = allowed ? undefined : allowed === undefined ? "Checking your access…" : "Your roles here don't allow changing it.";
    const secret = secretOf(v);
    const free = v.at ? [] : places.filter((p) => !all.some((x) => x.name === v.name && x.at === p.id) && may(p.id));
    return [
      { label: "Edit", reason, onSelect: () => setOpen({ kind: "edit", v }) },
      ...(secret && maySecret.setValue ? [{ label: "Replace value", onSelect: () => setOpen({ kind: "replace", v }) }] : []),
      ...(free.length > 0 ? [{ label: "Different value in one environment", onSelect: () => setOpen({ kind: "add", like: v }) }] : []),
      { label: "Remove", danger: true, reason, onSelect: () => setOpen({ kind: "remove", v }) },
    ];
  };

  const dialog = () => {
    if (!open) return null;
    if (open.kind === "replace") {
      const held = open.v.held as { secret: string; key: string };
      const secret = secretOf(open.v);
      return secret && <ReplaceValue secret={secret} itemKey={held.key} onClose={close} />;
    }
    if (open.kind === "leftover") return <UnusedSecret secret={open.secret} variable={open.v.name} app={name} onDone={close} />;
    if (open.kind === "remove") {
      const v = open.v;
      const secret = secretOf(v);
      // A version from before still asks for it.
      const older = v.at ? [] : places.filter((p) => !p.follows);
      const keeps = v.at ? [] : places.filter((p) => all.some((x) => x.name === v.name && x.at === p.id));
      return (
        <ActionConfirm
          label={`Remove ${v.name}${v.at ? ` in ${placeName(v.at)}` : ""}`}
          request={{ method: "PUT", path: holderPath(id, v.at), body: changed(v.at ? mine.find((d) => d.metadata.id === v.at)! : comp, v.at, v, undefined) }}
          send={() => saveVariable(id, v.at, v, undefined)}
          confirm="Remove"
          busyLabel="Removing…"
          onDone={() => {
            say(`${v.name} removed`);
            if (secret && older.length === 0) setOpen({ kind: "leftover", v, secret });
            else close();
          }}
          onCancel={close}
        >
          <p>{reaches(v.at, places)}</p>
          {v.at && all.some((x) => !x.at && x.name === v.name) && <p>There it gets the value for everywhere again.</p>}
          {keeps.length > 0 && <p>{keeps.map((p) => p.env.name).join(", ")} {keeps.length === 1 ? "keeps its" : "keep their"} own value.</p>}
          {secret && older.length > 0 && (
            <p>
              Its secret stays, as {older.map((p) => p.env.name).join(", ")} may still use it. Delete it later in {project ? <Link to={projectPath(project, "secrets")}>Secrets</Link> : "Secrets"}.
            </p>
          )}
          {secret && older.length === 0 && <p>If nothing else uses its secret, you can delete that next.</p>}
        </ActionConfirm>
      );
    }
    return (
      <VariableDialog
        comp={comp}
        mine={mine}
        project={project}
        places={places}
        all={all}
        was={open.kind === "edit" ? open.v : undefined}
        keyless={open.kind === "edit" ? keyless(open.v).map((p) => p.env.name) : []}
        like={open.kind === "add" ? open.like : undefined}
        may={may}
        maySecret={maySecret}
        secrets={secrets}
        onClose={close}
      />
    );
  };

  const files = comp.spec.secretFiles?.files?.length ?? 0;
  return (
    <>
      <PageHeader
        title="Variables"
        meta={chosen ? <>What {name} gets in <EnvironmentName {...chosen} />.</> : `What ${name} gets when it starts.`}
        actions={
          <Guarded allowed={mayAny} label="Add variable" reason="Your roles here don't allow changing this app.">
            <button type="button" className="button button--primary" onClick={() => setOpen({ kind: "add" })}>
              <Icon name="plus" /> Add variable
            </button>
          </Guarded>
        }
      />
      {chosen && !here && <Notice>{name} doesn't run in {chosen.name} yet. It gets these once it does.</Notice>}
      {here && mayBeBehind(here, places) && list.some((v) => !v.at) && <Notice>{here.env.name} may run an older version. What's for everywhere reaches it when you promote.</Notice>}
      {list.length === 0 ? (
        <EmptyState title="No variables" />
      ) : (
        <>
          <input className="input variables-find" type="search" placeholder="Find a variable" aria-label="Find a variable" value={find} onChange={(e) => setFind(e.target.value)} />
          {shown.length === 0 ? (
            <p className="state-body" role="status">No variable has that in its name.</p>
          ) : (
            <ul className="variables" aria-label="Variables">
              {shown.map((v) => (
                <li key={`${v.name}/${v.at ?? ""}/${v.addressOf ?? ""}`}>
                  <span className="mono" translate="no">
                    {v.name}
                  </span>
                  <div>
                    <Value v={v} of={`${v.name}${v.at ? ` in ${placeName(v.at)}` : ""}`} known={secrets.known} address={o.data?.components.find((c) => c.id === v.addressOf)?.name} />
                    {keyless(v).length > 0 && (
                      <span className="plain-value">
                        <StatusText kind="error">Wrong key</StatusText>
                        {may(v.at) && (
                          <button type="button" className="link-button" aria-label={`Fix ${v.name}`} onClick={() => setOpen({ kind: "edit", v })}>
                            Fix
                          </button>
                        )}
                      </span>
                    )}
                  </div>
                  <div>{where(v)}</div>
                  {!v.addressOf && <More of={`${v.name}${v.at ? ` in ${placeName(v.at)}` : ""}`} items={items(v)} />}
                </li>
              ))}
            </ul>
          )}
        </>
      )}
      {project && (
        <p className="field-hint">
          Several apps need the same one? Save it in <Link to={projectPath(project, "secrets")}>Secrets</Link>.
        </p>
      )}
      {files > 0 && (
        <p className="field-hint">
          It also gets {files === 1 ? "a secret file" : `${files} secret files`}. <Link to={appPath(project, appId, id, project ? "configuration" : "edit")}>Configuration</Link>
        </p>
      )}
      {dialog()}
    </>
  );
}

function Value({ v, of, known, address }: { v: Variable; of: string; known: Secret[]; address: string | undefined }) {
  if (!v.held) return <span className="cell-detail">Set by Serendip: {address ? `${address}'s address` : "another app's address"}</span>;
  if ("plain" in v.held) return v.held.plain === "" ? <span className="cell-detail">Empty</span> : <PlainValue of={of} value={v.held.plain} />;
  const { secret, key } = v.held;
  // One typed here is just this variable's; only one from elsewhere says which.
  const own = key === usualKey && known.some((s) => s.metadata.id === secret && s.metadata.name === v.name);
  return (
    <SecretPeek key={`${secret}/${key}`} of={of} secret={secret} itemKey={key} written={known.find((s) => s.metadata.id === secret)?.status.lastSyncedAt}>
      {!own && (
        <span className="cell-detail">
          Saved secret <SecretFrom id={secret} itemKey={key} known={known} />
        </span>
      )}
    </SecretPeek>
  );
}

/** Dots until its eye is pressed, so nobody reads it over a shoulder. Whoever may read the app may see it. */
function PlainValue({ of, value }: { of: string; value: string }) {
  const [open, setOpen] = useState(false);
  const label = `${open ? "Hide" : "Show"} the value of ${of}`;
  return (
    <span className="plain-value">
      {open ? (
        <span className="mono" translate="no">
          {value}
        </span>
      ) : (
        <span className="secret-dots" aria-hidden="true">
          ••••••••
        </span>
      )}
      <button type="button" className="icon-button" aria-label={label} title={label} onClick={() => setOpen(!open)}>
        <Icon name={open ? "eyeOff" : "eye"} size={18} />
      </button>
    </span>
  );
}

const typed = "";
const everywhereValue = "";

/** Adds a variable or changes one, and saves it. */
function VariableDialog({
  comp,
  mine,
  project,
  places,
  all,
  was,
  keyless,
  like,
  may,
  maySecret,
  secrets,
  onClose,
}: {
  comp: Component;
  mine: Deployment[];
  project: string | undefined;
  places: VariablePlace[];
  all: Variable[];
  was: Variable | undefined;
  /** The environments it doesn't reach, as its secret has no such key. */
  keyless: string[];
  /** One for everywhere, to give another value in one environment. */
  like: Variable | undefined;
  may: (at: string | undefined) => boolean | undefined;
  maySecret: ReturnType<typeof useMaySecret>;
  secrets: ReturnType<typeof useFormSecrets>;
  onClose: () => void;
}) {
  const id = comp.metadata.id;
  const { choices, addMade } = secrets;
  const had = was?.held;
  const hadSecret = had && "secret" in had ? had : undefined;
  const offered = was ? [was.at] : [...(like ? [] : [undefined]), ...places.filter((p) => !like || !all.some((x) => x.name === like.name && x.at === p.id)).map((p) => p.id)].filter((t) => may(t));
  const [name, setName] = useState((was ?? like)?.name ?? "");
  const [at, setAt] = useState<string | undefined>(offered[0]);
  const [saved, setSaved] = useState(hadSecret?.secret ?? typed);
  const [key, setKey] = useState(hadSecret?.key ?? usualKey);
  const [text, setText] = useState(() => ({ ...valueRow(usualKey), value: had && "plain" in had ? had.plain : "" }));
  const likeSecret = like?.held !== undefined && "secret" in like.held;
  const [secretly, setSecretly] = useState(hadSecret !== undefined || likeSecret);
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ReactNode>();
  const wanted = name.trim();
  const store = useMakeSecret(project ? { kind: "Project", id: project } : undefined, wanted);

  const mayMake = project !== undefined && maySecret.create && maySecret.setValue;
  const isSecret = saved !== typed || secretly;
  const makes = saved === typed && secretly;
  const nameError = nameProblem(wanted, isSecret, at, all, was);
  const keyError = saved !== typed && !secretKeyOK(key) ? "Enter a key, at most 256 bytes." : undefined;
  const valueError = makes ? (mayMake ? valueErrors([text])[text.rowKey]?.value : "Your roles don't allow saving a new secret here.") : undefined;
  const same = makes && !store.made ? choices.find((s) => s.metadata.name === wanted && s.metadata.id !== hadSecret?.secret) : undefined;
  const heldAs = (secret: string): Held => (makes ? { secret, key: usualKey } : saved !== typed ? { secret: saved, key } : { plain: text.value });
  const holder = at ? mine.find((d) => d.metadata.id === at) : comp;
  const put: ApiRequest[] = holder ? [{ method: "PUT", path: holderPath(id, at), body: changed(holder, at, was, { name: wanted, held: heldAs(store.made?.metadata.id ?? "(the new secret's ID)") }) }] : [];
  const request = makes ? [...(store.made ? [] : [createSecretRequest(store.owner, freeSecretName(wanted, choices))]), shownValueRequest(store.made?.metadata.id, [text]), ...put] : put;
  const fixed = busy || store.made !== undefined;

  async function submit() {
    setTried(true);
    if (busy || nameError || keyError || valueError) return;
    setBusy(true);
    setFailure(undefined);
    let secret = "";
    if (makes) {
      const made = await makeNamed(store, wanted, choices, text);
      if (made === "taken") setFailure(<Notice tone="danger">Other secrets have this name. Choose another.</Notice>);
      if (!made || made === "taken") return setBusy(false);
      addMade(made);
      secret = made.metadata.id;
    }
    try {
      await saveVariable(id, at, was, { name: wanted, held: heldAs(secret) });
      say(`${wanted} saved`);
      onClose();
    } catch (err) {
      const why = err instanceof ChangedMeanwhile ? <Notice tone="danger">Someone changed it meanwhile. Close this and look again.</Notice> : isShown(err) ? <FormFailure error={err} /> : undefined;
      setFailure(
        <>
          {makes && <Notice tone="danger">The secret is saved, but {comp.metadata.name} doesn't get it yet.</Notice>}
          {why}
        </>,
      );
      setBusy(false);
    }
  }

  const place = places.find((p) => p.id === was?.at);
  return (
    <DialogForm
      title={was ? `Edit ${was.name}` : like ? `Another value for ${like.name}` : "Add variable"}
      submit="Save"
      busyLabel="Saving…"
      busy={busy}
      failure={failure ?? store.failure}
      request={request}
      onSubmit={() => void submit()}
      onCancel={onClose}
    >
      {!like && <TextField id="variable-name" label="Name" mono value={name} onChange={(e) => setName(e.target.value)} {...(tried && nameError ? { error: nameError } : {})} disabled={fixed} required />}
      {(choices.length > 0 || hadSecret) && (
        <SelectField
          id="variable-from"
          label="Value from"
          value={saved}
          onChange={(e) => {
            setSaved(e.target.value);
            setKey(e.target.value === hadSecret?.secret ? hadSecret.key : usualKey);
          }}
          options={[
            { value: typed, label: "Type a new one" },
            ...(hadSecret && !choices.some((s) => s.metadata.id === hadSecret.secret) ? [{ value: hadSecret.secret, label: `Secret ${hadSecret.secret}` }] : []),
            ...choices.map((s) => ({ value: s.metadata.id, label: `Saved secret: ${s.metadata.name}` })),
          ]}
          disabled={fixed}
        />
      )}
      {saved === typed ? (
        <>
          {same && !busy && <SavedAlready secret={same} onUse={() => setSaved(same.metadata.id)} />}
          <TextAreaField
            // Its eye starts closed again when it becomes a secret.
            key={secretly ? "secret" : "plain"}
            id="variable-value"
            label="Value"
            concealed={secretly}
            autoComplete="off"
            autoCorrect="off"
            autoCapitalize="off"
            value={text.value}
            onChange={(e) => setText({ ...text, value: e.target.value })}
            {...strayHint(text.value)}
            {...(tried && valueError ? { error: valueError } : {})}
            disabled={busy}
          />
          {/* One environment's can't differ in kind from everywhere's. */}
          {!likeSecret && (
            <label className="checkbox">
              <input type="checkbox" checked={secretly} disabled={fixed || (!mayMake && !secretly)} onChange={(e) => setSecretly(e.target.checked)} />
              Secret: seeing it later takes your password
            </label>
          )}
          {!project ? <p className="field-hint">An app in no project can only use a saved secret.</p> : maySecret.create === false ? <p className="field-hint">Your roles here don't allow creating a secret.</p> : maySecret.setValue === false && <NeedsOfficer scope={{ kind: "Project", id: project }} />}
        </>
      ) : (
        <>
          {keyless.length > 0 && saved === hadSecret?.secret && key === hadSecret.key && (
            <Notice>
              This secret has no key "{key}", so {comp.metadata.name} can't be updated in {keyless.join(", ")}. The eye shows its keys.
            </Notice>
          )}
          <Expand title="Key" open={keyless.length > 0 || key !== usualKey || keyError !== undefined}>
            <TextField id="variable-key" label="Key" mono hint={`Which part of the secret: "${usualKey}", unless it has several.`} value={key} onChange={(e) => setKey(e.target.value)} {...(keyError ? { error: keyError } : {})} />
          </Expand>
          <p className="field-hint">You need permission to read a secret's value to use it here.</p>
        </>
      )}
      {was ? (
        <p>{place ? <>Only in <EnvironmentName {...place.env} />.</> : "For everywhere."}</p>
      ) : (
        <SelectField
          id="variable-where"
          label="Where"
          value={at ?? everywhereValue}
          onChange={(e) => setAt(e.target.value || undefined)}
          options={offered.map((t) => ({ value: t ?? everywhereValue, label: t ? `Only ${places.find((p) => p.id === t)?.env.name}` : "Everywhere" }))}
          {...(like && tried && nameError ? { error: nameError } : {})}
          disabled={fixed}
        />
      )}
      <p className="field-hint">{reaches(at, places)}</p>
    </DialogForm>
  );
}
