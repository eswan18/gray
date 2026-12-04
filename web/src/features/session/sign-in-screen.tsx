import { useLocation } from "react-router";

import { ScreenFrame, ScreenHeading, screenButton } from "@/features/session/screen-frame";
import { browser } from "@/lib/browser";
import { signInUrl } from "@/lib/sign-in";
import { Button } from "@/ui/button";

/**
 * Shown when there is no session, or it has ended (a 401; web design 7):
 * one button, a top-level navigation to the server's sign-in, told to come
 * back here. Nothing navigates until it is pressed. Text not yet sent is
 * in its draft (lib/drafts.ts) and comes back with the screen it was typed
 * in.
 */
export function SignInScreen() {
  const location = useLocation();
  return (
    <ScreenFrame>
      <ScreenHeading>Sign in to see your tasks.</ScreenHeading>
      <Button
        variant="plain"
        className={screenButton}
        onClick={() => browser.assign(signInUrl(location))}
      >
        Sign in
      </Button>
    </ScreenFrame>
  );
}
