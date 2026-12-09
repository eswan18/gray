import {
  ArrowLeft,
  Check,
  ChevronRight,
  History,
  Hourglass,
  Repeat,
  type LucideIcon,
} from "lucide-react";
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";

import type { DateString, Task, TaskPatch, User } from "@/api/types.gen";
import {
  LineMark,
  RowIcon,
  rowGrid,
  ValueWords,
  type FieldLayout,
} from "@/features/task/fields/field-row";
import type { SaveTask } from "@/features/task/fields/field-save";
import { REPEATING_ONLY } from "@/features/task/fields/overdue-field";
import { BAD_LEAD, readyShown } from "@/features/task/fields/ready-field";
import { RepeatEditor, repeatShown } from "@/features/task/fields/repeat-field";
import { Calendar } from "@/features/task/pickers/calendar";
import { ChoiceList } from "@/features/task/pickers/choice-list";
import { addDays, formatDate } from "@/lib/dates";
import { MAX_LEAD_DAYS, overdueWords } from "@/lib/repeat";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { controlClass } from "@/ui/control";

/** The quick dates: today, tomorrow and a week on, counted from the account's today. */
export function quickDates(today: DateString): { label: string; date: DateString }[] {
  return [
    { label: "Today", date: today },
    { label: "Tomorrow", date: addDays(today, 1) },
    { label: "In a week", date: addDays(today, 7) },
  ];
}

/** Why the time cannot be set yet: the server refuses a time without a date. */
export const TIME_NEEDS_DATE = "A time needs a date.";

const MODES = ["stay", "bump_today", "bump_next", "expire"] as const;

/** A message from the server, or why nothing was sent, at the top of a picker: the row under it is hidden while the picker is open. */
function Refusal({ id, message }: { id?: string; message: string | undefined }) {
  if (!message) return null;
  return (
    <p id={id} role="alert" className="text-small text-warn">
      {message}
    </p>
  );
}

export type DueBodyProps = {
  task: Task;
  me: User;
  /** The account's today: what the quick dates count from, and the calendar marks. */
  today: DateString;
  layout: FieldLayout;
  /**
   * How the due date or time, the ready date or lead, and the overdue mode
   * are sent and their refusals heard (useFieldSave): the caller's, which
   * outlive the picker, so that a refusal that comes once it has closed
   * is still shown beside the row.
   */
  due: FieldSend;
  ready: FieldSend;
  overdue: FieldSend;
  /** A field's save, for the repeat changed from here (its editor shows its own refusals). */
  save: SaveTask;
};

/** A field's useFieldSave: its send, and the server's message for it. */
export type FieldSend = { send(patch: TaskPatch): void; error: string | undefined };

/** The names useFieldSave hears a refusal of each by. */
export const FIELD_NAMES = {
  due: ["due_date", "due_time"],
  ready: ["ready_date", "ready_lead_days"],
  overdue: ["overdue_mode", "rrule", "due_date"],
} as const;

type View = "due" | "repeats" | "ready" | "overdue";

/**
 * What the Due picker holds, the task panel's and a row's menu's "Due…"
 * alike: the quick dates (Today, Tomorrow, In a week, each with its date,
 * and No date for a one-off task with one), the month's calendar, and the
 * time, the time disabled until there is a date. A quick date or a day
 * saves at once and the picker stays open, so that the date and its time
 * or repeat can both be changed; No date clears the date and the time
 * together (a repeating task needs its date, so it has none). The time is
 * saved on Enter or as focus leaves it.
 *
 * Under them a line for each of Repeats, Ready and When overdue, which
 * opens it in the picker's place, with Back to come back to the date.
 */
export function DueBody(props: DueBodyProps) {
  const [view, setView] = useState<View>("due");
  // The view the person came back from: its line takes focus again.
  const [from, setFrom] = useState<View>("due");
  const go = (to: View) => {
    setFrom(view);
    setView(to);
  };
  const back = () => go("due");
  if (view === "repeats") {
    return (
      <SubView title="Repeats" layout={props.layout} onBack={back}>
        {(labelId) => (
          <RepeatEditor
            task={props.task}
            me={props.me}
            onSave={props.save}
            layout={props.layout}
            labelId={labelId}
            onClose={back}
          />
        )}
      </SubView>
    );
  }
  if (view === "ready") {
    return (
      <SubView title="Ready" layout={props.layout} onBack={back}>
        {() => <ReadyHere {...props} onDone={back} />}
      </SubView>
    );
  }
  if (view === "overdue") {
    return (
      <SubView title="When overdue" layout={props.layout} onBack={back}>
        {() => <OverdueHere {...props} onDone={back} />}
      </SubView>
    );
  }
  return <DueMain {...props} onOpen={go} from={from} />;
}

