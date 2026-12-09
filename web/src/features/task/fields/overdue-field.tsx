import { History } from "lucide-react";
import { useState } from "react";

import type { Task } from "@/api/types.gen";
import { ChoiceSelect } from "@/features/task/fields/choice-select";
import { FieldRow, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { overdueWords } from "@/lib/repeat";
import { cn } from "@/ui/cn";
import { controlClass } from "@/ui/control";

const MODES = ["stay", "bump_today", "bump_next", "expire"] as const;
const NAMES = ["overdue_mode", "rrule", "due_date"] as const;

export function OverdueField({
  task,
  layout,
  save,
}: {
  task: Pick<Task, "overdue_mode" | "rrule">;
  layout: FieldLayout;
  save: SaveTask;
}) {
  const [editing, setEditing] = useState(false);
  const { error, send } = useFieldSave(save, NAMES);
  return (
    <FieldRow
      icon={History}
      label="When overdue"
      layout={layout}
      value={overdueWords(task.overdue_mode)}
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
          value={task.overdue_mode}
          onCommit={(overdue_mode) => {
            setEditing(false);
            if (overdue_mode !== task.overdue_mode) send({ overdue_mode });
          }}
          className={cn(controlClass, layout === "phone" && "min-h-11")}
        >
          {MODES.map((mode) => (
            <option key={mode} value={mode} disabled={mode === "bump_next" && task.rrule === null}>
              {overdueWords(mode)}
            </option>
          ))}
        </ChoiceSelect>
      )}
    </FieldRow>
  );
}
