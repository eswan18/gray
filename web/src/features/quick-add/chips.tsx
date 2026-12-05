import { X } from "lucide-react";
import { useLayoutEffect, useRef } from "react";

import { Message } from "@/features/quick-add/message";
import type { ChipModel } from "@/features/quick-add/typed-words";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { LabelChip } from "@/ui/label-chip";
import { VisuallyHidden } from "@/ui/visually-hidden";

export interface ChipsProps {
  chips: readonly ChipModel[];
  notes: readonly string[];
  refusal: string | null;
  warning: string;
  status: string;
  /** The server's refusals of fields only the text set (design 5.16), shown here, not under More. */
  errors: readonly string[];
  phone: boolean;
  /** Inside the inline field's frame: padded as its other lines are. */
  inline: boolean;
  /** The list's and the notes' ids, which the field's aria-describedby names. */
  listId: string;
  notesId: string;
  /** × on a chip: keep its texts in the title. */
  onKeep(texts: readonly string[]): void;
  /** Where focus goes when the last × goes. */
  focusField(): void;
}

/** A chip's face: the label chip's, for every chip. */
const face =
  "inline-block max-w-full truncate rounded-sm bg-chip px-[7px] py-px align-middle text-fg";

/**
 * What quick add read from its line (typed entry design 8.1, 8.5): the list
 * "Read from the title" of chips in their fixed order, each saying what it
 * means to a screen reader and ending in a × named `Keep “<text>” in the
 * title` (a pending name has none); then a typed repeat's skip warning,
 * the notes, muted, and a refusal, an alert. A visually hidden status,
 * always there so that it is announced, says what was read once typing
 * pauses. × moves focus to the next ×, else the one before, else the field.
 */
export function Chips({
  chips,
  notes,
  refusal,
  warning,
  status,
  errors,
  phone,
  inline,
  listId,
  notesId,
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
  // Each ×'s place among the ×s: a pending chip has none.
  const places = new Map(
    chips.filter((c) => c.kind !== "pending").map((c, i) => [c.key, i] as const),
  );
  return (
    <>
      {shown ? (
        <div className={cn("flex min-w-0 flex-col gap-1.5", inline && "px-3 pb-2.5")}>
          {chips.length > 0 ? (
            <ul
              ref={list}
              id={listId}
              aria-label="Read from the title"
              className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1"
            >
              {chips.map((c) => {
                const at = places.get(c.key) ?? -1;
                return (
                  <li key={c.key} className="inline-flex max-w-full min-w-0 items-center">
                    <span aria-hidden="true" className="min-w-0">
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
            </ul>
          ) : null}
          {warning !== "" ? <p className="text-meta text-muted">{warning}</p> : null}
          {notes.length > 0 ? (
            <div id={notesId} className="flex flex-col gap-0.5">
              {notes.map((n, i) => (
                <p key={i} className="text-meta text-muted [overflow-wrap:anywhere]">
                  {n}
                </p>
              ))}
            </div>
          ) : null}
          {refusal !== null ? <Message>{refusal}</Message> : null}
          {errors.map((e, i) => (
            <Message key={i}>{e}</Message>
          ))}
        </div>
      ) : null}
      {/* Always there, so that what it comes to say is announced. */}
      <span role="status" className="sr-only">
        {status}
      </span>
    </>
  );
}
