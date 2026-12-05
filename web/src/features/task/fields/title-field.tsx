import { useId, useRef, useState, type Ref } from "react";

import type { Task } from "@/api/types.gen";
import { fieldDraft } from "@/features/task/fields/field-draft";
import { useEditorFocus, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { cn } from "@/ui/cn";

/** The server's bound on a title, after trimming, in characters (api/CLAUDE.md, "Field limits"). */
export const MAX_TITLE = 500;
export const BLANK_TITLE = "A title can't be empty.";
export const LONG_TITLE = "A title is at most 500 characters.";

const NAMES = ["title"] as const;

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
 * the h1 of the phone's screen). The heading's button opens a one-line
 * editor in its place: Enter or leaving it saves the trimmed title when it
 * changed and is 1 to 500 characters (else the message, and nothing sent);
 * Escape cancels. What is typed is kept as a draft until it is sent or
 * cancelled, and a draft found when the panel opens reopens the editor
 * with it (web design 7).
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
  // Whether the editor is open, as the handlers see it: a blur fired as the
  // input goes, after Enter has already saved, must not save again.
  const live = useRef(editing);
  useEditorFocus(editing, valueRef, editorRef);

  const open = () => {
    live.current = true;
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
  const Heading = layout === "phone" ? "h1" : "h2";
  const size =
    layout === "phone"
      ? "text-[21px] leading-[1.3] font-semibold"
      : "text-[19px] leading-[1.3] font-semibold";
  return (
    <div className="flex min-w-0 flex-1 flex-col gap-1">
      <Heading
        ref={headingRef}
        tabIndex={-1}
        // Named by the title alone, not by the change button inside it
        // ("Title: …, change"): focus lands here as the panel opens, and a
        // screen reader then says the task's title.
        aria-labelledby={titleId}
        className={cn(size, "text-fg [overflow-wrap:anywhere]", editing && "sr-only")}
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
              "w-full rounded-sm text-left hover:underline",
              layout === "phone" && "min-h-11",
            )}
          >
            {/* The panel is labelled by this text alone (aria-labelledby). */}
            <span id={titleId}>{task.title}</span>
          </button>
        )}
      </Heading>
      {editing && (
        <div ref={editorRef}>
          <input
            type="text"
            aria-label="Title"
            value={text}
            aria-invalid={message ? true : undefined}
            aria-describedby={message ? errorId : undefined}
            onChange={(e) => {
              setText(e.target.value);
              setProblem(undefined);
              draft.keep(e.target.value, task.title);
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
              "w-full rounded-md border border-control bg-raised px-2 py-0.5 text-fg",
              "aria-[invalid=true]:border-warn",
              size,
              layout === "phone" && "min-h-11",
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
