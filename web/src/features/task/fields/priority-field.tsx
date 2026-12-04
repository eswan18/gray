import { useState } from "react";

import type { Task } from "@/api/types.gen";
import { controlClass, FieldRow, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { cn } from "@/ui/cn";

const NAMES = ["priority"] as const;

/** The server's priorities: 4 is the default, shown as none. */
const PRIORITIES = [
  { value: 4, label: "None" },
  { value: 1, label: "P1" },
  { value: 2, label: "P2" },
  { value: 3, label: "P3" },
] as const;

/** A priority as the row and its select write it. */
function priorityText(priority: number): string {
  return PRIORITIES.find((p) => p.value === priority)?.label ?? `P${priority}`;
}

/**
 * The Priority row: its value, as every field's, a button named
 * "Priority: <value>, change" (FieldRow), which opens a native select
 * labelled by the row, with focus in it. Choosing another priority sends
 * { priority } and closes it; Escape, or leaving it, closes it unchanged.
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
  const [editing, setEditing] = useState(false);
  const { error, send } = useFieldSave(save, NAMES);
  return (
    <FieldRow
      label="Priority"
      layout={layout}
      value={priorityText(task.priority)}
      onEdit={() => setEditing(true)}
      editing={editing}
      onCancel={() => setEditing(false)}
      error={error}
    >
      {(ids) => (
        <select
          aria-labelledby={ids.labelId}
          aria-describedby={ids.errorId}
          aria-invalid={ids.errorId ? true : undefined}
          value={String(task.priority)}
          onChange={(e) => {
            const priority = Number(e.target.value);
            setEditing(false);
            if (priority !== task.priority) send({ priority });
          }}
          onBlur={() => setEditing(false)}
          className={cn(controlClass, "py-0.5", layout === "phone" && "min-h-11")}
        >
          {PRIORITIES.map((p) => (
            <option key={p.value} value={p.value}>
              {p.label}
            </option>
          ))}
        </select>
      )}
    </FieldRow>
  );
}
