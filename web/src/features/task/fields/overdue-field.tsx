import { History } from "lucide-react";
import { useState } from "react";

import type { Task } from "@/api/types.gen";
import { FieldRow, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { ChoiceList } from "@/features/task/pickers/choice-list";
import { overdueWords } from "@/lib/repeat";

const MODES = ["stay", "bump_today", "bump_next", "expire"] as const;
const NAMES = ["overdue_mode", "rrule", "due_date"] as const;

/** Why a one-off task cannot move to its next occurrence. */
export const REPEATING_ONLY = "Repeating tasks only";

/**
 * The When overdue row: its value, a button named "When overdue: <mode>,
 * change" (FieldRow), opening a picker of the four modes, the task's
 * checked (ChoiceList); "Moves to the next occurrence" only for a
 * repeating task, saying so for a one-off. A choice sends { overdue_mode }
 * and closes it.
 */
export function OverdueField({
  task,
  layout,
  save,
}: {
  task: Pick<Task, "overdue_mode" | "rrule">;
  layout: FieldLayout;
  save: SaveTask;
}) {
  const [open, setOpen] = useState(false);
  const { error, send } = useFieldSave(save, NAMES);
  return (
    <FieldRow
      icon={History}
      label="When overdue"
      layout={layout}
      value={overdueWords(task.overdue_mode)}
      error={error}
      picker={{
        open,
        onOpenChange: setOpen,
        children: (
          <ChoiceList
            label="When overdue"
            layout={layout}
            current={task.overdue_mode}
            choices={MODES.map((mode) => {
              const repeatsOnly = mode === "bump_next" && task.rrule === null;
              return {
                key: mode,
                label: overdueWords(mode),
                disabled: repeatsOnly,
                aside: repeatsOnly ? REPEATING_ONLY : undefined,
              };
            })}
            onChoose={(chosen) => {
              const overdue_mode = chosen;
              setOpen(false);
              if (overdue_mode !== task.overdue_mode) send({ overdue_mode });
            }}
          />
        ),
      }}
    />
  );
}
