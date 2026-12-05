import { ScreenFrame, ScreenHeading, screenButton } from "@/features/session/screen-frame";
import { Button } from "@/ui/button";

/**
 * Shown when Gray cannot say who is signed in: not allowed (403, with the
 * server's message and nothing that signs in, since signing in again as
 * the same account would not help, web design 7; but Sign out, so that
 * another account can be used), or no usable answer (with "Try again").
 * Every string here is text, never HTML.
 */
export function ProblemScreen(props: {
  heading: string;
  message?: string;
  /** Offers "Try again", which calls this. */
  onRetry?: () => void;
  /** A retry is under way. */
  busy?: boolean;
  /** Offers "Sign out", which calls this: the way out of "Not allowed". */
  onSignOut?: () => void;
}) {
  return (
    <ScreenFrame busy={props.busy}>
      <ScreenHeading>{props.heading}</ScreenHeading>
      {props.message ? (
        <p className="text-muted [overflow-wrap:anywhere]">{props.message}</p>
      ) : null}
      {props.onRetry ? (
        <Button variant="plain" className={screenButton} onClick={props.onRetry}>
          Try again
        </Button>
      ) : null}
      {props.onSignOut ? (
        <Button variant="plain" className={screenButton} onClick={props.onSignOut}>
          Sign out
        </Button>
      ) : null}
    </ScreenFrame>
  );
}
