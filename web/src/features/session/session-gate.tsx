import { useEffect, useState, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router";

import { isApiError } from "@/api/errors";
import { useMe } from "@/api/hooks";
import { onSignedOut } from "@/api/session";
import { ProblemScreen } from "@/features/session/problem-screen";
import { ScreenFrame } from "@/features/session/screen-frame";
import { SignInRefused, type Refusal } from "@/features/session/sign-in-refused";
import { SessionPendingContext } from "@/features/session/session-pending";
import { SignInScreen } from "@/features/session/sign-in-screen";
import { useSignOut } from "@/features/session/sign-out";
import { claimDrafts } from "@/lib/drafts";
import { messageOf } from "@/lib/report";
import { pageTag, wipeSnapshot } from "@/lib/snapshot";
import { VisuallyHidden } from "@/ui/visually-hidden";

/** The refusal /?error=… names, on / only; null for anything else. */
function refusalIn(location: { pathname: string; search: string }): Refusal | null {
  if (location.pathname !== "/") return null;
  const error = new URLSearchParams(location.search).get("error");
  return error === "not_invited" || error === "sign_in_failed" ? error : null;
}

/**
 * Shows the signed-in app (its children: the shell's header and main) only
 * to someone signed in, and otherwise the screen for why not (web design
 * 7). Inside the router, around everything that needs a session:
 *
 *   <SessionGate><Header … /><main>…</main></SessionGate>
 *
 *   - /?error=not_invited or /?error=sign_in_failed, where a refused
 *     sign-in comes back: that refusal's page, whatever /me says; the error
 *     is then taken out of the address without a reload.
 *   - With the Overview's snapshot painted (lib/snapshot.ts), GET /me's
 *     answer is the snapshot's from the first render, so the app shows at
 *     once, and the answer's own read replaces it.
 *   - While GET /me is first asked, the page carrying an account tag (the
 *     server has said, without the database, that this browser holds a
 *     session): the app's shell, with skeletons where data will come and
 *     no screen yet (session-pending.ts). Without a tag: the frame, with an
 *     empty, busy main, as for someone signed out.
 *   - Signed out (a 401 from /me, or from any later request through the
 *     client's signal): the sign-in screen. The screens it replaces keep
 *     their unsent text in drafts (lib/drafts.ts), so nothing typed is
 *     lost across the trip to sign in.
 *   - Not allowed (a 403 from /me): the snapshot removed, the server's
 *     message, nothing that signs in, and Sign out, the way to another account (an account taken
 *     off the allowlist). A 403 from any other request is that request's
 *     own toast.
 *   - No usable answer from /me: what went wrong, and "Try again". Once /me
 *     has answered, a later failure to refresh it leaves the app showing.
 */
export function SessionGate({ children }: { children: ReactNode }) {
  const location = useLocation();
  const navigate = useNavigate();
  const me = useMe();
  const signOut = useSignOut();
  const [signedOut, setSignedOut] = useState(false);
  // Read once: the page's tag does not change for its life.
  const [tagged] = useState(() => pageTag() !== "");

  // A refusal stays shown after the address no longer holds it.
  const inAddress = refusalIn(location);
  const [refused, setRefused] = useState(inAddress);
  if (inAddress && inAddress !== refused) setRefused(inAddress);

  useEffect(() => onSignedOut(() => setSignedOut(true)), []);

  useEffect(() => {
    if (!refusalIn(location)) return;
    const search = new URLSearchParams(location.search);
    search.delete("error");
    const rest = search.toString();
    void navigate(
      { pathname: location.pathname, search: rest ? "?" + rest : "", hash: location.hash },
      { replace: true },
    );
  }, [location, navigate]);

  const err = me.error;
  const forbidden = isApiError(err) && err.kind === "forbidden";
  useEffect(() => {
    if (forbidden) wipeSnapshot();
  }, [forbidden]);

  if (refused) return <SignInRefused reason={refused} />;

  if (signedOut || (isApiError(err) && err.kind === "signed-out")) return <SignInScreen />;
  if (forbidden) {
    return <ProblemScreen heading="Not allowed" message={err.message} onSignOut={signOut} />;
  }
  if (me.data) {
    // Before the screens render and read their drafts: the drafts are
    // this user's, and any other account's in this tab go (lib/drafts.ts).
    // It does something only the first time, so rendering again is safe.
    claimDrafts(me.data.id);
    // The same element as the pending session's, so that the shell drawn
    // before /me answered stays mounted (a search being typed keeps its
    // focus) and only what waited for /me appears.
    return <SessionPendingContext value={false}>{children}</SessionPendingContext>;
  }
  if (me.isError) {
    return (
      <ProblemScreen
        heading={messageOf(err)}
        onRetry={() => void me.refetch()}
        busy={me.isFetching}
      />
    );
  }
  if (tagged) {
    return <SessionPendingContext value={true}>{children}</SessionPendingContext>;
  }
  return (
    <ScreenFrame busy>
      <VisuallyHidden>Loading…</VisuallyHidden>
    </ScreenFrame>
  );
}
