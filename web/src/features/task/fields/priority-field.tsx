import { Flag } from "lucide-react";
import { useState } from "react";

import type { Task } from "@/api/types.gen";
import { ChoiceSelect } from "@/features/task/fields/choice-select";
import { FieldRow, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { cn } from "@/ui/cn";
import { controlClass } from "@/ui/control";
import { PriorityMark } from "@/ui/priority-badge";

const NAMES = ["priority"] as const;

/** The server's priorities: 4 is the default, shown as none. */
export const PRIORITIES = [
  { value: 4, label: "None" },
  { value: 1, label: "P1" },
  { value: 2, label: "P2" },
  { value: 3, label: "P3" },
] as const;

/** A priority as the row and its select write it. */
export function priorityText(priority: number): string {
  return PRIORITIES.find((p) => p.value === priority)?.label ?? `P${priority}`;
}

/**
 * The Priority row: its value, as every field's, a button named
 * "Priority: <value>, change" (FieldRow), which opens a native select
 * labelled by the row, with focus in it (ChoiceSelect). A choice by the
 * pointer, or from the open list, sends { priority } and closes it; the
 * arrows on the closed select only move it, and Enter, or leaving it,
 * sends what it shows; Escape closes it unchanged.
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
      icon={Flag}
      label="Priority"
      layout={layout}
      value={task.priority === 4 ? "None" : <PriorityMark priority={task.priority} />}
      valueText={priorityText(task.priority)}
      empty={task.priority === 4}
      onEdit={() => setEditing(true)}
      editing={editing}
      onCancel={() => setEditing(false)}
      error={error}
    >
      {(ids) => (
        <ChoiceSelect
          labelledBy={ids.labelId}
          describedBy={ids.errorId}
          invalid={ids.errorId !== undefined}
          value={String(task.priority)}
          onCommit={(chosen) => {
            const priority = Number(chosen);
            setEditing(false);
            if (priority !== task.priority) send({ priority });
          }}
          className={cn(controlClass, layout === "phone" && "min-h-11")}
        >
          {PRIORITIES.map((p) => (
            <option key={p.value} value={p.value}>
              {p.label}
            </option>
          ))}
        </ChoiceSelect>
      )}
    </FieldRow>
  );
}
