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

/**
 * The Priority row: a native select, always there (one choice is the whole
 * edit, so it needs no editor to open), labelled by the row. Choosing
 * sends { priority }.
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
  const { error, send } = useFieldSave(save, NAMES);
  return (
    <FieldRow label="Priority" layout={layout} error={error}>
      {(ids) => (
        <select
          aria-labelledby={ids.labelId}
          aria-describedby={ids.errorId}
          aria-invalid={ids.errorId ? true : undefined}
          value={String(task.priority)}
          onChange={(e) => send({ priority: Number(e.target.value) })}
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
