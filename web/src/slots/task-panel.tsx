import { X } from "lucide-react";

import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";

export interface TaskPanelSlotProps {
  /** The task's whole id, from the address /task/:id. */
  taskId: string;
  layout: Layout;
  /** Closes the panel: the shell goes to /. */
  onClose(): void;
}

/**
 * MOUNTING POINT for the task panel (plan Task 11). The shell renders this
 * whenever the address is /task/:id: on desktop beside main, after the
 * home's column; on a phone alone, inside main, in place of the home and
 * the header (the task screen has its own Back). Task 11 replaces this
 * export with its panel, for example
 *
 *   export const TaskPanelSlot = ({ taskId, layout, onClose }: TaskPanelSlotProps) =>
 *     layout === "phone" ? <TaskScreen id={taskId} /> : <TaskPanel id={taskId} onClose={onClose} />;
 *
 * Until then it is an empty aside that says the panel is to come, with
 * the panel's Close.
 */
export function TaskPanelSlot({ taskId, layout, onClose }: TaskPanelSlotProps) {
  const phone = layout === "phone";
  return (
    <aside
      aria-label="Task"
      data-task-id={taskId}
      className={
        phone
          ? "flex flex-col gap-4 px-4 pt-[18px]"
          : "sticky top-0 flex h-dvh w-[440px] shrink-0 flex-col gap-[18px] border-l border-line bg-raised px-6 pt-[22px] pb-10"
      }
    >
      <div className="flex justify-end">
        <Button variant="icon" aria-label="Close" size={layout} onClick={onClose}>
          <X aria-hidden="true" size={16} />
        </Button>
      </div>
      <p className="text-muted">The task&apos;s details are not shown here yet.</p>
    </aside>
  );
}
