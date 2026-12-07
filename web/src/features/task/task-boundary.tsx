import { X } from "lucide-react";
import { Component, type ReactNode } from "react";

import type { FieldLayout } from "@/features/task/fields/field-row";
import { SheetBody, SheetHeader } from "@/features/task/sheet-frame";
import { reportError } from "@/lib/error-reports";
import { Button } from "@/ui/button";

type Props = {
  /** The id the heading carries: what the panel or sheet is labelled by. */
  titleId: string;
  layout: FieldLayout;
  /** The task's close (useTaskClose): the panel's Close on desktop; on a phone the sheet's Close is its own (sheet-frame.tsx). */
  onClose(): void;
  children: ReactNode;
};

/**
 * Catches an error thrown while the task panel, or the phone's task
 * sheet, renders (a task the server sent in a shape this build does not
 * expect, or a bug), so that it takes down only the task: the home beside
 * it, the header and the toasts stay. In its place it says so, with the
 * task's own way out. Keyed by the task where it is used, so another task
 * starts afresh. The shell's own error page (RouteError) is left for what
 * fails outside the task. React reports the error on the console; nothing
 * here says more, since an error's text can quote the task. What it
 * catches is reported (lib/error-reports.ts), when the server passes
 * reports on.
 */
export class TaskBoundary extends Component<Props, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError(): { failed: boolean } {
    return { failed: true };
  }

  componentDidCatch(error: unknown): void {
    reportError(error, "render");
  }

  render(): ReactNode {
    if (!this.state.failed) return this.props.children;
    return <TaskFailed {...this.props} />;
  }
}

function TaskFailed({ titleId, layout, onClose }: Props) {
  const phone = layout === "phone";
  const Heading = phone ? "h1" : "h2";
  const heading = (
    <Heading id={titleId} tabIndex={-1} className="min-w-0 flex-1 font-semibold text-fg">
      Couldn't show this task
    </Heading>
  );
  const words = (
    <p className="text-muted">
      Gray hit a problem showing it. The rest of the app still works: close it and open it again, or
      reload the page.
    </p>
  );
  if (phone) {
    // The sheet's own header, with its Close and its drag: the sheet stays.
    return (
      <>
        <SheetHeader />
        <SheetBody>
          <div className="flex flex-col gap-2">
            {heading}
            {words}
          </div>
        </SheetBody>
      </>
    );
  }
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-start gap-3">
        {heading}
        <Button variant="icon" aria-label="Close" onClick={onClose}>
          <X aria-hidden="true" className="size-4" />
        </Button>
      </div>
      {words}
    </div>
  );
}
