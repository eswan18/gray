import { useMutation, useQueryClient } from "@tanstack/react-query";
import { MessageSquare } from "lucide-react";
import { useId, useRef, useState, type KeyboardEvent, type RefObject } from "react";

import { isApiError } from "@/api/errors";
import { useComments } from "@/api/hooks";
import { keys } from "@/api/keys";
import { useRefetchGate } from "@/api/refetch-gate";
import { api } from "@/api/routes";
import type { Comment, Task, User } from "@/api/types.gen";
import { timestampText } from "@/lib/dates";
import { useInFlight } from "@/features/task/in-flight";
import { fieldDraft } from "@/features/task/fields/field-draft";
import { LineMark } from "@/features/task/fields/field-row";
import { fieldMessage } from "@/features/task/fields/field-save";
import { describeFailure, messageOf, toast } from "@/features/task/notices";
import type { TaskPieceProps } from "@/features/task/task-host";
import { Linkified } from "@/lib/linkify";
import { ImageDrop } from "@/features/task/image-drop";
import { Images, useImages } from "@/features/task/images";
import { splitImages, withImages } from "@/lib/images";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { control } from "@/ui/control";

/** The server's bound on a comment's body, after trimming, in characters (api/CLAUDE.md, "Field limits"). */
export const MAX_COMMENT = 20_000;
export const BLANK_COMMENT = "A comment can't be empty.";
export const LONG_COMMENT = "A comment is at most 20,000 characters.";

const NAMES = ["body"] as const;

/** Who wrote a comment, as the panel says it: the signed-in user, or someone else (the API names no one else in version 1). */
function author(c: Comment, me: User): string {
  return c.author_id === me.id ? "You" : "Another member";
}

function CommentBody({ body }: { body: string }) {
  const { text, images } = splitImages(body);
  return (
    <>
      {text && <Linkified text={text} />}
      <Images images={images} />
    </>
  );
}

/**
 * The task's comments: a region
 * headed "Comments", each comment in the server's order (oldest first) as
 * its meta line, "You · Tue 1 Dec, 08:12" in the account's time zone, over
 * its body, plain text with its links (Linkified), never
 * HTML; "No comments yet." when there are none. Then the field that adds
 * one (AddComment).
 */
export function Comments({ task, me, layout }: TaskPieceProps) {
  const headingId = useId();
  const zone = useRef<HTMLElement>(null);
  const comments = useComments(task.id);
  const phone = layout === "phone";
  const Heading = phone ? "h2" : "h3";
  return (
    <section
      ref={zone}
      aria-labelledby={headingId}
      className={cn("relative -m-2 flex flex-col p-2", phone ? "gap-3" : "gap-2.5")}
    >
      {/* The heading's icon, on its line, on the fields' left edge. */}
      <div className="flex items-baseline gap-2">
        <LineMark className="text-muted">
          <MessageSquare size={phone ? 16 : 14} />
        </LineMark>
        <Heading id={headingId} className="text-[15px] font-bold text-fg">
          Comments
        </Heading>
      </div>
      {comments.isPending ? (
        <p className="text-muted">Loading comments…</p>
      ) : comments.isError ? (
        <div className="flex flex-col items-start gap-2">
          <p className="text-muted">{messageOf(comments.error)}</p>
          <Button variant="plain" size={layout} onClick={() => void comments.refetch()}>
            Try again
          </Button>
        </div>
      ) : comments.data.length === 0 ? (
        <p className="text-muted">No comments yet.</p>
      ) : (
        <ol className="flex flex-col gap-3">
          {comments.data.map((c) => (
            <li key={c.id} className="flex min-w-0 flex-col gap-0.5">
              <p className="text-meta text-muted">
                {author(c, me)} ·{" "}
                <time dateTime={c.created_at}>{timestampText(c.created_at, me.timezone)}</time>
              </p>
              <div className="min-w-0 text-body">
                <CommentBody body={c.body} />
              </div>
            </li>
          ))}
        </ol>
      )}
      <AddComment task={task} layout={layout} zone={zone} />
    </section>
  );
}

/**
 * The field that adds a comment: a textarea labelled "Add a comment". On
 * desktop Enter sends (as do Ctrl+Enter, Cmd+Enter and the Add comment
 * button), and Shift+Enter is a new line. On a phone, whose on-screen
 * keyboard has no Shift+Enter to speak of, Enter is a new line, so a
 * comment of several lines is easy to write, and the Add comment button
 * sends it (as do Ctrl+Enter and Cmd+Enter, from a keyboard). The text is trimmed and must be 1 to 20,000 characters, as
 * the server's; otherwise the message, and nothing sent. What is typed is
 * kept as a draft, "comment:<task id>", across a reload or a sign-in, and
 * restored when the field mounts; it is cleared once the comment is added.
 * POST is not safe to repeat, so a comment is sent once, and not again
 * while it is on its way: an answer that never came keeps the text and says
 * the comment may or may not have been added, and the comments are read
 * again so that, if it was, it shows. Only the comments are read again
 * after a comment: no list of tasks shows them.
 */
