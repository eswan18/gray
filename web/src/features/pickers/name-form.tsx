import {
  useEffect,
  useEffectEvent,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";

import { nameProblem, normalizeName, type NameOf } from "@/features/pickers/names";
import type { Said } from "@/lib/phrase";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { controlClass } from "@/ui/control";
import { Words } from "@/ui/words";

const CAPITALIZED: Record<NameOf, string> = {
  project: "Project",
  label: "Label",
  filter: "Filter",
};

/** What the caller says beside the field after a name was sent: why it was not made, and perhaps another way. */
export type Problem = {
  /** Shown as text, each name it holds isolated (lib/phrase.ts): it may hold the server's words. */
  message: Said;
  /**
   * Another way out, offered as a button "Use “<name>”": a label of that
   * name the project already has. onUse's answer is shown as onSubmit's.
   */
  use?: { name: string; onUse(): Promise<Problem | null> };
};

export type NameFormProps = {
  what: NameOf;
  layout: "desktop" | "phone";
  /**
   * A rename (phase 2 design 6.8, manage2-rename.png): the name it has now,
   * which the field holds, selected. The field is then "<What> name" and
   * the action "Save"; Save with the name unchanged sends nothing and
   * closes the form as Cancel does. Left out, the form is a new one's.
   */
  current?: string;
  /**
   * A quiet line beside the field, for the name as it would be sent
   * (normalizeName), said politely as it is typed and describing the
   * field, or null: a project of the same name, which is let through
   * (design 7.1). Never a refusal: the name is still sent.
   */
  hint?(name: string): ReactNode;
  /**
   * Sends name, already checked as the server checks it and made one line,
   * once. Resolves with what to say beside the field, or with null when it
   * is done, the caller then closing the form. Never rejects.
   */
  onSubmit(name: string): Promise<Problem | null>;
  /** Cancel or Escape: the caller closes the form and puts focus back where it came from. */
  onCancel(): void;
  /**
   * The field's label and the action's words in place of a new one's
   * ("Name of the new filter", "Add filter"): "Save as filter…"'s form,
   * "Name of the filter" and "Save filter" (phase 2 design 6.7).
   */
  words?: { field: string; action: string };
};

/**
 * The inline form a picker opens for a new project's or label's name (web
 * design 6, "A new project or label"): a field labelled
 * "Name of the new <what>", then "Add <what>" and Cancel; and, given
 * current, the rename of one in place (phase 2 design 6.8): "<What> name",
 * holding the name, then Save and Cancel.
 *
 *   - Focus is put in the field when it opens, and the whole form is
 *     scrolled into view, as it is again when a message comes.
 *   - The name is checked as the server checks it (names.ts) before
 *     anything is sent: a name too long or holding NUL is said beside the
 *     field as it is typed; a blank one, and a label's named like a date
 *     shortcut (3d), when Add is pressed, until the name changes.
 *   - One request at a time: a second Enter, a held Enter's repeats, the
 *     Enter that ends an input method's composition and Add pressed while
 *     one is on its way send nothing; the field is read-only until the
 *     answer, and Cancel and Escape wait for it too.
 *   - Enter in the field adds and never submits a form around it (quick
 *     add's, which would add the task).
 *   - Escape is the form's alone: heard on the window before anything else
 *     (a Radix popover or dialog listens on the document, as it captures),
 *     it cancels the form and goes no further, so the popover, sheet or
 *     panel around it stays open and no keyboard shortcut hears it.
 *   - What is typed is not kept as a draft (lib/drafts.ts): a name is a
 *     few words, typed and sent at once, and is lost when the form closes.
 *   - What the caller answers is shown as text, beside the field.
 */
export function NameForm({
  what,
  layout,
  current,
  hint,
  onSubmit,
  onCancel,
  words,
}: NameFormProps) {
  const phone = layout === "phone";
  const renaming = current !== undefined;
  const [text, setText] = useState(current ?? "");
  // Add was pressed on a name refused only then (blank, or a label's like
  // a date shortcut): say so until the name changes.
  const [tried, setTried] = useState(false);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [busy, setBusy] = useState(false);
  // The guard itself: set before the first await, so a second Enter in the
  // same moment, before React renders again, finds it.
  const inFlight = useRef(false);
  const mounted = useRef(true);
  const root = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const fieldId = useId();
  const messageId = useId();
  const hintId = useId();

  useEffect(() => {
    mounted.current = true;
    // The whole form in view, its buttons too: in a popover near the
    // bottom of a phone's screen, focus alone would show only the field.
    input.current?.focus({ preventScroll: true });
    // A rename's name selected, so that typing replaces it.
    if (renaming) input.current?.select();
    root.current?.scrollIntoView({ block: "nearest" });
    return () => {
      mounted.current = false;
    };
    // As the form opens: renaming never changes while it is open.
  }, [renaming]);

  const cancel = () => {
    if (!inFlight.current) onCancel();
  };
  const onEscape = useEffectEvent((e: globalThis.KeyboardEvent) => {
    if (e.key !== "Escape" || e.isComposing || e.keyCode === 229) return;
    if (!(e.target instanceof Node) || !root.current?.contains(e.target)) return;
    e.preventDefault();
    e.stopPropagation();
    cancel();
  });
  useEffect(() => {
    const listener = (e: globalThis.KeyboardEvent) => onEscape(e);
    window.addEventListener("keydown", listener, true);
    return () => window.removeEventListener("keydown", listener, true);
  }, []);

  async function run(send: () => Promise<Problem | null>) {
    if (inFlight.current) return;
    inFlight.current = true;
    setBusy(true);
    setProblem(null);
    try {
      const answer = await send();
      if (mounted.current) setProblem(answer);
    } finally {
      inFlight.current = false;
      if (mounted.current) setBusy(false);
    }
  }

  function submit() {
    if (inFlight.current) return;
    if (nameProblem(text, what, { adding: true }) !== null) {
      setTried(true);
      return;
    }
    const name = normalizeName(text);
    // The name it has: nothing to send.
    if (renaming && name === current) {
      onCancel();
      return;
    }
    void run(() => onSubmit(name));
  }

  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key !== "Enter") return;
    // Never the form's around it: quick add's would add the task.
    e.preventDefault();
    if (e.repeat || e.nativeEvent.isComposing || e.keyCode === 229) return;
    submit();
  }

  const shown: Said | null = nameProblem(text, what, { adding: tried }) ?? problem?.message ?? null;
  const use = shown !== null && shown === problem?.message ? problem.use : undefined;
  const typed = normalizeName(text);
  const quiet = hint && typed !== "" ? (hint(typed) ?? null) : null;
  const describedBy =
    [shown !== null ? messageId : null, quiet !== null ? hintId : null]
      .filter((id) => id !== null)
      .join(" ") || undefined;

  // A message, and the label it offers, in view as they come.
  useEffect(() => {
    if (shown !== null) root.current?.scrollIntoView({ block: "nearest" });
  }, [shown, use]);

  return (
    <div ref={root} data-name-form="" className="flex w-full min-w-0 flex-col gap-1.5">
      <label htmlFor={fieldId} className="text-small text-muted">
        {renaming ? `${CAPITALIZED[what]} name` : (words?.field ?? `Name of the new ${what}`)}
      </label>
      <input
        ref={input}
        id={fieldId}
        type="text"
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          setTried(false);
          setProblem(null);
        }}
        onKeyDown={onKeyDown}
        readOnly={busy}
        autoComplete="off"
        enterKeyHint="done"
        aria-invalid={shown !== null ? true : undefined}
        aria-describedby={describedBy}
        className={cn(controlClass, "w-full min-w-0", phone && "min-h-11")}
      />
      {shown !== null && (
        <p id={messageId} role="alert" className="text-small text-warn [overflow-wrap:anywhere]">
          <Words said={shown} />
        </p>
      )}
      {hint && (
        // Always there, so that what it comes to say is announced, politely.
        <p
          role="status"
          id={quiet !== null ? hintId : undefined}
          className="text-small text-muted [overflow-wrap:anywhere] empty:hidden"
        >
          {quiet}
        </p>
      )}
      {use && (
        <Button
          variant="plain"
          size={layout}
          aria-disabled={busy || undefined}
          onClick={() => void run(use.onUse)}
          className="self-start text-left whitespace-normal [overflow-wrap:anywhere]"
        >
          Use “{use.name}”
        </Button>
      )}
      {/* The panel's editors' order: the action, then Cancel, under the field. */}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="plain" size={layout} aria-disabled={busy || undefined} onClick={submit}>
          {renaming ? "Save" : (words?.action ?? `Add ${what}`)}
        </Button>
        <Button variant="ghost" size={layout} aria-disabled={busy || undefined} onClick={cancel}>
          Cancel
        </Button>
      </div>
    </div>
  );
}