/** One of the picker's views past the date: Back, its title, and what it holds, labelled by the title. */
function SubView({
  title,
  layout,
  onBack,
  children,
}: {
  title: string;
  layout: FieldLayout;
  onBack(): void;
  children(labelId: string): ReactNode;
}) {
  const id = useId();
  const content = useRef<HTMLDivElement>(null);
  // Focus goes into what it holds, unless that has put it somewhere
  // there already (a list, a calendar's day).
  useEffect(() => {
    const el = content.current;
    if (el === null || el.contains(document.activeElement)) return;
    el.querySelector<HTMLElement>(FOCUSABLE)?.focus();
  }, []);
  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center gap-2">
        <Button variant="ghost" size={layout} onClick={onBack} className="-ml-1 px-2">
          <ArrowLeft aria-hidden="true" size={layout === "phone" ? 18 : 15} />
          Back
        </Button>
        <h3 id={id} className="font-semibold">
          {title}
        </h3>
      </div>
      <div ref={content} className="contents">
        {children(id)}
      </div>
    </div>
  );
}

const FOCUSABLE =
  "input:not([disabled]), select:not([disabled]), textarea:not([disabled]), button:not([disabled]), [tabindex='0']";

function DueMain({
  task,
  today,
  layout,
  due: { send, error },
  ready: { error: readyError },
  overdue: { error: overdueError },
  onOpen,
  from,
}: DueBodyProps & { onOpen(view: View): void; from: View }) {
  const id = useId();
  const phone = layout === "phone";
  const repeating = task.rrule !== null;
  const [time, setTime] = useState(task.due_time ?? "");
  // The time shown follows the task's until it is changed here.
  const [timeOf, setTimeOf] = useState(task.due_time);
  if (timeOf !== task.due_time) {
    setTimeOf(task.due_time);
    setTime(task.due_time ?? "");
  }
  const commitTime = () => {
    const next = time === "" ? null : time;
    if (task.due_date !== null && next !== task.due_time) send({ due_time: next });
  };
  const choose = (date: DateString) => {
    if (date !== task.due_date) send({ due_date: date });
  };
  const repeat = repeatShown(task);
  const ready = readyShown(task, today);
  const errorId = `${id}-error`;
  return (
    <div className="flex flex-col gap-3">
      <Refusal id={errorId} message={error} />
      <Refusal message={readyError} />
      <Refusal message={overdueError} />
      {/* Three across, each its words over its date, so that they fit one line. */}
      <div role="group" aria-label="Quick dates" className="grid grid-cols-3 gap-1.5">
        {quickDates(today).map((q) => (
          <Button
            key={q.label}
            variant="plain"
            size={layout}
            aria-pressed={task.due_date === q.date}
            onClick={() => choose(q.date)}
            className={cn(
              "h-auto flex-col items-start gap-0 px-2.5 py-1 text-left leading-snug",
              "aria-pressed:border-inverse",
            )}
          >
            <span className="flex items-center gap-1">
              {/* The task's date now: marked by more than its border's colour. */}
              {task.due_date === q.date ? (
                <Check aria-hidden="true" size={13} className="shrink-0" />
              ) : null}
              {q.label}
            </span>{" "}
            <span className="text-small text-muted">{formatDate(q.date, today)}</span>
          </Button>
        ))}
        {!repeating && task.due_date !== null ? (
          <Button
            variant="plain"
            size={layout}
            onClick={() => send({ due_date: null, due_time: null })}
            className={cn(!phone && "px-2.5 py-1")}
          >
            No date
          </Button>
        ) : null}
      </div>
      <Calendar
        label="Due date"
        chosen={task.due_date}
        today={today}
        onChoose={choose}
        layout={layout}
        focusDay={from === "due"}
      />
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <label htmlFor={`${id}-time`} className="text-muted">
          Due time
        </label>
        <input
          id={`${id}-time`}
          type="time"
          value={time}
          disabled={task.due_date === null}
          aria-describedby={task.due_date === null ? `${id}-note` : undefined}
          onChange={(e) => setTime(e.target.value)}
          onBlur={commitTime}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return;
            e.preventDefault();
            commitTime();
          }}
          className={cn(controlClass, phone && "min-h-11")}
        />
        {task.due_date === null && (
          <p id={`${id}-note`} className="w-full text-small text-muted">
            {TIME_NEEDS_DATE}
          </p>
        )}
      </div>
      <div className={cn("flex flex-col border-t border-line pt-1", !phone && "-mx-1")}>
        <Line
          focus={from === "repeats"}
          icon={Repeat}
          label="Repeats"
          value={repeat.value}
          aside={repeat.aside}
          layout={layout}
          onClick={() => onOpen("repeats")}
        />
        <Line
          focus={from === "ready"}
          icon={Hourglass}
          label="Ready"
          value={ready.value}
          aside={ready.aside}
          layout={layout}
          onClick={() => onOpen("ready")}
        />
        <Line
          focus={from === "overdue"}
          icon={History}
          label="When overdue"
          value={overdueWords(task.overdue_mode)}
          layout={layout}
          onClick={() => onOpen("overdue")}
        />
      </div>
    </div>
  );
}