function AddComment({
  task,
  layout,
  zone,
}: {
  task: Task;
  layout: TaskPieceProps["layout"];
  zone: RefObject<HTMLElement | null>;
}) {
  const qc = useQueryClient();
  const gate = useRefetchGate();
  const draft = fieldDraft(`comment:${task.id}`);
  const errorId = useId();
  const [text, setText] = useState(() => draft.read());
  const [problem, setProblem] = useState<string>();
  // What a screen reader is told once a comment is added: the list gains
  // an item, which nothing announces.
  const [said, setSaid] = useState("");
  // The text as the handlers see it, at once, and for an answer that
  // arrives after more was typed.
  const current = useRef(text);
  const once = useInFlight();
  const add = useMutation({
    // Comments on one task are added in the order sent.
    scope: { id: `comments:${task.id}` },
    mutationFn: (body: string) => api.addComment(task.id, body),
  });
  const phone = layout === "phone";

  const update = (next: string) => {
    current.current = next;
    setText(next);
    draft.keep(next, "");
  };

  const attachments = useImages(
    text,
    (value) => {
      update(value);
      setProblem(undefined);
    },
    "comment",
    phone,
    add.isPending,
  );

  const send = () => {
    if (attachments.busy) return;
    const sent = current.current;
    const body = sent.trim();
    if (body === "") return setProblem(BLANK_COMMENT);
    if ([...body].length > MAX_COMMENT) return setProblem(LONG_COMMENT);
    // One at a time: a second press while one is on its way sends nothing.
    once(() => {
      setProblem(undefined);
      setSaid("");
      return add
        .mutateAsync(body)
        .then((added) => {
          // What was sent goes; anything typed since stays, as a draft.
          if (current.current === sent) update("");
          else {
            // Sent images now belong to this comment alone. Keep any new draft.
            const used = new Set(splitImages(sent).images.map((image) => image.src));
            if (used.size) {
              const draft = splitImages(current.current);
              update(
                withImages(
                  draft.text,
                  draft.images.filter((image) => !used.has(image.src)),
                ),
              );
            }
          }
          // Changed each time, so that a second comment is said again.
          setSaid((was) => (was === "Comment added" ? "Comment added." : "Comment added"));
          qc.setQueryData<Comment[]>(keys.comments(task.id), (list) =>
            list && !list.some((c) => c.id === added.id) ? [...list, added] : list,
          );
        })
        .catch((err: unknown) => {
          const message = fieldMessage(err, NAMES);
          if (message !== null) return setProblem(message);
          if (isApiError(err) && err.kind === "not-found") {
            // The task is gone: reading it again closes the panel, saying so.
            gate.taskChanged(task.id);
            return;
          }
          const t = describeFailure(err, "added", "the comment");
          if (t) toast.show(t);
        })
        .finally(() => {
          void qc.invalidateQueries({ queryKey: keys.comments(task.id), exact: true });
        });
    });
  };

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key !== "Enter" || e.altKey || e.nativeEvent.isComposing) return;
    // A new line: Shift+Enter on desktop, Enter on a phone.
    if (phone ? !(e.ctrlKey || e.metaKey) : e.shiftKey) return;
    e.preventDefault();
    send();
  };

  const described = problem ? errorId : undefined;
  return (
    <div className="flex flex-col items-stretch gap-2">
      <ImageDrop zone={zone} field="comment" receive={add.isPending ? null : attachments.attach} />
      <textarea
        aria-label="Add a comment"
        placeholder="Add a comment…"
        rows={phone ? 2 : 1}
        {...attachments.input}
        aria-invalid={problem ? true : undefined}
        aria-describedby={described}
        onKeyDown={onKeyDown}
        className={cn(
          control,
          "w-full resize-y [field-sizing:content]",
          // One line high until more is typed: a one-line control's height.
          phone ? "min-h-11 rounded-lg p-3" : "min-h-8 py-[5px]",
        )}
      />
      {attachments.previews}
      {problem && (
        <p id={errorId} role="alert" className="text-small text-warn">
          {problem}
        </p>
      )}
      {/* Always there, so that what it comes to say is announced. */}
      <span role="status" className="sr-only">
        {said}
      </span>
      <div className="flex items-center justify-between">
        {attachments.button}
        <Button
          variant="plain"
          size={layout}
          disabled={attachments.busy}
          onClick={send}
          {...(add.isPending ? { "aria-disabled": true as const } : {})}
          className="self-end"
        >
          Add comment
        </Button>
      </div>
    </div>
  );
}
