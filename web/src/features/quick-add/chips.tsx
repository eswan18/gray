import { Calendar, Folder, Repeat, X } from "lucide-react";
import { useLayoutEffect, useRef } from "react";

import { UNDER_TEXT } from "@/features/quick-add/gutter";
import { Message } from "@/features/quick-add/message";
import {
  moreWords,
  SHOWN_CHIPS,
  SHOWN_NOTES,
  type ChipModel,
} from "@/features/quick-add/typed-words";
import type { Phrase } from "@/lib/phrase";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { VisuallyHidden } from "@/ui/visually-hidden";
import { Words } from "@/ui/words";

export interface ChipsProps {
  chips: readonly ChipModel[];
  notes: readonly Phrase[];
  refusal: Phrase | null;
  /** Enter was pressed on this line: a refusal is an alert, not a quiet line. */
  refusalAlert: boolean;
  warning: string;
  /** What was read, the notes and a refusal, now: the hidden node that describes the field. */
  summary: string;
  /** The field's description's id, naming the hidden summary. */
  summaryId: string;
  status: string;
  /** The server's refusals of fields only the text set (design 5.16), shown here, not under More. */
  errors: readonly string[];
  phone: boolean;
  /** Inside the inline field's frame: padded as its other lines are. */
  inline: boolean;
  /** × on a chip: keep its texts in the title. */
  onKeep(texts: readonly string[]): void;
  /** Where focus goes when the last × goes. */
  focusField(): void;
}

/** A chip's ground: the label chip's (ui/label-chip.tsx), with room for a mark before its text. */
const ground =
  "inline-flex max-w-full min-w-0 items-center gap-1 rounded-sm bg-chip px-[7px] py-px align-middle text-fg";

/** The list of chips, and each chip's line: a face, then its ×. */
const LIST = "flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1";
const ITEM = "inline-flex max-w-full min-w-0 items-center";

/** An icon before a chip's text: muted, 13 px, never giving way to the text. */
const icon = { size: 13, "aria-hidden": true, className: "shrink-0 text-muted" } as const;

/**
 * What a chip holds, said by a mark before its text: a calendar, the repeat
 * a task row shows, a folder, and, for a label, a hash, as text in the
 * muted colour, which weighs no more than the icons' thin outlines (the
 * icon's four strokes at 13 px are denser than a folder's one). The hash is
 * never selected or copied with the name, nor cut with it. A priority has
 * no mark: the badge's bold says it.
 */
function Mark({ of }: { of: Exclude<ChipModel["kind"], "pending"> }) {
  switch (of) {
    case "due":
      return <Calendar {...icon} />;
    case "repeat":
      return <Repeat {...icon} />;
    case "project":
      return <Folder {...icon} />;
    case "label":
      return <span className="shrink-0 text-muted select-none">#</span>;
    case "priority":
      return null;
  }
}

/**
 * A chip's face, hidden from a screen reader, which hears its words
 * instead: its mark, then its text, which takes its own direction
 * (dir="auto") in an element of its own, so that right-to-left text sits
 * beside the mark without moving it, and is cut short alone. A priority is
 * in the row's badge's size and bold; a name still being looked up is
 * muted, with its kind's mark.
 */
function Face({ chip, phone }: { chip: ChipModel; phone: boolean }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        ground,
        phone ? "text-[13px]" : "text-meta",
        chip.kind === "pending" && "text-muted",
      )}
    >
      <Mark of={chip.kind === "pending" ? chip.of : chip.kind} />
      <span dir="auto" className="min-w-0 truncate">
        {chip.kind === "priority" ? (
          <span className="text-badge font-semibold">{chip.shown}</span>
        ) : (
          chip.shown
        )}
      </span>
    </span>
  );
}

/** What lies under the field: the chips and the lines after them; inline, past the + icon. */
const UNDER = "flex min-w-0 flex-col gap-1.5";
const UNDER_INLINE = [UNDER_TEXT, "pb-2.5"];

/**
 * What quick add read from its line (typed entry design 8.1, 8.5): the list
 * "Read from the title" of chips in their fixed order, each saying what it
 * means to a screen reader and ending in a × named `Keep “<text>” in the
 * title` (a pending name has none); then a typed repeat's skip warning,
 * the notes, muted, and a refusal: a plain line while the line is typed,
 * an alert once Enter is pressed on it. A chip's face takes its own
 * direction (dir="auto"), and the names and typed words in a note or a
 * refusal are isolated (<bdi>), so right-to-left text cannot reorder them.
 * At most SHOWN_CHIPS chips and SHOWN_NOTES notes are shown, then how many
 * more. A hidden node holding the summary describes the field; a visually
 * hidden status, always there so that it is announced, says the summary
 * once typing pauses. × moves focus to the next ×, else the one before,
 * else the field.
 */