/** A line of the Due picker that opens another of its views: named "<label>: <value>, change", as a row's value is. */
function Line({
  focus,
  icon: Icon,
  label,
  value,
  aside,
  layout,
  onClick,
}: {
  /** Focus goes to it as it is shown: the person came back from what it opens. */
  focus: boolean;
  icon: LucideIcon;
  label: string;
  value: string;
  aside?: string;
  layout: FieldLayout;
  onClick(): void;
}) {
  const phone = layout === "phone";
  const ref = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (focus) ref.current?.focus();
  }, [focus]);
  // The panel's rows' columns (rowGrid), so that the lines read as the
  // rows they stand for; the chevron says each opens more.
  return (
    <button
      ref={ref}
      type="button"
      aria-label={`${label}: ${value}${aside ? `, ${aside}` : ""}, change`}
      onClick={onClick}
      className={cn(
        rowGrid[layout],
        "w-full rounded-md text-left mouse-hover:bg-chip",
        phone ? "min-h-12 py-2" : "px-1 py-1.5",
      )}
    >
      <RowIcon icon={Icon} layout={layout} />
      <span className="whitespace-nowrap text-muted">{label}</span>{" "}
      <span className="flex min-w-0 items-baseline gap-2">
        <span className="min-w-0 flex-1">
          <ValueWords value={value} aside={aside} layout={layout} />
        </span>
        <LineMark className="w-4 text-muted">
          <ChevronRight size={16} />
        </LineMark>
      </span>
    </button>
  );
}

function ReadyHere({
  task,
  today,
  layout,
  ready: { error, send },
  onDone,
}: DueBodyProps & { onDone(): void }) {
  return (
    <ReadyBody
      task={task}
      today={today}
      layout={layout}
      error={error}
      send={send}
      onDone={onDone}
    />
  );
}

function OverdueHere({
  task,
  layout,
  overdue: { error, send },
  onDone,
}: DueBodyProps & { onDone(): void }) {
  return (
    <>
      <Refusal message={error} />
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
        onChoose={(mode) => {
          if (mode !== task.overdue_mode) send({ overdue_mode: mode });
          onDone();
        }}
      />
    </>
  );
}

export type ReadyBodyProps = {
  task: Task;
  today: DateString;
  layout: FieldLayout;
  /** Sends a change of the ready date or lead, the screen showing it at once. */
  send(patch: TaskPatch): void;
  error: string | undefined;
  /** A day was chosen, or the lead saved or cleared: the picker's work is done. */
  onDone(): void;
};

/**
 * When the task becomes ready, as the Ready picker and the Due picker's
 * Ready line change it. A one-off task has a ready date: a calendar, a day
 * chosen saved at once, and Clear for one it has. A repeating task has a
 * number of days before each due date instead (the server refuses a ready
 * date on one): a number from 0 to 3,660, anything else refused unsent,
 * saved by Save or Enter, and Clear.
 */
export function ReadyBody({ task, today, layout, send, error, onDone }: ReadyBodyProps) {
  const id = useId();
  const repeating = task.rrule !== null;
  const current = repeating ? task.ready_lead_days : task.ready_date;
  const [lead, setLead] = useState(task.ready_lead_days?.toString() ?? "");
  const [problem, setProblem] = useState<string>();
  const message = problem ?? error;
  const errorId = `${id}-error`;
  const clear = () => {
    send(repeating ? { ready_lead_days: null } : { ready_date: null });
    onDone();
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const typed = lead.trim();
    if (typed === "") return clear();
    const days = /^[0-9]{1,4}$/.test(typed) ? Number(typed) : Number.NaN;
    if (!(days >= 0 && days <= MAX_LEAD_DAYS)) return setProblem(BAD_LEAD);
    if (days !== task.ready_lead_days) send({ ready_lead_days: days });
    onDone();
  };

  const clearButton =
    current !== null ? (
      <Button variant="ghost" size={layout} onClick={clear}>
        Clear
      </Button>
    ) : null;

  if (!repeating) {
    return (
      <div className="flex flex-col gap-3">
        <Refusal id={errorId} message={message} />
        <Calendar
          label="Ready date"
          chosen={task.ready_date}
          today={today}
          layout={layout}
          focusDay
          onChoose={(date) => {
            if (date !== task.ready_date) send({ ready_date: date });
            onDone();
          }}
        />
        {clearButton && <div className="flex justify-end">{clearButton}</div>}
      </div>
    );
  }
  return (
    <form noValidate onSubmit={submit} className="flex flex-col items-start gap-3">
      <Refusal id={errorId} message={message} />
      <div className="flex flex-wrap items-center gap-2">
        <label htmlFor={`${id}-lead`} className="text-muted">
          Days before due
        </label>
        <input
          id={`${id}-lead`}
          type="number"
          inputMode="numeric"
          min={0}
          max={MAX_LEAD_DAYS}
          step={1}
          value={lead}
          aria-invalid={message ? true : undefined}
          aria-describedby={message ? errorId : undefined}
          onChange={(e) => {
            setLead(e.target.value);
            setProblem(undefined);
          }}
          className={cn(controlClass, "w-24", layout === "phone" && "min-h-11")}
        />
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="plain" type="submit" size={layout}>
          Save
        </Button>
        {clearButton}
      </div>
    </form>
  );
}
