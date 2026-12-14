import { useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState } from "react";

import type { Task } from "@/api/types.gen";
import { fieldDraft } from "@/features/task/fields/field-draft";
import { useEditorFocus, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { ImageDrop } from "@/features/task/image-drop";
import { Images, useImages } from "@/features/task/images";
import { shownNow } from "@/features/task/use-task-edit";
import { splitImages } from "@/lib/images";
import { MarkdownText } from "@/slots/markdown";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { control } from "@/ui/control";

/** The server's bound on a description, in characters (api/CLAUDE.md, "Field limits"). */
export const MAX_DESCRIPTION = 20_000;
export const LONG_DESCRIPTION = "A description is at most 20,000 characters.";

const NAMES = ["description"] as const;

/** Keeps a click on the editor's own buttons from first taking focus out of the text, which saves. */
const keepFocus = (e: { preventDefault(): void }) => e.preventDefault();

/**
 * The task's description, in the body colour, read as markdown
 * (lib/markdown.tsx, through slots/markdown.tsx): emphasis, code, lists,
 * task lists, quotes, headings, rules, tables and links, each line break
 * kept as one, built as React elements, never HTML; raw HTML in it shows
 * as text, and only uploaded images appear below it. Its headings are
 * at the level of the panel's sections (Comments'), under the task's
 * title. A button edits it ("Add a description" when there is none):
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
  const zone = useRef<HTMLDivElement>(null);
  const valueRef = useRef<HTMLButtonElement>(null);
  const editorRef = useRef<HTMLDivElement>(null);
  const live = useRef(editing);
  useEditorFocus(editing, valueRef, editorRef);

  const phone = layout === "phone";
  // Closing the editor renders before the panel hears of the patch.
  // Read the pending edit too, so we don't load an image just removed.
  const qc = useQueryClient();
  const description = editing ? task.description : shownNow(qc, task).description;
  const saved = splitImages(description ?? "");
  const attachments = useImages(
    editing ? text : (description ?? ""),
    (value) => {
      setText(value);
      setProblem(undefined);
      draft.keep(value, task.description ?? "");
    },
    "description",
    phone,
  );
  const open = () => {
    live.current = true;
    setText(draft.read() || (description ?? ""));
    setProblem(undefined);
    setEditing(true);
  };
  const close = () => {
    live.current = false;
    attachments.cancel();
    draft.close();
    setProblem(undefined);
    setEditing(false);
  };
  const commit = () => {
    if (!live.current || attachments.busy) return;
    const description = text.trim() === "" ? null : text;
    if (description === task.description) return close();
    if (description !== null && [...description].length > MAX_DESCRIPTION) {
      return setProblem(LONG_DESCRIPTION);
    }
    close();
    send({ description }, () => {
      // An expired or removed image can invalidate the whole edit. Keep
      // the draft ready to fix unless another edit is already in progress.
      if (
        live.current ||
        !valueRef.current ||
        !description ||
        !splitImages(description).images.length
      )
        return;
      draft.keep(description, task.description ?? "");
      live.current = true;
      setText(description);
      setEditing(true);
    });
  };

  const message = problem ?? error;
  const described = message ? errorId : undefined;
  return (
    <div ref={zone} className="relative -m-2 flex min-w-0 flex-col items-start gap-1.5 p-2">
      <ImageDrop
        zone={zone}
        field="description"
        receive={(files) => {
          if (!editing) open();
          void attachments.attach(files);
        }}
      />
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
            // The preview's dialog lives in a portal. Moving focus to its
            // close button is still part of this edit.
            if (
              e.relatedTarget instanceof Element &&
              e.relatedTarget.closest("[data-image-viewer]")
            )
              return;
            if (!e.currentTarget.contains(e.relatedTarget)) commit();
          }}
        >
          <textarea
            aria-label="Description"
            {...attachments.input}
            rows={4}
            aria-invalid={message ? true : undefined}
            aria-describedby={described}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                commit();
              }
            }}
            className={cn(
              control,
              "w-full resize-y px-2 py-1.5 text-body [field-sizing:content] min-h-24",
            )}
          />
          {attachments.previews}
          <div className="flex w-full items-center gap-2">
            <Button
              variant="plain"
              size={layout}
              disabled={attachments.busy}
              onMouseDown={keepFocus}
              onClick={commit}
            >
              Save
            </Button>
            <Button variant="ghost" size={layout} onMouseDown={keepFocus} onClick={close}>
              Cancel
            </Button>
            <div className="ml-auto">{attachments.button}</div>
          </div>
        </div>
      ) : description ? (
        <>
          <div data-description className="min-w-0 self-stretch text-body">
            {saved.text && <MarkdownText text={saved.text} headingLevel={phone ? 2 : 3} />}
            <Images images={saved.images} />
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
