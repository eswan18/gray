import type { LucideIcon } from "lucide-react";
import { Calendar, Plus } from "lucide-react";
import { useEffect, useId, useRef, useState, type ReactNode, type Ref } from "react";

import type { DateString, Task, TaskPatch, User } from "@/api/types.gen";
import { DateTile, EmptyTile } from "@/features/task/fields/date-tile";
import { DueEditor } from "@/features/task/fields/due-field";
import { LineMark, useEditorFocus, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { OverdueField } from "@/features/task/fields/overdue-field";
import { ReadyField } from "@/features/task/fields/ready-field";
import { RepeatField } from "@/features/task/fields/repeat-field";
import { escapeUsed } from "@/features/task/escape";
import { addDays, dueText, formatDate } from "@/lib/dates";
import { dueAside } from "@/lib/due-when";
import { cn } from "@/ui/cn";
import { OVERDUE_WORDS, overdueDate } from "@/ui/overdue";
import { VisuallyHidden } from "@/ui/visually-hidden";

/** The quick dates: today, tomorrow and a week on, counted from the account's today. */
export function quickDates(today: DateString): { label: string; date: DateString }[] {
  return [
    { label: "Today", date: today },
    { label: "Tomorrow", date: addDays(today, 1) },
    { label: "In a week", date: addDays(today, 7) },
  ];
}

/**
 * A small rounded button under the date: a dashed one offers what a task
 * does not have yet ("+ Repeat"); a solid one does something at once (a
 * quick date). Its words sit on the line of the pills beside it; on a phone
 * it is a 44 px target.
 */
export function Pill({
  icon: Icon,
  dashed = false,
  layout,
  onClick,
  children,
  label,
  ref,
}: {
  ref?: Ref<HTMLButtonElement>;
  icon: LucideIcon;
  dashed?: boolean;
  layout: FieldLayout;
  onClick(): void;
  children: ReactNode;
  /** The pill's name, when its words alone would not say what it does. */
  label?: string;
}) {
  const phone = layout === "phone";
  return (
    <button
      ref={ref}
      type="button"
      aria-label={label}
      onClick={onClick}
      className={cn(
        "inline-flex items-baseline gap-1.5 rounded-full border",
        phone ? "min-h-11 px-3 py-[11px]" : "min-h-[26px] px-2.5 py-[3px] text-meta",
        dashed
          ? "border-dashed border-control text-muted mouse-hover:text-fg"
          : "border-line-strong text-fg",
        "mouse-hover:bg-chip",
      )}
    >
      <LineMark>
        <Icon size={phone ? 15 : 13} />
      </LineMark>
      {children}
    </button>
  );
}

/** The row of pills under the date. */
function Pills({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap items-baseline gap-1.5 pt-1.5">{children}</div>;
}

/**
 * The Schedule group: when the task is due,
 * and what follows from it. A task with a due date leads with it, one
 * button: the date's tile, then the date as the panel writes it (dueText),
 * large, and under it how far off it is (dueAside). Then a row for each
 * extra the task has (Repeats; Ready, a date or a lead; When overdue, for a
 * repeating task or one whose mode is not the default "stay"), and a
 * dashed pill for each it could have: "+ Repeat" (with a due date), "+
 * Ready date" (a one-off) or "+ Ready lead" (a repeating task's days
 * before each due date, as the CLI calls them). A task with no due date
 * has an empty tile, "Add a date", and the quick dates, each of which sets
 * the date at once.
 */
export function ScheduleGroup({
  task,
  me,
  layout,
  save,
}: {
  task: Task;
  me: User;
  layout: FieldLayout;
  save: SaveTask;
}) {
  const [adding, setAdding] = useState<"repeats" | "ready" | null>(null);
  const repeating = task.rrule !== null;
  const hasReady = repeating ? task.ready_lead_days !== null : task.ready_date !== null;
  const showRepeats = repeating || adding === "repeats";
  const showReady = hasReady || adding === "ready";
  const showOverdue = repeating || task.overdue_mode !== "stay";
  // A row asked for from its pill is the task's own once the task has it.
  if ((adding === "repeats" && repeating) || (adding === "ready" && hasReady)) setAdding(null);
  const phone = layout === "phone";
  // A row asked for and cancelled gives focus back to its pill.
  const repeatPill = useRef<HTMLButtonElement>(null);
  const readyPill = useRef<HTMLButtonElement>(null);
  const refocus = useRef<"repeats" | "ready" | null>(null);
  useEffect(() => {
    const which = refocus.current;
    if (which === null || adding !== null) return;
    refocus.current = null;
    (which === "repeats" ? repeatPill : readyPill).current?.focus();
  }, [adding]);
  const done = () => {
    refocus.current = adding;
    setAdding(null);
  };
  const due = useFieldSave(save, NAMES);

  const pills: ReactNode[] = [];
  if (task.due_date === null) {
    for (const q of quickDates(me.today)) {
      pills.push(
        <Pill
          key={q.label}
          icon={Calendar}
          layout={layout}
          onClick={() => due.send({ due_date: q.date })}
        >
          {q.label}
          <VisuallyHidden> {formatDate(q.date, me.today)}</VisuallyHidden>
        </Pill>,
      );
    }
  }
  if (!showRepeats && task.due_date !== null) {
    pills.push(
      <Pill
        key="repeat"
        ref={repeatPill}
        icon={Plus}
        dashed
        layout={layout}
        label="Add a repeat"
        onClick={() => setAdding("repeats")}
      >
        Repeat
      </Pill>,
    );
  }
  if (!showReady) {
    const words = repeating ? "Ready lead" : "Ready date";
    pills.push(
      <Pill
        key="ready"
        ref={readyPill}
        icon={Plus}
        dashed
        layout={layout}
        label={`Add a ${words.toLowerCase()}`}
        onClick={() => setAdding("ready")}
      >
        {words}
      </Pill>,
    );
  }

  const rows = (
    <>
      {showRepeats && (
        <RepeatField
          task={task}
          me={me}
          onSave={save}
          layout={layout}
          startEditing={adding === "repeats"}
          onDone={done}
        />
      )}
      {showReady && (
        <ReadyField
          task={task}
          today={me.today}
          layout={layout}
          save={save}
          startEditing={adding === "ready"}
          onDone={done}
        />
      )}
      {showOverdue && <OverdueField task={task} layout={layout} save={save} />}
    </>
  );
  return (
    <>
      <DueHeadline task={task} today={me.today} layout={layout} due={due} />
      {(showRepeats || showReady || showOverdue) && (
        <div
          className={cn("flex flex-col", phone ? "mt-1 border-t border-line" : "gap-0.5 pt-1.5")}
        >
          {rows}
        </div>
      )}
      {pills.length > 0 && <Pills>{pills}</Pills>}
    </>
  );
}

const NAMES = ["due_date", "due_time"] as const;

/**
 * The headline's button: the tile and the date, centred on each other; on
 * desktop the values' ground under a mouse or focus, drawn in its own
 * padding so that the tile stays on the group's left edge.
 */
function headlineClass(layout: FieldLayout): string {
  return layout === "phone"
    ? "flex min-h-14 w-full items-center gap-3 rounded-md text-left"
    : cn(
        "-mx-2 flex min-h-10 items-center gap-3 rounded-md px-2 py-1 text-left",
        "mouse-hover:bg-chip focus-visible:bg-chip aria-expanded:bg-chip",
      );
}

/**
 * The due date's headline: for a task with one, a button named "Due:
 * <due>, change" (an overdue one "Due: Overdue, <due>, change", as a row
 * says it), described by how far off it is, holding the date's tile, the
 * date, large and semibold, and that line under it; overdue, the tile and
 * the date in the warning colour, and "Overdue" said in words on the line.
 * For a task with none, an empty tile and "Add a date", then the quick
 * dates, Today, Tomorrow and In a week, each a pill that sets the date at
 * once, named with its date. The button opens the date's editor under it.
 */
function DueHeadline({
  task,
  today,
  layout,
  due: { error, send },
}: {
  task: Task;
  today: DateString;
  layout: FieldLayout;
  /** The due date's save, which the quick dates share. */
  due: ReturnType<typeof useFieldSave>;
}) {
  const id = useId();
  const [editing, setEditing] = useState(false);
  const [problem, setProblem] = useState<string>();
  const buttonRef = useRef<HTMLButtonElement>(null);
  const editorRef = useRef<HTMLDivElement>(null);
  useEditorFocus(editing, buttonRef, editorRef);
  const close = () => {
    setProblem(undefined);
    setEditing(false);
  };
  const phone = layout === "phone";
  const text = dueText(task, today);
  const overdue = task.is_overdue && task.due_date !== null;
  const asideId = `${id}-aside`;
  const errorId = `${id}-error`;
  const message = problem ?? error;

  const headline =
    task.due_date === null ? (
      <button
        ref={buttonRef}
        type="button"
        aria-describedby={message ? errorId : undefined}
        onClick={() => setEditing(true)}
        className={cn(headlineClass(layout), "text-muted")}
      >
        <EmptyTile layout={layout} />
        <span className={phone ? "text-[17px]" : "text-[15.5px]"}>Add a date</span>
      </button>
    ) : (
      <button
        ref={buttonRef}
        type="button"
        aria-label={`Due: ${overdue ? OVERDUE_WORDS : ""}${text}, change`}
        aria-describedby={message ? `${asideId} ${errorId}` : asideId}
        onClick={() => setEditing(true)}
        className={headlineClass(layout)}
      >
        <DateTile date={task.due_date} overdue={overdue} layout={layout} />
        <span className="flex min-w-0 flex-col gap-px">
          <span
            className={cn(
              "font-semibold [overflow-wrap:anywhere]",
              phone ? "text-[17px] leading-6" : "text-[15.5px] leading-5",
              overdue ? overdueDate : "text-fg",
            )}
          >
            {text}
          </span>
          <span className={cn("text-meta", overdue ? "text-warn" : "text-muted")}>
            {overdue && "Overdue · "}
            <span id={asideId}>{dueAside(task, today)}</span>
          </span>
        </span>
      </button>
    );

  return (
    <div className="flex flex-col gap-1">
      {headline}
      {editing && (
        // Escape cancels from any of the editor's controls, unless a dialog
        // above used it (escape.ts). The listener only hears keys bubbling
        // from those real controls.
        // eslint-disable-next-line jsx-a11y/no-static-element-interactions
        <div
          ref={editorRef}
          className="pt-1"
          onKeyDown={(e) => {
            if (e.key !== "Escape" || escapeUsed(e)) return;
            e.preventDefault();
            e.stopPropagation();
            close();
          }}
        >
          <span id={`${id}-label`} hidden>
            Due
          </span>
          <DueEditor
            task={task}
            layout={layout}
            ids={{ labelId: `${id}-label`, errorId: message ? errorId : undefined }}
            invalid={problem !== undefined}
            onProblem={setProblem}
            onCancel={close}
            onSend={(patch: TaskPatch | null) => {
              close();
              if (patch) send(patch);
            }}
          />
        </div>
      )}
      {message && (
        <p id={errorId} role="alert" className="text-small text-warn">
          {message}
        </p>
      )}
    </div>
  );
}
