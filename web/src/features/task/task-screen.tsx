import { ChevronLeft } from "lucide-react";
import { useId, useRef, type RefObject } from "react";

import {
  closeOnEscape,
  TaskLoading,
  TaskProblem,
  useOpenTask,
  usePanelFocus,
} from "@/features/task/open-task";
import { useTaskPanelHost } from "@/features/task/task-host";
import { TaskBoundary } from "@/features/task/task-boundary";
import { TaskView } from "@/features/task/task-view";
import { Button } from "@/ui/button";

export type TaskScreenProps = {
  /** The task's whole id, from the address (/task/<id>). */
  taskId: string;
  /** Back: the shell goes back in the app's history, or to "/" when there is none (useTaskClose). */
  onClose(): void;
};

/**
 * The task on a phone (web design 6, "Open"): the whole screen, with a
 * header holding Back and the actions (Task 13's Skip and Delete, from the
 * host), then the task. Every target is at least 44 px.
 */
export function TaskScreen({ taskId, onClose }: TaskScreenProps) {
  const titleId = useId();
  const ref = useRef<HTMLElement>(null);
  return (
    // Escape (a phone with a keyboard) goes back, as on desktop.
    // eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
    <section
      ref={ref}
      aria-labelledby={titleId}
      onKeyDown={closeOnEscape(onClose)}
      className="flex min-h-dvh flex-col bg-bg"
    >
      <TaskBoundary key={taskId} titleId={titleId} layout="phone" onClose={onClose}>
        <ScreenContent taskId={taskId} titleId={titleId} container={ref} onClose={onClose} />
      </TaskBoundary>
    </section>
  );
}

function ScreenContent({
  taskId,
  titleId,
  container,
  onClose,
}: TaskScreenProps & { titleId: string; container: RefObject<HTMLElement | null> }) {
  const { actions: Actions } = useTaskPanelHost();
  const { task, me, gone, failure, retry } = useOpenTask(taskId, onClose);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const ready = task !== undefined && me !== undefined;
  usePanelFocus(container, headingRef, taskId, ready || failure !== null);

  return (
    <>
      <div className="flex items-center gap-1 border-b border-line px-2 py-1.5">
        <Button variant="ghost" size="phone" onClick={onClose} className="gap-0.5 pl-1">
          <ChevronLeft aria-hidden="true" className="size-5" />
          Back
        </Button>
        {ready && Actions && (
          <div className="ml-auto flex items-center gap-1">
            <Actions task={task} me={me} layout="phone" place="header" />
          </div>
        )}
      </div>
      <div className="px-4 py-[18px]">
        {ready ? (
          <TaskView
            task={task}
            me={me}
            layout="phone"
            titleId={titleId}
            headingRef={headingRef}
            onGone={gone}
          />
        ) : failure !== null ? (
          <TaskProblem
            titleId={titleId}
            headingRef={headingRef}
            failure={failure}
            layout="phone"
            onRetry={retry}
            heading="h1"
          />
        ) : (
          <TaskLoading titleId={titleId} />
        )}
      </div>
    </>
  );
}
