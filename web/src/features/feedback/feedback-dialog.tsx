import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useId, useRef, useState, type FormEvent, type RefObject } from "react";
import { useLocation } from "react-router";

import { isApiError, messages } from "@/api/errors";
import { api } from "@/api/routes";
import type { FeedbackCreate } from "@/api/types.gen";
import { clearDraft, readDraft, writeDraft } from "@/lib/drafts";
import { UNEXPECTED_MESSAGE } from "@/lib/report";
import { screenOf } from "@/lib/screen";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { control } from "@/ui/control";
import { dialog, dialogTitle, scrim } from "@/ui/surface";

type Layout = "desktop" | "phone";
type Kind = "bug" | "idea";

/** The draft the message is kept in (lib/drafts.ts). */
export const FEEDBACK_DRAFT = "feedback";
/** The most characters a message may have: the server's. */
export const MAX_FEEDBACK = 4_000;

export const SENT_MESSAGE = "Thanks. Your report reached Gray's owner.";
export const NOT_SENT = "Your report was not sent.";
export const MAYBE_SENT = "Your report may or may not have been sent.";

const words: Record<Kind, { label: string; empty: string }> = {
  bug: { label: "What happened?", empty: "Write what happened first." },
  idea: { label: "What would you like?", empty: "Write what you would like first." },
};

/** Why a report was not sent, by the client's kind of failure: two lines, the first what happened. */
function failureOf(err: unknown): [string, string] {
  if (!isApiError(err)) return [NOT_SENT, UNEXPECTED_MESSAGE];
  switch (err.kind) {
    case "server":
      // 503 UNKNOWN_ERROR: Sentry refused it or could not be reached.
      return [NOT_SENT, "Gray's server could not pass it on."];
    case "outcome-unknown":
      return [
        MAYBE_SENT,
        "Gray couldn't tell whether it arrived; sending again may send it twice.",
      ];
    case "busy":
      return [NOT_SENT, messages.busy];
    case "unavailable":
      return [NOT_SENT, messages.unavailable];
    case "validation": {
      const field = Object.values(err.fields).find((m) => m.length > 0)?.[0];
      return [NOT_SENT, field ? `The message ${field}.` : err.message];
    }
    case "signed-out":
      return [NOT_SENT, messages.signedOut];
    case "forbidden":
    case "conflict":
    case "not-found":
      return [NOT_SENT, err.message];
  }
}

/**
 * Report a problem (feedback and errors design 7.1): a bug or an idea, a
 * message of at most 4,000 characters, sent to Gray's owner through the
 * server (POST /api/v1/feedback, once). It tells the truth about whether
 * the report arrived: "Thanks…" only on the server's 204, which it gives
 * only once Sentry has taken it; otherwise why not, the text kept, and
 * Send becomes Try again. The message is a draft (FEEDBACK_DRAFT) from the
 * first key until it is sent, so a dialog closed by accident opens again
 * with it. Opened from the account menu, or from the error screen with
 * the error's reference, which the report then names.
 */
