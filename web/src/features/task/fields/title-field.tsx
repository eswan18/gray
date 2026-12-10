import { useId, useLayoutEffect, useRef, useState, type Ref, type RefObject } from "react";

import type { Task } from "@/api/types.gen";
import { fieldDraft } from "@/features/task/fields/field-draft";
import { useEditorFocus, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { cn } from "@/ui/cn";
import { control } from "@/ui/control";

/** The server's bound on a title, after trimming, in characters (api/CLAUDE.md, "Field limits"). */
export const MAX_TITLE = 500;
export const BLANK_TITLE = "A title can't be empty.";
export const LONG_TITLE = "A title is at most 500 characters.";

const NAMES = ["title"] as const;

/**
 * The heading's type, which its editor takes too. Important (!), so that
 * the editor keeps it over index.css's 16 px for a touch screen's fields,
 * which is smaller.
 */
const size: Record<FieldLayout, string> = {
  desktop: "text-[20px]! leading-[1.3] font-extrabold tracking-heading",
  phone: "text-[22px]! leading-[1.3] font-extrabold tracking-heading",
};

/**
 * The editor's box. It lies over the heading's, its text exactly where the
 * heading's was and as wide, so that it wraps the same, and its frame
 * (border and padding) outside that: margins as wide, negative, take the
 * frame back out of the layout, so that opening and closing it moves
 * nothing. That is 1 px of border and 4 px across, which keeps the frame
 * and its ring clear of the checkbox and Close, 12 px away; on desktop
 * 2 px down. On a phone the heading is a 44 px target, a line of its text
 * centred in it: the padding down centres one line in 44 px too (so one
 * line's editor is the heading's box itself), and the editor sits in a
 * 44 px slot that centres it, as the button centres its text.
 */
const frame: Record<FieldLayout, string> = {
  desktop: "-mx-[5px] -my-[3px] w-[calc(100%+10px)] px-1 py-0.5",
  phone: cn(
    "-mx-[5px] -my-[calc((44px-1.3em)/2)] w-[calc(100%+10px)] px-1",
    "min-h-11 py-[calc((44px-1.3em)/2-1px)]",
  ),
};

/** A line break put into the title, which a one-line field would have made a space. */
const LINE_BREAKS = /\r\n|[\r\n]/g;

export type TitleFieldProps = {
  task: Task;
  layout: FieldLayout;
  save: SaveTask;
  /** The id of the element holding the title's text: what the panel is labelled by. */
  titleId: string;
  /** The heading, which the panel focuses when it opens. */
  headingRef: Ref<HTMLHeadingElement>;
};

/**
 * The task's title, the panel's heading (an h2 beside the home on desktop;
 * the h1 of the phone's sheet). The heading's button opens an editor in its
 * place, which wraps as the heading does and moves nothing as it opens:
 * Enter or leaving it saves the trimmed title when it changed and is 1 to
 * 500 characters (else the message, and nothing sent); Escape cancels. A
 * title is one line, so the editor is one to assistive technology, and a
 * line break put into it (pasted, dropped) is a space, as a one-line field
 * makes it. What is typed is kept as a draft until it is sent or
 * cancelled, and a draft found when the panel opens reopens the editor
 * with it.
 */
export function TitleField({ task, layout, save, titleId, headingRef }: TitleFieldProps) {
  const draft = fieldDraft(`title:${task.id}`);
  const errorId = useId();
  const [editing, setEditing] = useState(() => draft.read() !== "");
  const [text, setText] = useState(() => draft.read());
  const [problem, setProblem] = useState<string>();
  const { error, send } = useFieldSave(save, NAMES);
  const valueRef = useRef<HTMLButtonElement>(null);
  const editorRef = useRef<HTMLDivElement>(null);
  const fieldRef = useRef<HTMLTextAreaElement>(null);
  // Whether the editor is open, as the handlers see it: a blur fired as the
  // input goes, after Enter has already saved, must not save again.
  const live = useRef(editing);
  // Opened by the person: the caret goes after the title, as a one-line
  // field's goes, before focus reaches it (a textarea's starts before).
  const caretAtEnd = useRef(false);
  useLayoutEffect(() => {
    const field = fieldRef.current;
    if (!editing || !field || !caretAtEnd.current) return;
    caretAtEnd.current = false;
    field.setSelectionRange(field.value.length, field.value.length);
  }, [editing]);
  useEditorFocus(editing, valueRef, editorRef);
  useFitHeight(fieldRef, editing ? text : null);

  const open = () => {
    live.current = true;
    caretAtEnd.current = true;
    setText(draft.read() || task.title);
    setProblem(undefined);
    setEditing(true);
  };
  const close = () => {
    live.current = false;
    draft.close();
    setProblem(undefined);
    setEditing(false);
  };
  const commit = () => {
    if (!live.current) return;
    const title = text.trim();
    if (title === task.title) return close();
    if (title === "") return setProblem(BLANK_TITLE);
    if ([...title].length > MAX_TITLE) return setProblem(LONG_TITLE);
    close();
    send({ title });
  };

  const message = problem ?? error;
  const phone = layout === "phone";
  const Heading = phone ? "h1" : "h2";
  return (
    <div className="flex min-w-0 flex-1 flex-col gap-1">
      <Heading
        ref={headingRef}
        tabIndex={-1}
        // Named by the title alone, not by the change button inside it
        // ("Title: …, change"): focus lands here as the panel opens, and a
        // screen reader then says the task's title.
        aria-labelledby={titleId}
        className={cn(size[layout], "text-fg [overflow-wrap:anywhere]", editing && "sr-only")}
      >
        {editing ? (
          <span id={titleId}>{task.title}</span>
        ) : (
          <button
            ref={valueRef}
            type="button"
            onClick={open}
            aria-label={`Title: ${task.title}, change`}
            aria-describedby={message ? errorId : undefined}
            className={cn(
              "w-full rounded-sm text-left",
              // Under a mouse or the keyboard's focus; a tap leaves none (index.css).
              "mouse-hover:underline focus-visible:underline",
              phone && "min-h-11",
            )}
          >
            {/* The panel is labelled by this text alone (aria-labelledby). */}
            <span id={titleId}>{task.title}</span>
          </button>
        )}
      </Heading>
      {editing && (
        <div ref={editorRef} className={cn(phone && "flex min-h-11 items-center")}>
          <textarea
            ref={fieldRef}
            aria-label="Title"
            // One line, wrapped to the heading's width: Enter saves, and a
            // line break put in is a space.
            aria-multiline="false"
            rows={1}
            value={text}
            aria-invalid={message ? true : undefined}
            aria-describedby={message ? errorId : undefined}
            onChange={(e) => {
              const field = e.target;
              let value = field.value;
              if (value.includes("\n") || value.includes("\r")) {
                // The field's own value first, where the caret is kept, so
                // that React finds it as it is and moves nothing.
                const { selectionStart, selectionEnd } = field;
                value = value.replace(LINE_BREAKS, " ");
                field.value = value;
                field.setSelectionRange(selectionStart, selectionEnd);
              }
              setText(value);
              setProblem(undefined);
              draft.keep(value, task.title);
            }}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return;
              if (e.key === "Enter") {
                e.preventDefault();
                commit();
              } else if (e.key === "Escape") {
                // The edit's own Escape: the panel's must not close it as well.
                e.preventDefault();
                e.stopPropagation();
                close();
              }
            }}
            onBlur={commit}
            className={cn(
              control,
              size[layout],
              frame[layout],
              "block resize-none overflow-hidden [overflow-wrap:anywhere] [field-sizing:content]",
            )}
          />
        </div>
      )}
      {message && (
        <p id={errorId} role="alert" className="text-small text-warn">
          {message}
        </p>
      )}
    </div>
  );
}

/**
 * Sizes a textarea to its text, line by line, where the browser cannot
 * (field-sizing: content, which the editor asks for first). text is null
 * while there is no textarea.
 */
function useFitHeight(ref: RefObject<HTMLTextAreaElement | null>, text: string | null) {
  useLayoutEffect(() => {
    const field = ref.current;
    if (text === null || !field || fieldSizing()) return;
    field.style.height = "auto";
    const style = getComputedStyle(field);
    const border = parseFloat(style.borderTopWidth) + parseFloat(style.borderBottomWidth);
    field.style.height = `${field.scrollHeight + border}px`;
  }, [ref, text]);
}

const fieldSizing = () =>
  typeof CSS !== "undefined" &&
  typeof CSS.supports === "function" &&
  CSS.supports("field-sizing", "content");
