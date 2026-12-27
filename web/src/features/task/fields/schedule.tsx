import type { LucideIcon } from "lucide-react";
import { Calendar, Plus } from "lucide-react";
import {
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
  type Ref,
} from "react";

import type { Task, User } from "@/api/types.gen";
import { DateTile, EmptyTile } from "@/features/task/fields/date-tile";
import { LineMark, type FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave, type SaveTask } from "@/features/task/fields/field-save";
import { OverdueField } from "@/features/task/fields/overdue-field";
import { ReadyField } from "@/features/task/fields/ready-field";
import { RepeatEditor, RepeatField } from "@/features/task/fields/repeat-field";
import { quickDates } from "@/features/task/pickers/due-dates";
import {
  DueBody,
  FIELD_NAMES,
  ReadyBody,
  type FieldSend,
} from "@/features/task/pickers/due-picker";
import { Picker } from "@/features/task/pickers/picker";
import { dueText, formatDate } from "@/lib/dates";
import { dueAside } from "@/lib/due-when";
import { cn } from "@/ui/cn";
import { overdueDate } from "@/ui/overdue";
import { VisuallyHidden } from "@/ui/visually-hidden";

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
  children,
  label,
  ref,
  ...rest
}: Omit<ComponentProps<"button">, "className" | "children"> & {
  ref?: Ref<HTMLButtonElement>;
  icon: LucideIcon;
  dashed?: boolean;
  layout: FieldLayout;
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
      {...rest}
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
  const [repeatOpen, setRepeatOpen] = useState(false);
  const repeatSaving = useRef(false);
  const [readyOpen, setReadyOpen] = useState(false);
  const repeating = task.rrule !== null;
  const hasReady = repeating ? task.ready_lead_days !== null : task.ready_date !== null;
  const showOverdue = repeating || task.overdue_mode !== "stay";
  const phone = layout === "phone";
  const readyPill = useRef<HTMLButtonElement>(null);
  const readyValue = useRef<HTMLButtonElement>(null);
  // A pill's picker closed once its row is there (a ready date chosen, a
  // repeat saved): the row takes the pill's place, and focus goes to its
  // value as it is shown (the task shows the change as the picker closes,
  // or a moment after). Closed with nothing sent, focus goes back to the pill.
  const focusReady = useRef(false);
  useEffect(() => {
    if (!focusReady.current || !hasReady) return;
    focusReady.current = false;
    readyValue.current?.focus();
  }, [hasReady]);
  const rows = useRef<HTMLDivElement>(null);
  const repeatValue = () =>
    rows.current?.querySelector<HTMLButtonElement>('button[aria-label^="Repeats: "]') ?? null;
  const due = useFieldSave(save, FIELD_NAMES.due);
  const ready = useFieldSave(save, FIELD_NAMES.ready);
  const overdue = useFieldSave(save, FIELD_NAMES.overdue);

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
  // Kept while its picker is open: a repeat saved shows at once, before the
  // server has it, and a refusal is to be seen beside the editor.
  if ((!repeating || repeatOpen) && task.due_date !== null) {
    pills.push(
      <Picker
        key="repeat"
        layout={layout}
        title="Repeats"
        shape="form"
        closeWord="Cancel"
        open={repeatOpen}
        onOpenChange={(next) => {
          if (next || !repeatSaving.current) setRepeatOpen(next);
        }}
        onCloseAutoFocus={(e) => {
          const value = repeatValue();
          if (value === null) return;
          e.preventDefault();
          value.focus();
        }}
        trigger={
          <Pill icon={Plus} dashed layout={layout} label="Add a repeat">
            Repeat
          </Pill>
        }
      >
        <RepeatEditor
          task={task}
          me={me}
          onSave={save}
          layout={layout}
          onSaving={(now) => void (repeatSaving.current = now)}
          onClose={() => setRepeatOpen(false)}
        />
      </Picker>,
    );
  }
  // Kept while its picker is open, as the repeat's: a lead saved as its
  // field is left shows at once, and the picker is still the person's to
  // close.
  if (!hasReady || readyOpen) {
    const words = repeating ? "Ready lead" : "Ready date";
    pills.push(
      <Picker
        key="ready"
        layout={layout}
        title="Ready"
        shape="form"
        open={readyOpen}
        onOpenChange={setReadyOpen}
        // Back to the pill; once the task has the date chosen, the pill
        // gives way to the Ready row, and focus goes to its value (below).
        onCloseAutoFocus={(e) => {
          e.preventDefault();
          (readyValue.current ?? readyPill.current)?.focus();
        }}
        trigger={
          <Pill
            ref={readyPill}
            icon={Plus}
            dashed
            layout={layout}
            label={`Add a ${words.toLowerCase()}`}
          >
            {words}
          </Pill>
        }
      >
        <ReadyBody
          task={task}
          today={me.today}
          layout={layout}
          send={ready.send}
          error={ready.error}
          refuse={ready.refuse}
          onDone={() => {
            focusReady.current = true;
            setReadyOpen(false);
          }}
        />
      </Picker>,
    );
  }

  const extras = (
    <>
      {repeating && <RepeatField task={task} me={me} onSave={save} layout={layout} />}
      {hasReady && (
        <ReadyField
          task={task}
          today={me.today}
          layout={layout}
          ready={ready}
          valueRef={readyValue}
        />
      )}
      {showOverdue && <OverdueField task={task} layout={layout} overdue={overdue} />}
    </>
  );
  return (
    <>
      <DueHeadline
        task={task}
        me={me}
        layout={layout}
        fields={{ due, ready, overdue }}
        save={save}
      />
      {(repeating || hasReady || showOverdue) && (
        <div
          ref={rows}
          className={cn("flex flex-col", phone ? "mt-1 border-t border-line" : "gap-0.5 pt-1.5")}
        >
          {extras}
        </div>
      )}
      {pills.length > 0 && <Pills>{pills}</Pills>}
      {/* A refusal for a field that has no row (taken back, the pill is there again). */}
      {[
        !hasReady && !readyOpen ? ready.error : undefined,
        !showOverdue ? overdue.error : undefined,
      ].map(
        (message, i) =>
          message && (
            <p key={i} role="alert" className="text-small text-warn">
              {message}
            </p>
          ),
      )}
    </>
  );
}

