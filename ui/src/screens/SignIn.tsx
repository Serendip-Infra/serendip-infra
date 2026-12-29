import { useEffect } from "react";
import { Icon } from "../components/Icon";
import { LoadingState, Notice } from "../components/States";
import { leaveFor } from "../lib/leave";

// Fixed reason codes from /auth/callback (api/console.go signinError).
// Unknown codes get the generic message: nothing from the URL is shown.
const reasons: Record<string, string> = {
  provider_unavailable: "Sign-in isn't ready yet. Try again in a minute.",
  expired: "That sign-in took too long or was already used.",
  invalid_request: "The sign-in couldn't be verified.",
  denied: "The sign-in was cancelled or refused.",
  blocked: "You're blocked from Serendip. Ask an administrator.",
  signed_out: "You were just signed out everywhere, and that's still finishing. Try again in a minute.",
};

/** Where a sign-in starts; `returnTo` is where to land afterwards (validated server side too). */
export const signInAddress = (returnTo: string) => `/auth/login?return=${encodeURIComponent(returnTo)}`;

/** Takes the browser to the identity provider's page, in place of this one, so Back doesn't return here and go round. */
export function ToSignIn({ returnTo }: { returnTo: string }) {
  const to = signInAddress(returnTo);
  useEffect(() => leaveFor(to), [to]);
  return <LoadingState what="the sign-in page" />;
}

/** Why a sign-in failed, and the way to try again. */
export function SignInFailed({ error }: { error: string }) {
  return (
    <main className="signin" id="main">
      <div className="signin-card">
        <div className="rail-brand page-title-row">
          <Icon name="layers" size={20} />
          <h1 className="page-title">You're not signed in</h1>
        </div>
        <Notice tone="danger">{reasons[error] ?? reasons.invalid_request}</Notice>
        {/* A full navigation, not a fetch: the login happens at the identity provider. */}
        <a className="button button--primary" href={signInAddress("/")}>
          Try again
        </a>
      </div>
    </main>
  );
}
