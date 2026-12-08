import { Plus } from "lucide-react";
import { useLayoutEffect, useRef, useState } from "react";

import { NameForm, type Problem } from "@/features/pickers/name-form";
import type { Said } from "@/lib/phrase";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

/** What is said once the form has closed: how it went, politely, or as an alert when something was left undone. */
export type Note = { text: string; alert?: boolean };

/** How a new label's name, or a label offered instead, came out. */
export type Answer =
  /** Nothing was done that the person must know of beyond this: the form stays open, saying it. */
  | { kind: "problem"; message: Said; use?: { name: string; onUse(): Promise<Answer> } }
  /** Done, or done in part: the form closes, and the note says how it went. */
  | { kind: "done"; note: Note };

export type NewLabelEntryProps = {
  layout: "desktop" | "phone";
  /** Whether the form is open: a parent with another form (quick add's project) keeps one open at a time. */
  open: boolean;
  onOpenChange(open: boolean): void;
  /** The entry cannot be used now (the task has 50 labels); describedBy says why. */
  disabled?: boolean;
  describedBy?: string;
  /** Makes a label of name (checked and made one line), and whatever follows. Never rejects. */
  onAdd(name: string): Promise<Answer>;
  /**
   * Where a polite note goes when the caller has a status of its own beside
   * the entry (quick add's labels say there what a change of project
   * cleared), so that one live region says both. Without it the entry has
   * its own.
   */
  onNote?(text: string | null): void;
  /** Hands the caller "New label…" itself (and null once it is gone), so that it can put focus there: Manage, after a label is deleted. */
  triggerRef?(el: HTMLButtonElement | null): void;
  className?: string;
};

/**
 * "New label…" under a picker's labels (the panel's popover, quick add's
 * Labels), which opens the name's form (NameForm) in its place. Once the
 * form closes, by Cancel, Escape or a label made, focus goes back to "New
 * label…", and what happened is said under it: a polite status, or an
 * alert when a label was made but not put on the task.
 */
export function NewLabelEntry({
  layout,
  open,
  onOpenChange,
  disabled = false,
  describedBy,
  onAdd,
  onNote,
  triggerRef,
  className,
}: NewLabelEntryProps) {
  const [own, setOwn] = useState<Note | null>(null);
  const note = onNote && own && !own.alert ? null : own;
  const setNote = (n: Note | null) => {
    setOwn(n);
    onNote?.(n && !n.alert ? n.text : null);
  };
  const trigger = useRef<HTMLButtonElement>(null);
  const was = useRef(open);

  // Focus back to what opened the form once it closes, unless the person
  // put it somewhere on purpose meanwhile. In the commit itself: a focus
  // trap around the form (a Radix popover's or dialog's) watches for focus
  // falling to the page and takes it to its container, and should find it
  // already back. (An effect has done as well in the browsers tried; this
  // does not lean on when React runs one.)
  useLayoutEffect(() => {
    if (was.current && !open) {
      const active = document.activeElement;
      if (active === null || active === document.body) trigger.current?.focus();
    }
    was.current = open;
  }, [open]);

  const settle = (answer: Answer): Problem | null => {
    if (answer.kind === "done") {
      setNote(answer.note);
      onOpenChange(false);
      return null;
    }
    const { message, use } = answer;
    return use
      ? { message, use: { name: use.name, onUse: async () => settle(await use.onUse()) } }
      : { message };
  };

  // The notes take room only when they say something (not-empty:mt-1, not
  // a gap): a silent entry is its button's box, so that a row centring it
  // beside chips (Manage's, quick add's, a project's) centres the button.
  return (
    <div className={cn("flex flex-col items-start", className)}>
      {open ? (
        <NameForm
          what="label"
          layout={layout}
          onCancel={() => onOpenChange(false)}
          onSubmit={async (name) => settle(await onAdd(name))}
        />
      ) : (
        <Button
          ref={(el) => {
            trigger.current = el;
            triggerRef?.(el);
          }}
          variant="ghost"
          size={layout}
          disabled={disabled}
          aria-describedby={disabled ? describedBy : undefined}
          onClick={() => {
            setNote(null);
            onOpenChange(true);
          }}
          className={cn("-mx-1 text-muted hover:text-fg", layout === "desktop" && "px-1")}
        >
          <Plus aria-hidden="true" size={14} />
          New label…
        </Button>
      )}
      {note?.alert && (
        <p role="alert" className="text-small text-warn [overflow-wrap:anywhere] not-empty:mt-1">
          {note.text}
        </p>
      )}
      {/* Always there, so that what it comes to say is announced. */}
      {onNote === undefined && (
        <p role="status" className="text-small text-muted [overflow-wrap:anywhere] not-empty:mt-1">
          {note && !note.alert ? note.text : ""}
        </p>
      )}
    </div>
  );
}
