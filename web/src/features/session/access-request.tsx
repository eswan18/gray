import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent } from "react";

import { isApiError } from "@/api/errors";
import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import type { OwnAccess } from "@/api/types.gen";
import { ProblemScreen } from "@/features/session/problem-screen";
import { ScreenFrame, ScreenHeading, screenButton } from "@/features/session/screen-frame";
import { SignInRefused } from "@/features/session/sign-in-refused";
import { useSignOut } from "@/features/session/sign-out";
import { messageOf } from "@/lib/report";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { control } from "@/ui/control";
import { VisuallyHidden } from "@/ui/visually-hidden";

/** The most characters a note may have: the server's. */
export const MAX_ACCESS_NOTE = 500;

export const ASK_HEADING = "Ask to use Gray";
export const ASK_BODY =
  "Gray is invite-only, and the account you signed in with isn't on the list yet. You can ask its owner to let you in.";
export const NOTE_LABEL = "A note for the owner (optional)";
export const WAITING_HEADING = "Your request is waiting";
export const WAITING_BODY =
  "Gray's owner has your request. Come back later: once you're let in, Gray opens here.";
export const DECLINED_HEADING = "This account isn't invited";
export const DECLINED_BODY =
  "Gray is invite-only, and the account you signed in with isn't on the list.";
export const ADMITTED_HEADING = "You're in";
export const ADMITTED_BODY = "Gray's owner let this account in.";

/** Why a request was not sent: the server's words for a refusal, the app's otherwise. */
function failureOf(err: unknown): string {
  if (isApiError(err) && err.kind === "validation") {
    const field = err.fields.note?.[0];
    return field ? `The note ${field}.` : err.message;
  }
  if (isApiError(err) && err.kind === "busy") return err.message;
  return messageOf(err);
}

/**
 * What a signed-in account that may not use Gray sees, in place of the app
 * (the session gate shows it for /?error=not_invited, where such a sign-in
 * comes back, and for a 403 from GET /me): its own standing, read from
 * GET /api/internal/access/mine, which makes no Gray user.
 *
 *   - none: "Request access", with an optional note of at most 500
 *     characters, sent once (POST, which a second time changes nothing);
 *     the owner is told, and the screen becomes the waiting one.
 *   - pending: the request is waiting; "Check again" reads the standing
 *     and /me again.
 *   - declined (a request declined, or access revoked): the plain
 *     not-invited message; it cannot ask again.
 *   - granted (let in since): "Open Gray" (onAdmitted).
 *
 * Every one offers Sign out, the way to another account. Without a session
 * at all (401), the not-invited page that signs in.
 */
export function AccessRequest({ onAdmitted }: { onAdmitted(): void }) {
  const qc = useQueryClient();
  const own = useQuery({
    queryKey: keys.ownAccess,
    queryFn: ({ signal }) => api.ownAccess(signal),
  });
  const signOut = useSignOut();
  const leave = () => void signOut();

  if (own.data) {
    const standing = own.data.standing;
    if (standing === "none") {
      return (
        <AskForm
          onAsked={(answer) => qc.setQueryData<OwnAccess>(keys.ownAccess, answer)}
          onSignOut={leave}
        />
      );
    }
    if (standing === "pending") {
      return (
        <ScreenFrame busy={own.isFetching}>
          <ScreenHeading>{WAITING_HEADING}</ScreenHeading>
          <p className="text-muted">{WAITING_BODY}</p>
          <Button
            variant="plain"
            className={screenButton}
            onClick={() => {
              void own.refetch();
              void qc.invalidateQueries({ queryKey: keys.me });
            }}
          >
            Check again
          </Button>
          <Button variant="plain" className={screenButton} onClick={leave}>
            Sign out
          </Button>
        </ScreenFrame>
      );
    }
    if (standing === "granted") {
      return (
        <ScreenFrame>
          <ScreenHeading>{ADMITTED_HEADING}</ScreenHeading>
          <p className="text-muted">{ADMITTED_BODY}</p>
          <Button variant="primary" className={screenButton} onClick={onAdmitted}>
            Open Gray
          </Button>
        </ScreenFrame>
      );
    }
    return (
      <ScreenFrame>
        <ScreenHeading>{DECLINED_HEADING}</ScreenHeading>
        <p className="text-muted">{DECLINED_BODY}</p>
        <Button variant="plain" className={screenButton} onClick={leave}>
          Sign out
        </Button>
      </ScreenFrame>
    );
  }
  if (isApiError(own.error) && own.error.kind === "signed-out") {
    return <SignInRefused reason="not_invited" />;
  }
  if (own.isError) {
    return (
      <ProblemScreen
        heading={messageOf(own.error)}
        onRetry={() => void own.refetch()}
        busy={own.isFetching}
        onSignOut={leave}
      />
    );
  }
  return (
    <ScreenFrame busy>
      <VisuallyHidden>Loading…</VisuallyHidden>
    </ScreenFrame>
  );
}

/** The request's form: a note, and Request access. */
function AskForm({ onAsked, onSignOut }: { onAsked(answer: OwnAccess): void; onSignOut(): void }) {
  const [note, setNote] = useState("");
  const [sending, setSending] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const inFlight = useRef(false);
  const fieldId = useId();
  const hintId = useId();
  const problemId = useId();

  async function ask(event: FormEvent) {
    event.preventDefault();
    if (inFlight.current) return;
    inFlight.current = true;
    setSending(true);
    setProblem(null);
    try {
      onAsked(await api.requestAccess(note));
    } catch (err) {
      setProblem(failureOf(err));
    } finally {
      inFlight.current = false;
      setSending(false);
    }
  }

  return (
    <ScreenFrame busy={sending}>
      <ScreenHeading>{ASK_HEADING}</ScreenHeading>
      <p className="text-muted">{ASK_BODY}</p>
      <form onSubmit={(e) => void ask(e)} className="flex w-full flex-col gap-2">
        <label htmlFor={fieldId} className="mt-2 text-muted">
          {NOTE_LABEL}
        </label>
        <textarea
          id={fieldId}
          value={note}
          maxLength={MAX_ACCESS_NOTE}
          rows={4}
          onChange={(e) => setNote(e.target.value)}
          aria-describedby={problem ? `${hintId} ${problemId}` : hintId}
          className={cn(control, "min-h-24 w-full resize-y py-1.5")}
        />
        <p id={hintId} className="text-small text-muted">
          Sent with your username, so the owner knows who is asking.
        </p>
        {problem ? (
          <p id={problemId} role="alert" className="text-warn [overflow-wrap:anywhere]">
            {problem}
          </p>
        ) : null}
        <div className="flex flex-wrap gap-2">
          <Button
            type="submit"
            variant="primary"
            className={screenButton}
            aria-disabled={sending || undefined}
          >
            {sending ? "Sending…" : "Request access"}
          </Button>
          <Button variant="plain" className={screenButton} onClick={onSignOut}>
            Sign out
          </Button>
        </div>
      </form>
    </ScreenFrame>
  );
}