export function FeedbackDialog(props: {
  open: boolean;
  onOpenChange(open: boolean): void;
  layout: Layout;
  /** The reference of the error the report is about (lib/error-reports.ts). */
  reference?: string | null;
  /** Where focus goes when the dialog closes; Radix's default when left out. */
  returnFocusTo?: RefObject<HTMLElement | null>;
}) {
  return (
    <Dialog.Root open={props.open} onOpenChange={props.onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className={scrim} />
        <Dialog.Content
          onCloseAutoFocus={(event) => {
            const target = props.returnFocusTo?.current;
            if (!target) return;
            event.preventDefault();
            target.focus();
          }}
          className={cn(dialog, "w-[min(480px,calc(100vw-32px))] gap-3")}
        >
          <Dialog.Title className={dialogTitle}>Report a problem</Dialog.Title>
          <FeedbackForm layout={props.layout} reference={props.reference ?? null} />
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

type Phase = "idle" | "sending" | "sent" | "failed";

/** The dialog's body: mounted while the dialog is open, so each opening starts afresh, from the draft. */
function FeedbackForm({ layout, reference }: { layout: Layout; reference: string | null }) {
  const phone = layout === "phone";
  const size = phone ? "phone" : "desktop";
  const pathname = useLocation().pathname;
  const [kind, setKind] = useState<Kind>("bug");
  const [text, setText] = useState(() => readDraft(FEEDBACK_DRAFT));
  const [phase, setPhase] = useState<Phase>("idle");
  const [problem, setProblem] = useState<[string, string] | null>(null);
  const [refused, setRefused] = useState(false);
  const sending = useRef(false);
  const kindLabel = useId();
  const fieldId = useId();
  const problemId = useId();
  const thanksId = useId();
  const close = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (phase === "sent") close.current?.focus();
  }, [phase]);

  async function send(event: FormEvent) {
    event.preventDefault();
    if (sending.current) return;
    if (text.trim() === "") {
      setRefused(true);
      setProblem(null);
      return;
    }
    sending.current = true;
    setRefused(false);
    setProblem(null);
    setPhase("sending");
    const body: FeedbackCreate = {
      kind,
      message: text,
      context: {
        client: "web",
        screen: screenOf(pathname),
        layout,
        ...(reference ? { reference } : {}),
      },
    };
    try {
      await api.sendFeedback(body);
      clearDraft(FEEDBACK_DRAFT);
      setPhase("sent");
    } catch (err) {
      setProblem(failureOf(err));
      setPhase("failed");
    } finally {
      sending.current = false;
    }
  }

  if (phase === "sent") {
    return (
      <>
        {/* The dialog's description, and the Close's, which takes focus. */}
        <Dialog.Description>
          <span id={thanksId}>{SENT_MESSAGE}</span>
        </Dialog.Description>
        <div className="mt-2 flex justify-end">
          <Dialog.Close asChild>
            <Button ref={close} variant="plain" size={size} aria-describedby={thanksId}>
              Close
            </Button>
          </Dialog.Close>
        </div>
      </>
    );
  }

  const busy = phase === "sending";
  const alert = refused ? [words[kind].empty] : problem;
  return (
    <form onSubmit={(e) => void send(e)} className="flex flex-col gap-3">
      <div role="radiogroup" aria-labelledby={kindLabel} className="flex flex-col gap-1">
        <span id={kindLabel} className="text-muted">
          What is it?
        </span>
        <div className="flex gap-4">
          {(["bug", "idea"] as const).map((k) => (
            <label
              key={k}
              className={cn("inline-flex items-center gap-2", phone ? "min-h-11" : "min-h-8")}
            >
              <input
                type="radio"
                name="feedback-kind"
                value={k}
                checked={kind === k}
                onChange={() => {
                  setKind(k);
                  setRefused(false);
                }}
                className="size-4 accent-current"
              />
              {k === "bug" ? "Bug" : "Idea"}
            </label>
          ))}
        </div>
      </div>
      <label htmlFor={fieldId} className="text-muted">
        {words[kind].label}
      </label>
      <textarea
        id={fieldId}
        value={text}
        maxLength={MAX_FEEDBACK}
        rows={6}
        onChange={(e) => {
          setText(e.target.value);
          writeDraft(FEEDBACK_DRAFT, e.target.value);
          setRefused(false);
        }}
        aria-describedby={alert ? problemId : undefined}
        aria-invalid={refused ? true : undefined}
        className={cn(control, "min-h-32 w-full resize-y py-1.5")}
      />
      <Dialog.Description className="text-small text-muted">
        <span className="font-medium text-fg">Sent with:</span> this screen's name, the app's
        version, your browser, and your username, so a reply can find you
        {reference ? (
          <>
            , and the error's reference, <span className="font-mono">{reference.slice(0, 8)}</span>
          </>
        ) : null}
        .
      </Dialog.Description>
      {alert ? (
        <div id={problemId} role="alert" className="text-warn [overflow-wrap:anywhere]">
          {alert.map((line) => (
            <p key={line}>{line}</p>
          ))}
        </div>
      ) : null}
      <div className="mt-2 flex justify-end gap-2">
        <Dialog.Close asChild>
          <Button variant="plain" size={size}>
            Cancel
          </Button>
        </Dialog.Close>
        <Button type="submit" variant="plain" size={size} aria-disabled={busy || undefined}>
          {busy ? "Sending…" : phase === "failed" ? "Try again" : "Send"}
        </Button>
      </div>
    </form>
  );
}
