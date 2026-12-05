import { useId, useRef, useState } from "react";

import type { Task } from "@/api/types.gen";
import { fieldDraft } from "@/features/task/fields/field-draft";
import { useEditorFocus, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { Linkified } from "@/lib/linkify";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

/** The server's bound on a description, in characters (api/CLAUDE.md, "Field limits"). */
export const MAX_DESCRIPTION = 20_000;
export const LONG_DESCRIPTION = "A description is at most 20,000 characters.";

const NAMES = ["description"] as const;

/** Keeps a click on the editor's own buttons from first taking focus out of the text, which saves. */
const keepFocus = (e: { preventDefault(): void }) => e.preventDefault();

/**
 * The task's description: plain text in the body colour, its line breaks
 * kept and its http and https URLs links, never HTML (web design 9). A
 * button edits it ("Add a description" when there is none) in a textarea:
 * Ctrl+Enter or Cmd+Enter, Save, or leaving the editor saves it, an empty
 * one as null; over 20,000 characters shows the message and sends nothing;
 * Escape or Cancel sends nothing. What is typed is kept as a draft until
 * sent or cancelled, and reopens the editor when the panel opens again.
 */
export function DescriptionField({
  task,
  layout,
  save,
}: {
  task: Task;
  layout: FieldLayout;
  save: SaveTask;
}) {
  const draft = fieldDraft(`description:${task.id}`);
  const errorId = useId();
  const [editing, setEditing] = useState(() => draft.read() !== "");
  const [text, setText] = useState(() => draft.read());
  const [problem, setProblem] = useState<string>();
  const { error, send } = useFieldSave(save, NAMES);
  const valueRef = useRef<HTMLButtonElement>(null);
  const editorRef = useRef<HTMLDivElement>(null);
  const live = useRef(editing);
  useEditorFocus(editing, valueRef, editorRef);

  const open = () => {
    live.current = true;
    setText(draft.read() || (task.description ?? ""));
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
    const description = text.trim() === "" ? null : text;
    if (description === task.description) return close();
    if (description !== null && [...description].length > MAX_DESCRIPTION) {
      return setProblem(LONG_DESCRIPTION);
    }
    close();
    send({ description });
  };

  const message = problem ?? error;
  const described = message ? errorId : undefined;
  const phone = layout === "phone";
  return (
    <div className="flex min-w-0 flex-col items-start gap-1.5">
      {editing ? (
        // Escape cancels, and focus leaving the editor saves: the listeners
        // hear the textarea and the buttons, the editor's only controls.
        // eslint-disable-next-line jsx-a11y/no-static-element-interactions
        <div
          ref={editorRef}
          className="flex w-full flex-col items-start gap-2"
          onKeyDown={(e) => {
            if (e.key !== "Escape") return;
            e.preventDefault();
            e.stopPropagation();
            close();
          }}
          onBlur={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget)) commit();
          }}
        >
          <textarea
            aria-label="Description"
            value={text}
            rows={4}
            aria-invalid={message ? true : undefined}
            aria-describedby={described}
            onChange={(e) => {
              setText(e.target.value);
              setProblem(undefined);
              draft.keep(e.target.value, task.description ?? "");
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                commit();
              }
            }}
            className={cn(
              "w-full resize-y rounded-md border border-control bg-raised px-2 py-1.5 text-body",
              "[field-sizing:content] min-h-24 aria-[invalid=true]:border-warn",
            )}
          />
          <div className="flex items-center gap-2">
            <Button variant="plain" size={layout} onMouseDown={keepFocus} onClick={commit}>
              Save
            </Button>
            <Button variant="ghost" size={layout} onMouseDown={keepFocus} onClick={close}>
              Cancel
            </Button>
          </div>
        </div>
      ) : task.description ? (
        <>
          <div data-description className="min-w-0 text-body">
            <Linkified text={task.description} />
          </div>
          <Button
            ref={valueRef}
            variant="ghost"
            size={layout}
            aria-describedby={described}
            onClick={open}
            className={cn("-ml-2 text-small text-muted", phone && "text-[13px]")}
          >
            Edit description
          </Button>
        </>
      ) : (
        <Button
          ref={valueRef}
          variant="ghost"
          size={layout}
          aria-describedby={described}
          onClick={open}
          className="-ml-2 text-muted"
        >
          Add a description
        </Button>
      )}
      {message && (
        <p id={errorId} role="alert" className="text-small text-warn">
          {message}
        </p>
      )}
    </div>
  );
}