/**
 * The headline's button: the tile and the date, centred on each other; on
 * desktop the values' ground under a mouse or focus, drawn in its own
 * padding so that the tile stays on the group's left edge.
 */
function headlineClass(layout: FieldLayout): string {
  return layout === "phone"
    ? "flex min-h-14 w-full items-center gap-3 rounded-lg text-left"
    : cn(
        "-mx-2 flex min-h-10 items-center gap-3 self-start rounded-lg px-2 py-1 text-left",
        "mouse-hover:bg-chip focus-visible:bg-chip aria-expanded:bg-chip",
      );
}

/**
 * The due date's headline: one button, which opens the Due picker
 * (DueBody) under it. For a task with a date it holds the date's tile,
 * the date, large and semibold, and under it how far off it is (dueAside);
 * overdue, the tile and the date in the warning colour, and "Overdue" said
 * in words on that line. Its name says the words shown, in their order
 * (WCAG 2.5.3): "Due: <due>, <how far>, change", or "Due: <due>, Overdue,
 * <how far>, change".
 * For a task with none it holds an empty tile and "Add a date". It stays
 * the one button as a date is chosen or cleared, so that the picker hung
 * from it stays open.
 */
function DueHeadline({
  task,
  me,
  layout,
  fields,
  save,
}: {
  task: Task;
  me: User;
  layout: FieldLayout;
  /** The fields' saves, which the quick dates and the rows share. */
  fields: { due: FieldSend; ready: FieldSend; overdue: FieldSend };
  save: SaveTask;
}) {
  const { error } = fields.due;
  const id = useId();
  const [open, setOpen] = useState(false);
  // The picker shows the repeat's form, which closing leaves unsent.
  const [drafting, setDrafting] = useState(false);
  const today = me.today;
  const phone = layout === "phone";
  const text = dueText(task, today);
  const overdue = task.is_overdue && task.due_date !== null;
  const errorId = `${id}-error`;
  // While the picker is open it says the message itself.
  const message = open ? undefined : error;
  const dated = task.due_date !== null;
  const aside = dueAside(task, today);

  const headline = (
    <button
      type="button"
      aria-label={dated ? `Due: ${text}, ${overdue ? "Overdue, " : ""}${aside}, change` : undefined}
      aria-describedby={message ? errorId : undefined}
      className={cn(headlineClass(layout), !dated && "text-muted")}
    >
      {task.due_date === null ? (
        <>
          <EmptyTile layout={layout} />
          <span className={phone ? "text-[17px]" : "text-[15.5px]"}>Add a date</span>
        </>
      ) : (
        <>
          <DateTile date={task.due_date} overdue={overdue} layout={layout} />
          <span className="flex min-w-0 flex-col gap-px">
            <span
              className={cn(
                "font-bold [overflow-wrap:anywhere]",
                phone ? "text-[17px] leading-6" : "text-[15.5px] leading-5",
                overdue ? overdueDate : "text-fg",
              )}
            >
              {text}
            </span>{" "}
            <span className={cn("text-meta", overdue ? "text-warn" : "text-muted")}>
              {overdue && "Overdue · "}
              {aside}
            </span>
          </span>
        </>
      )}
    </button>
  );

  return (
    <div className="flex flex-col gap-1">
      <Picker
        layout={layout}
        title="Due"
        shape="form"
        done={!drafting}
        closeWord={drafting ? "Cancel" : "Done"}
        open={open}
        onOpenChange={setOpen}
        trigger={headline}
      >
        <DueBody
          task={task}
          me={me}
          today={today}
          layout={layout}
          {...fields}
          save={save}
          onDrafting={setDrafting}
        />
      </Picker>
      {message && (
        <p id={errorId} role="alert" className="text-small text-warn">
          {message}
        </p>
      )}
    </div>
  );
}
