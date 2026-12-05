import { X } from "lucide-react";
import { useLayoutEffect, useRef } from "react";

import { UNDER_TEXT } from "@/features/quick-add/gutter";
import { Message } from "@/features/quick-add/message";
import {
  moreWords,
  SHOWN_CHIPS,
  SHOWN_NOTES,
  type ChipModel,
  type Phrase,
} from "@/features/quick-add/typed-words";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { LabelChip } from "@/ui/label-chip";
import { VisuallyHidden } from "@/ui/visually-hidden";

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

/** A chip's face: the label chip's, for every chip. */
const face =
  "inline-block max-w-full truncate rounded-sm bg-chip px-[7px] py-px align-middle text-fg";

/** A phrase, each name or typed fragment in it isolated in a <bdi>. */
function Words({ phrase }: { phrase: Phrase }) {
  return phrase.map((piece, i) =>
    typeof piece === "string" ? piece : <bdi key={i}>{piece.bdi}</bdi>,
  );
}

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
        <div className={cn("flex min-w-0 flex-col gap-1.5", inline && [UNDER_TEXT, "pb-2.5"])}>
          {chips.length > 0 ? (
            <ul
              ref={list}
              aria-label="Read from the title"
              className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1"
            >
              {shownChips.map((c) => {
                const at = places.get(c.key) ?? -1;
                return (
                  <li key={c.key} className="inline-flex max-w-full min-w-0 items-center">
                    <span aria-hidden="true" dir="auto" className="min-w-0">
                      {c.kind === "label" ? (
                        <LabelChip name={c.shown} size={phone ? "phone" : "desktop"} />
                      ) : (
                        <span className={cn(face, phone ? "text-[13px]" : "text-meta")}>
                          {c.shown}
                        </span>
                      )}
                    </span>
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
                  <Words phrase={n} />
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
              <Words phrase={refusal} />
            </Message>
          ) : (
            <p key="quiet" className={refusalClass}>
              <Words phrase={refusal} />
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
