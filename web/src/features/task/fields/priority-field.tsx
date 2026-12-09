import { Flag } from "lucide-react";
import { useState } from "react";

import type { Task } from "@/api/types.gen";
import { FieldRow, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { ChoiceList } from "@/features/task/pickers/choice-list";
import { PriorityMark } from "@/ui/priority-badge";

const NAMES = ["priority"] as const;

/** The server's priorities: 4 is the default, shown as none. */
export const PRIORITIES = [
  { value: 4, label: "None" },
  { value: 1, label: "P1" },
  { value: 2, label: "P2" },
  { value: 3, label: "P3" },
] as const;

/** A priority as the row and its picker write it. */
export function priorityText(priority: number): string {
  return PRIORITIES.find((p) => p.value === priority)?.label ?? `P${priority}`;
}

/** The choices, in the order a picker lists them: the most pressing first, none last. */
const ORDER = [1, 2, 3, 4] as const;

/**
 * The Priority row: its value, as every field's, a button named
 * "Priority: <value>, change" (FieldRow), showing the task's priority as
 * its badge, or None; it opens a picker of P1, P2, P3 and None, the
 * task's checked (ChoiceList). A choice sends { priority } and closes it;
 * Escape closes it unchanged.
 */
export function PriorityField({
  task,
  layout,
  save,
}: {
  task: Task;
  layout: FieldLayout;
  save: SaveTask;
}) {
  const [open, setOpen] = useState(false);
  const { error, send } = useFieldSave(save, NAMES);
  return (
    <FieldRow
      icon={Flag}
      label="Priority"
      layout={layout}
      value={task.priority === 4 ? "None" : <PriorityMark priority={task.priority} />}
      valueText={priorityText(task.priority)}
      empty={task.priority === 4}
      error={error}
      picker={{
        open,
        onOpenChange: setOpen,
        children: (
          <ChoiceList
            label="Priority"
            layout={layout}
            current={String(task.priority)}
            choices={ORDER.map((p) => ({
              key: String(p),
              label: priorityText(p),
              shown: p === 4 ? undefined : <PriorityMark priority={p} />,
            }))}
            onChoose={(chosen) => {
              const priority = Number(chosen);
              setOpen(false);
              if (priority !== task.priority) send({ priority });
            }}
          />
        ),
      }}
    />
  );
}
