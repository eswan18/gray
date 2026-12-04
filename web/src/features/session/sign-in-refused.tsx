import { useLocation } from "react-router";

import { ScreenFrame, ScreenHeading, screenButton } from "@/features/session/screen-frame";
import { browser } from "@/lib/browser";
import { signInUrl } from "@/lib/sign-in";
import { Button } from "@/ui/button";

/** Why the server sent a sign-in back: /?error=<reason> (api/internal/auth/oauth.go). */
export type Refusal = "not_invited" | "sign_in_failed";

const words: Record<Refusal, { heading: string; body: string; button: string }> = {
  not_invited: {
    heading: "This account isn't invited",
    body: "Gray is invite-only, and the account you signed in with isn't on the list.",
    button: "Sign in with another account",
  },
  sign_in_failed: {
    heading: "Signing in didn't work",
    body: "Gray couldn't finish signing you in.",
    button: "Try again",
  },
};

/** A plain page for a refused sign-in (web design 7); its button starts a new one. */
export function SignInRefused({ reason }: { reason: Refusal }) {
  const location = useLocation();
  const w = words[reason];
  return (
    <ScreenFrame>
      <ScreenHeading>{w.heading}</ScreenHeading>
      <p className="text-muted">{w.body}</p>
      <Button
        variant="plain"
        className={screenButton}
        // signInUrl drops an error the address still holds.
        onClick={() => browser.assign(signInUrl(location))}
      >
        {w.button}
      </Button>
    </ScreenFrame>
  );
}