export function Chips({
  chips,
  notes,
  refusal,
  refusalAlert,
  warning,
  summary,
  summaryId,
  status,
  errors,
  phone,
  inline,
  onKeep,
  focusField,
}: ChipsProps) {
  const list = useRef<HTMLUListElement>(null);
  // The × pressed, by its place among the ×s, until focus has moved on.
  const kept = useRef<number | null>(null);
  useLayoutEffect(() => {
    const at = kept.current;
    if (at === null) return;
    kept.current = null;
    const buttons = list.current ? [...list.current.querySelectorAll("button")] : [];
    const next = buttons[Math.min(at, buttons.length - 1)];
    if (next) next.focus();
    else focusField();
  });

  const shown =
    chips.length > 0 || warning !== "" || notes.length > 0 || refusal !== null || errors.length > 0;
  const shownChips = chips.slice(0, SHOWN_CHIPS);
  // Each ×'s place among the ×s: a pending chip has none.
  const places = new Map(
    shownChips.filter((c) => c.kind !== "pending").map((c, i) => [c.key, i] as const),
  );
  const refusalClass = "text-meta text-warn [overflow-wrap:anywhere]";
  return (
    <>
      {shown ? (
        <div className={cn(UNDER, inline && UNDER_INLINE)}>
          {chips.length > 0 ? (
            <ul ref={list} aria-label="Read from the title" className={LIST}>
              {shownChips.map((c) => {
                const at = places.get(c.key) ?? -1;
                return (
                  <li key={c.key} className={ITEM}>
                    <Face chip={c} phone={phone} />
                    <VisuallyHidden>{c.spoken}</VisuallyHidden>
                    {at >= 0 ? (
                      <Button
                        variant="icon"
                        size={phone ? "phone" : "desktop"}
                        aria-label={`Keep “${c.source}” in the title`}
                        className={phone ? undefined : "size-6"}
                        onClick={() => {
                          kept.current = at;
                          onKeep(c.keep);
                        }}
                      >
                        <X aria-hidden="true" size={14} />
                      </Button>
                    ) : null}
                  </li>
                );
              })}
              {chips.length > SHOWN_CHIPS ? (
                <li className="text-meta text-muted">{moreWords(chips.length - SHOWN_CHIPS)}</li>
              ) : null}
            </ul>
          ) : null}
          {warning !== "" ? <p className="text-meta text-muted">{warning}</p> : null}
          {notes.length > 0 ? (
            <div className="flex flex-col gap-0.5">
              {notes.slice(0, SHOWN_NOTES).map((n, i) => (
                <p key={i} className="text-meta text-muted [overflow-wrap:anywhere]">
                  <Words said={n} />
                </p>
              ))}
              {notes.length > SHOWN_NOTES ? (
                <p className="text-meta text-muted">{moreWords(notes.length - SHOWN_NOTES)}</p>
              ) : null}
            </div>
          ) : null}
          {refusal === null ? null : refusalAlert ? (
            // A new element, so that it is announced as it appears.
            <Message key="alert">
              <Words said={refusal} />
            </Message>
          ) : (
            <p key="quiet" className={refusalClass}>
              <Words said={refusal} />
            </p>
          )}
          {errors.map((e, i) => (
            <Message key={i}>{e}</Message>
          ))}
        </div>
      ) : null}
      <span id={summaryId} hidden>
        {summary}
      </span>
      {/* Always there, so that what it comes to say is announced. */}
      <span role="status" className="sr-only">
        {status}
      </span>
    </>
  );
}

/**
 * A picture of the chips (the introduction's example, features/welcome):
 * the faces Chips draws, in its list's order and layout, each with its ×
 * drawn where Chips puts the button, but no button, since a picture is
 * not used: so the × is the desktop's 24 px on a phone too, where there is
 * no finger's 44 px target to keep, and a line's chips take two lines of
 * a phone's sheet, not five. With motion, a chip arrives as it is read: it
 * fades in and rises 4 px, in 200 ms. It shows no notes, refusal or
 * status, and is meant for a place hidden from assistive technology, which
 * hears the example described instead.
 */
export function ChipsPicture({
  chips,
  phone,
  inline,
}: {
  chips: readonly ChipModel[];
  phone: boolean;
  inline: boolean;
}) {
  if (chips.length === 0) return null;
  return (
    <div className={cn(UNDER, inline && UNDER_INLINE)}>
      <ul className={LIST}>
        {chips.slice(0, SHOWN_CHIPS).map((c) => (
          <li
            key={c.key}
            className={cn(
              ITEM,
              "motion-safe:transition-[opacity,translate] motion-safe:duration-200",
              "motion-safe:starting:translate-y-1 motion-safe:starting:opacity-0",
            )}
          >
            <Face chip={c} phone={phone} />
            {c.kind === "pending" ? null : (
              <span className="inline-flex size-6 shrink-0 items-center justify-center text-muted">
                <X aria-hidden="true" size={14} />
              </span>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}
