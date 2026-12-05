import { X } from "lucide-react";
import { useId, useRef, type RefObject } from "react";

import {
  closeOnEscape,
  TaskLoading,
  TaskProblem,
  useOpenTask,
  usePanelFocus,
} from "@/features/task/open-task";
import { TaskBoundary } from "@/features/task/task-boundary";
import { TaskView } from "@/features/task/task-view";
import { usePanelOver } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

export type TaskPanelProps = {
  /** The task's whole id, from the address (/task/<id>). */
  taskId: string;
  /** Closes the panel: Close, Escape, or a task that is gone. It goes back in history to the list it was opened from, as the phone's sheet does, or home in the task's place where the app started (useTaskClose). */
  onClose(): void;
};

/**
 * The task panel on desktop (web design 6, "Open"): an aside on the right,
 * named by the task's title, beside the list it was opened from where the
 * column keeps 552 px of content beside it, and over the right of the
 * page, with a shadow, where it would not (usePanelOver: below 1,100 px
 * wide, or 1,280 px with the rail pinned; phase 2 design 5.2), starting
 * below the header, which stays in reach while the page beneath is not
 * (shell.tsx).
 * Focus moves to the title when the panel opens and goes back to the
 * task's row when it closes; Close and Escape close it, and so does the
 * browser's Back, which takes the address back to the list.
 */
export function TaskPanel({ taskId, onClose }: TaskPanelProps) {
  const over = usePanelOver();
  const titleId = useId();
  const ref = useRef<HTMLElement>(null);
  return (
    // Escape from any control inside closes the panel (closeOnEscape); the
    // aside itself takes no focus and does nothing else.
    // eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
    <aside
      ref={ref}
      aria-labelledby={titleId}
      onKeyDown={closeOnEscape(onClose)}
      className={cn(
        "w-[440px] max-w-full shrink-0 overflow-y-auto border-l border-line bg-raised",
        "px-6 pt-[22px] pb-10",
        over
          ? // Over the right of the page (usePanelOver), from the header's
            // rule (its 65 px, header-frame.ts) to the window's foot. The
            // header stays in reach above it, held at the top
            // (header.tsx), and the rail beside the page; main, beneath
            // it, is inert while it is open (shell.tsx).
            "fixed top-[65px] right-0 bottom-0 z-20 shadow-[0_4px_24px_rgba(0,0,0,0.18)]"
          : // Beside the column, the window's height, beside the header too.
            "sticky top-0 h-dvh",
      )}
    >
      {/* Keyed by the task: another task opened in the panel starts afresh. */}
      <TaskBoundary key={taskId} titleId={titleId} layout="desktop" onClose={onClose}>
        <PanelContent taskId={taskId} titleId={titleId} container={ref} onClose={onClose} />
      </TaskBoundary>
    </aside>
  );
}

function PanelContent({
  taskId,
  titleId,
  container,
  onClose,
}: TaskPanelProps & { titleId: string; container: RefObject<HTMLElement | null> }) {
  const { task, me, gone, failure, retry } = useOpenTask(taskId, onClose);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const ready = task !== undefined && me !== undefined;
  usePanelFocus(container, headingRef, taskId, ready || failure !== null);

  const close = (
    <Button variant="icon" aria-label="Close" onClick={onClose}>
      <X aria-hidden="true" className="size-4" />
    </Button>
  );
  if (ready) {
    return (
      <TaskView
        task={task}
        me={me}
        layout="desktop"
        titleId={titleId}
        headingRef={headingRef}
        onGone={gone}
        titleEnd={close}
      />
    );
  }
  return (
    <div className="flex items-start gap-3">
      <div className="min-w-0 flex-1">
        {failure !== null ? (
          <TaskProblem
            titleId={titleId}
            headingRef={headingRef}
            failure={failure}
            layout="desktop"
            onRetry={retry}
          />
        ) : (
          <TaskLoading titleId={titleId} />
        )}
      </div>
      {close}
    </div>
  );
}
