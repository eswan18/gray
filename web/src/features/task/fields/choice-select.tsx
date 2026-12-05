import { useRef, useState, type FocusEvent, type ReactNode } from "react";

import { Select } from "@/ui/select";

/**
 * How a value was committed: "chosen" by the pointer, from the open list or
 * by Enter; "left" when focus left the select showing it, which the arrows
 * may have reached without the person choosing it.
 */
export type CommitBy = "chosen" | "left";

export type ChoiceSelectProps = {
  /** The value saved now: where the select starts, and what Escape keeps. */
  value: string;
  /**
   * The person has chosen value (perhaps the one there already): called
   * once, after which the select is done and the caller closes it or puts
   * something in its place. by says how: an option that is an action, not
   * a value (Project's "New project…"), acts only when chosen.
   */
  onCommit(value: string, by: CommitBy): void;
  /** Focus leaving the select for next does not commit, and it stays open (a control beside it: Project's Try again). */
  staysOpenFor?(next: Element | null, select: HTMLSelectElement): boolean;
  labelledBy: string;
  describedBy?: string;
  invalid?: boolean;
  className?: string;
  children: ReactNode;
};

/**
 * A field's native select (ui/select.tsx) that commits a choice as the person makes it,
 * by pointer or by keyboard (the Priority and Project rows):
 *
 *   - A change from the pointer, or from the open list (a click on an
 *     option; Enter in the list), commits at once.
 *   - On a closed select, Chrome on Windows and Linux moves to the next
 *     option on an arrow key (or Home, End, a letter) and fires change at
 *     once, in the key's own turn. Such a change only moves the select: it
 *     is the person going through the options, and committing it would
 *     save the first they pass. Enter commits what is shown, and so does
 *     leaving the select (Tab, a click elsewhere).
 *   - Escape commits nothing: the row's editor (FieldRow) closes it, and
 *     focus goes back to the value.
 *
 * A change is the key's when it comes in the turn of a key down on the
 * select: the flag set there is cleared by a timer, which runs only after
 * the key's default action, and so after any change it fires. A change
 * from the list comes later, in a turn of its own, after the key that
 * opened it (macOS opens the list on an arrow), and commits.
 */
export function ChoiceSelect({
  value,
  onCommit,
  staysOpenFor,
  labelledBy,
  describedBy,
  invalid,
  className,
  children,
}: ChoiceSelectProps) {
  const [shown, setShown] = useState(value);
  const keyed = useRef(false);
  const done = useRef(false);
  const commit = (v: string, by: CommitBy) => {
    if (done.current) return;
    done.current = true;
    onCommit(v, by);
  };
  return (
    <Select
      aria-labelledby={labelledBy}
      aria-describedby={describedBy}
      aria-invalid={invalid ? true : undefined}
      value={shown}
      onKeyDown={(e) => {
        if (e.key === "Enter") {
          e.preventDefault();
          commit(shown, "chosen");
          return;
        }
        if (e.key === "Escape") {
          // The editor's own Escape closes it, unchanged.
          done.current = true;
          return;
        }
        keyed.current = true;
        setTimeout(() => {
          keyed.current = false;
        }, 0);
      }}
      onChange={(e) => {
        const next = e.target.value;
        setShown(next);
        if (!keyed.current) commit(next, "chosen");
      }}
      onBlur={(e: FocusEvent<HTMLSelectElement>) => {
        if (staysOpenFor?.(e.relatedTarget, e.currentTarget)) return;
        commit(shown, "left");
      }}
      className={className}
    >
      {children}
    </Select>
  );
}
