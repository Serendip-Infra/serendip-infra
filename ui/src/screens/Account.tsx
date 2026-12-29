import { useEffect, useState } from "react";
import { apiFetch, apiSend, ApiError, isShown, type NetworkError } from "../api/client";
import type { AccessChange, Account } from "../api/people";
import { ActionConfirm } from "../components/ActionConfirm";
import { DialogForm } from "../components/DialogForm";
import { TextField } from "../components/Field";
import { FormFailure, RequestError } from "../components/RequestError";
import { PageHeader } from "../components/Shell";
import { Initials } from "../components/Small";
import { EmptyState, LoadingState, Notice } from "../components/States";
import { usePoll } from "../hooks/usePoll";
import { askPassword, backFor, needsPassword } from "../lib/passwordAgain";
import { Link } from "../lib/router";
import { changeWait, ProviderLink, RolesTable, Section, usePlaces } from "./people/parts";
import { signInAddress } from "./SignIn";

// Your account (spec 040): one's own sign-in. (Azure: My Account.)

const pressed = "new-password";
/** The server's own rule, api/account_handler.go. */
const shortest = 12;

export function AccountPage() {
  const account = usePoll((s) => apiFetch<Account>("GET", "/v1/account", undefined, s), 60_000, "account");
  const places = usePlaces();
  const [choosing, setChoosing] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const [over, setOver] = useState<{ title: string; text: string }>();
  const [stillIn, setStillIn] = useState(false);
  // Back from entering the old password: the form for the new one is next.
  useEffect(() => {
    if (backFor(pressed)) setChoosing(true);
  }, []);

  if (over)
    return (
      <EmptyState
        title={over.title}
        action={
          <a className="button button--primary" href={signInAddress("/")}>
            Sign in
          </a>
        }
      >
        {over.text}
      </EmptyState>
    );
  if (account.error) return <RequestError error={account.error} what="your account" />;
  if (!account.data) return <LoadingState what="your account" />;
  const a = account.data;
  const name = a.name || a.username;
  return (
    <>
      <PageHeader title="Your account" />
      <div className="who">
        <Initials name={name} kind="person" />
        <span>
          <strong>{name}</strong>
          <span className="cell-detail">{[a.name && a.username, a.email].filter(Boolean).join(", ")}</span>
        </span>
      </div>
      {stillIn && (
        <Notice tone="danger">
          <p>Your password is changed, but your earlier sign-ins couldn't be ended. Sign out everywhere below.</p>
        </Notice>
      )}

      <Section
        title="Password"
        action={
          a.managed && (
            <button type="button" className="button" onClick={() => askPassword(pressed)}>
              Change password
            </button>
          )
        }
      >
        {a.managed ? (
          <p className="state-body">You enter the old one first.</p>
        ) : (
          <p className="state-body">
            Yours is kept at <ProviderLink at={a.managedAt} />. Change it there.
          </p>
        )}
      </Section>
      <Section
        title="Sign-ins"
        action={
          <button type="button" className="button" onClick={() => setLeaving(true)}>
            Sign out everywhere
          </button>
        }
      >
        <p className="state-body">Ends every console and CLI sign-in of yours, this one too.</p>
      </Section>
      <Section title="What you can do">
        {a.roles.length === 0 ? <p className="state-body">Nothing yet. An Owner can give you a role.</p> : <RolesTable rows={a.roles.map((r) => ({ key: r.id, role: r.role, scope: r.scope, ...(r.group ? { via: r.group } : {}) }))} places={places} />}
      </Section>
      <Section title="Your groups">
        {a.groupsUnknown ? (
          <p className="state-body">They couldn't be read now.</p>
        ) : a.groups.length === 0 ? (
          <p className="state-body">None.</p>
        ) : (
          <ul className="plain-list">
            {a.groups.map((g) => (
              <li key={g.id}>{a.managed ? <Link to={`/groups/${encodeURIComponent(g.id)}`}>{g.name}</Link> : g.name}</li>
            ))}
          </ul>
        )}
      </Section>

      {choosing && (
        <NewPassword
          onCancel={() => setChoosing(false)}
          onDone={(signedOut) => {
            setChoosing(false);
            if (signedOut) setOver({ title: "Your password is changed", text: "Sign in with the new one." });
            else setStillIn(true);
          }}
        />
      )}
      {leaving && (
        <ActionConfirm<AccessChange>
          label="Sign out everywhere?"
          request={{ method: "POST", path: "/v1/account/signOut" }}
          // apiSend: no poll asks at once, so this page can say what happened.
          send={() => apiSend<AccessChange>("/v1/account/signOut", undefined, undefined, changeWait)}
          confirm="Sign out everywhere"
          busyLabel="Signing out…"
          onCancel={() => setLeaving(false)}
          onDone={() => setOver({ title: "You're signed out everywhere", text: "Your sign-ins on other computers and in the CLI have ended." })}
        >
          <p>This browser too. You can sign in again at once.</p>
          {!a.managed && <Notice>CLI sign-ins last until they expire: your identity provider can't end them.</Notice>}
        </ActionConfirm>
      )}
    </>
  );
}

/** The new password, typed twice. It lives only here, until it's sent. */
function NewPassword({ onDone, onCancel }: { onDone: (signedOut: boolean) => void; onCancel: () => void }) {
  const [password, setPassword] = useState("");
  const [again, setAgain] = useState("");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiError | NetworkError>();
  const short = [...password].length < shortest ? `Use at least ${shortest} characters.` : undefined;
  const differs = !short && password !== again ? "They aren't the same." : undefined;
  const late = needsPassword(failure);

  async function change() {
    setTouched(true);
    if (short || differs) return document.getElementById(short ? "new-password" : "new-password-again")?.focus();
    setBusy(true);
    setFailure(undefined);
    try {
      onDone((await apiSend<{ signedOut: boolean }>("/v1/account/password", { password }, undefined, changeWait)).signedOut);
    } catch (err) {
      if (isShown(err)) setFailure(err);
      setBusy(false);
    }
  }
  return (
    <DialogForm
      title="Choose a new password"
      submit="Change password"
      busyLabel="Changing…"
      busy={busy}
      failure={
        late ? (
          <Notice>
            <p>It's been too long since you entered the old one.</p>
            <button type="button" className="button" onClick={() => askPassword(pressed)}>
              Enter it again
            </button>
          </Notice>
        ) : (
          failure && <FormFailure error={failure} />
        )
      }
      request={{ method: "POST", path: "/v1/account/password", body: { password: "(hidden)" } }}
      onSubmit={change}
      onCancel={onCancel}
    >
      <p>Then you sign in again, everywhere.</p>
      <TextField id="new-password" label="New password" type="password" autoComplete="new-password" hint={`At least ${shortest} characters.`} value={password} onChange={(e) => setPassword(e.target.value)} {...(touched && short ? { error: short } : {})} required />
      <TextField id="new-password-again" label="The same again" type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} {...(touched && differs ? { error: differs } : {})} required />
    </DialogForm>
  );
}
