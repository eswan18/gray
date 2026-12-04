import { Check } from "lucide-react";
import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent } from "react";

import { isApiError, messages } from "@/api/errors";
import type { Task, TaskPatch, User } from "@/api/types.gen";
import {
  carryNote,
  carryReady,
  describe,
  EVERY_LAST_DAY_LABEL,
  fromRule,
  MAX_INTERVAL,
  modeWords,
  MONTH_END_LABEL,
  overdueWords,
  REPEAT_MODES,
  repeatPatch,
  repeatText,
  skipWarning,
  toRule,
  weekdayOf,
  WEEKDAYS,
  type Preset,
  type Weekday,
} from "@/lib/repeat";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { VisuallyHidden } from "@/ui/visually-hidden";

export type FieldLayout = "desktop" | "phone";

export type RepeatFieldProps = {
  task: Task;
  me: User;
  /**
   * Sends the patch: the task panel's useTaskEdit(task).mutateAsync (web
   * plan, Task 11). It resolves once the server has taken the change and
   * rejects with the ApiError when it refuses, whose field messages the
   * editor shows beside the controls they name.
   */
  onSave(patch: TaskPatch): Promise<unknown>;
  layout?: FieldLayout;
};

/** What the preset select can hold: a preset's kind, or the task's own rule kept as it is. */
type Choice = Preset["kind"] | "custom";
type Unit = "day" | "week" | "month";

const CHOICES: readonly { value: Exclude<Choice, "custom">; label: string }[] = [
  { value: "none", label: "Doesn't repeat" },
  { value: "daily", label: "Every day" },
  { value: "weekdays", label: "Every weekday" },
  { value: "weekly", label: "Every week" },
  { value: "weekly-on", label: "Every week on…" },
  { value: "monthly", label: "Every month" },
  { value: "month-end", label: MONTH_END_LABEL },
  { value: "yearly", label: "Every year" },
  { value: "every", label: "Every…" },
];

const DAY_NAMES: Record<Weekday, readonly [short: string, long: string]> = {
  MO: ["Mon", "Monday"],
  TU: ["Tue", "Tuesday"],
  WE: ["Wed", "Wednesday"],
  TH: ["Thu", "Thursday"],
  FR: ["Fri", "Friday"],
  SA: ["Sat", "Saturday"],
  SU: ["Sun", "Sunday"],
};

const UNITS: readonly { value: Unit; label: string }[] = [
  { value: "day", label: "days" },
  { value: "week", label: "weeks" },
  { value: "month", label: "months" },
];

export const UNDATED_NOTE = "A repeating task needs a due date: set one first.";
export const CUSTOM_NOTE = "Set elsewhere; choose a preset to replace it.";
const DAYS_ERROR = "Choose at least one day.";
const INTERVAL_ERROR = `Enter a whole number from 2 to ${MAX_INTERVAL.toLocaleString("en-US")}.`;

/**
 * The editor's state: what is chosen, and what each preset's own controls
 * hold. lastDay is "Every…"'s "On the last day of the month", which counts
 * only with months.
 */
type Draft = {
  choice: Choice;
  days: Weekday[];
  n: string;
  unit: Unit;
  lastDay: boolean;
  mode: string;
};

function draftOf(task: Task, me: User): Draft {
  const current = fromRule(task.rrule);
  const dueDay = weekdayOf(task.due_date);
  return {
    choice: current.kind,
    // Every week on… starts from the due date's weekday.
    days: current.kind === "weekly-on" ? [...current.days] : dueDay ? [dueDay] : [],
    n: current.kind === "every" ? String(current.n) : "2",
    unit: current.kind === "every" ? current.unit : "week",
    lastDay: current.kind === "every" && current.lastDay === true,
    mode: task.repeat_mode ?? me.new_task_repeat_mode,
  };
}

/** The rule draft sends, or why it cannot be sent yet. */
type Built = { rule: string | null; daysError?: string; intervalError?: string };

function build(draft: Draft, task: Task): Built {
  switch (draft.choice) {
    case "custom":
      return { rule: task.rrule };
    case "weekly-on":
      if (draft.days.length === 0) return { rule: null, daysError: DAYS_ERROR };
      return { rule: toRule({ kind: "weekly-on", days: draft.days }) };
    case "every": {
      const n = /^[0-9]{1,4}$/.test(draft.n) ? Number(draft.n) : Number.NaN;
      if (!(n >= 2 && n <= MAX_INTERVAL)) return { rule: null, intervalError: INTERVAL_ERROR };
      const lastDay = draft.unit === "month" && draft.lastDay;
      return { rule: toRule({ kind: "every", n, unit: draft.unit, lastDay }) };
    }
    case "none":
    case "daily":
    case "weekdays":
    case "weekly":
    case "monthly":
    case "month-end":
    case "yearly":
      return { rule: toRule({ kind: draft.choice }) };
  }
}

/** Messages from the server's refusal, by the control they belong beside. */
type ServerErrors = { rrule?: string; mode?: string; other?: string };

function serverErrors(err: unknown): ServerErrors {
  if (!isApiError(err)) return { other: messages.server };
  const { rrule, repeat_mode: mode, ...rest } = err.fields;
  const others = Object.values(rest).flat();
  const errors: ServerErrors = {
    rrule: rrule?.join(" "),
    mode: mode?.join(" "),
    other: others.length > 0 ? others.join(" ") : undefined,
  };
  if (!errors.rrule && !errors.mode && !errors.other) errors.other = err.message;
  return errors;
}

const rowClass: Record<FieldLayout, string> = {
  desktop: "grid grid-cols-[96px_minmax(0,1fr)] items-baseline gap-x-3",
  phone: "flex min-h-12 items-center gap-3 border-b border-line py-2",
};
const labelClass: Record<FieldLayout, string> = {
  desktop: "text-muted",
  phone: "w-24 shrink-0 text-muted",
};
const control = cn(
  "rounded-md border border-control bg-raised px-2 py-1 text-fg",
  "disabled:cursor-not-allowed disabled:opacity-60 aria-[invalid=true]:border-warn",
);

/**
 * The Repeats row of the task panel (web design 6, "Edit"): the task's
 * repeat in words with its mode, and a button that opens the editor. The
 * editor offers the presets, every N months on the last day of the month
 * among them, and the repeat mode; warns, as the CLI does, when a monthly
 * or yearly repeat will skip months or years without the due date's day,
 * naming the first, and points to the choice that avoids it; says, before
 * saving, what becomes of the task's ready date or lead, which it carries
 * over as gray edit does (carryReady); shows a rule set elsewhere as it is,
 * and keeps it unless a preset is chosen; and sends only what changes
 * (repeatPatch). Escape or Cancel closes it unsent, and focus goes back to
 * the value.
 */
export function RepeatField({ task, me, onSave, layout = "desktop" }: RepeatFieldProps) {
  const id = useId();
  const labelId = `${id}-label`;
  const [editing, setEditing] = useState(false);
  const valueRef = useRef<HTMLButtonElement>(null);
  const returnFocus = useRef(false);

  useEffect(() => {
    if (!editing && returnFocus.current) {
      returnFocus.current = false;
      valueRef.current?.focus();
    }
  }, [editing]);

  const close = () => {
    returnFocus.current = true;
    setEditing(false);
  };

  const text = repeatText(task);
  return (
    <div className={cn(rowClass[layout], editing && "items-start")}>
      <span id={labelId} className={labelClass[layout]}>
        Repeats
      </span>
      {editing ? (
        <RepeatEditor
          task={task}
          me={me}
          onSave={onSave}
          layout={layout}
          labelId={labelId}
          onClose={close}
        />
      ) : (
        <button
          ref={valueRef}
          type="button"
          aria-label={`Repeats: ${text}, change`}
          onClick={() => setEditing(true)}
          className={cn(
            "min-w-0 rounded-sm text-left text-fg [overflow-wrap:anywhere] hover:underline",
            layout === "phone" && "min-h-11",
          )}
        >
          {text}
        </button>
      )}
    </div>
  );
}

type EditorProps = Required<RepeatFieldProps> & { labelId: string; onClose(): void };

function RepeatEditor({ task, me, onSave, layout, labelId, onClose }: EditorProps) {
  const id = useId();
  const ids = {
    preset: `${id}-preset`,
    custom: `${id}-custom`,
    days: `${id}-days`,
    daysError: `${id}-days-error`,
    interval: `${id}-interval`,
    intervalError: `${id}-interval-error`,
    unit: `${id}-unit`,
    lastDay: `${id}-last-day`,
    mode: `${id}-mode`,
    modeError: `${id}-mode-error`,
    ruleError: `${id}-rule-error`,
    warning: `${id}-warning`,
    notes: `${id}-notes`,
    undated: `${id}-undated`,
    other: `${id}-other`,
  };
  const [draft, setDraft] = useState(() => draftOf(task, me));
  const [tried, setTried] = useState(false);
  const [saving, setSaving] = useState(false);
  const [refused, setRefused] = useState<ServerErrors>({});
  const presetRef = useRef<HTMLSelectElement>(null);
  const firstDayRef = useRef<HTMLButtonElement>(null);
  const intervalRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    presetRef.current?.focus();
  }, []);

  const change = (next: Partial<Draft>) => {
    setDraft((d) => ({ ...d, ...next }));
    setRefused({});
  };

  const built = build(draft, task);
  const repeats = draft.choice !== "none";
  const undated = repeats && task.due_date === null;
  const daysError = tried ? built.daysError : undefined;
  const intervalError = tried ? built.intervalError : undefined;
  // The CLI's warning, for a rule chosen here: a rule kept as it is was
  // not, and its words, shown with it, already say what it skips. The
  // warning points to the editor's choices, which a kept rule is not.
  const warning =
    draft.choice !== "custom" && built.rule !== null ? skipWarning(built.rule, task.due_date) : "";
  const notes: string[] = [];
  // What becomes of the ready date or lead: it depends only on whether the
  // task is to repeat, so it is said while a preset's controls are still
  // being filled in.
  const carry = carryReady(task, repeats);
  if (carry !== null) notes.push(carryNote(carry));
  if (task.rrule !== null && !repeats) {
    if (task.overdue_mode === "bump_next") {
      notes.push(
        `When overdue becomes “${overdueWords("stay")}”: only a repeating task can move to its next occurrence.`,
      );
    }
  }
  const customWords = task.rrule === null ? null : describe(task.rrule, task.due_date);
  const modes: string[] = (REPEAT_MODES as readonly string[]).includes(draft.mode)
    ? [...REPEAT_MODES]
    : [...REPEAT_MODES, draft.mode];

  const describedBy = (...parts: (string | false | undefined)[]) =>
    parts.filter(Boolean).join(" ") || undefined;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (saving || undated) return;
    setTried(true);
    if (built.daysError) {
      firstDayRef.current?.focus();
      return;
    }
    if (built.intervalError) {
      intervalRef.current?.focus();
      return;
    }
    const patch = repeatPatch(task, built.rule, draft.mode);
    if (patch === null) {
      onClose();
      return;
    }
    setSaving(true);
    setRefused({});
    try {
      await onSave(patch);
    } catch (err) {
      setSaving(false);
      setRefused(serverErrors(err));
      return;
    }
    setSaving(false);
    onClose();
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== "Escape") return;
    // The edit's own Escape: the panel's must not close it as well. While
    // a save is out the editor stays, so that a refusal is seen beside it.
    e.preventDefault();
    e.stopPropagation();
    if (!saving) onClose();
  };

  const phone = layout === "phone";
  return (
    // Escape cancels from any of the form's controls (web plan, Task 11's
    // field rows). The listener only hears keys bubbling from those real
    // controls; the form itself takes no focus and does nothing else.
    // eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
    <form
      aria-labelledby={labelId}
      noValidate
      onSubmit={(e) => void submit(e)}
      onKeyDown={onKeyDown}
      className="flex min-w-0 flex-col items-start gap-2.5"
    >
      <select
        ref={presetRef}
        id={ids.preset}
        aria-labelledby={labelId}
        aria-invalid={refused.rrule ? true : undefined}
        aria-describedby={describedBy(
          draft.choice === "custom" && ids.custom,
          refused.rrule && ids.ruleError,
          warning && ids.warning,
          notes.length > 0 && ids.notes,
          undated && ids.undated,
          refused.other && ids.other,
        )}
        value={draft.choice}
        onChange={(e) => change({ choice: e.target.value as Choice })}
        className={cn(control, phone && "min-h-11")}
      >
        {task.rrule !== null && fromRule(task.rrule).kind === "custom" && (
          <option value="custom">Keep the current rule</option>
        )}
        {CHOICES.map((c) => (
          <option key={c.value} value={c.value}>
            {c.label}
          </option>
        ))}
      </select>
      {refused.rrule && (
        <p id={ids.ruleError} role="alert" className="text-small text-warn">
          {refused.rrule}
        </p>
      )}

      {draft.choice === "custom" && task.rrule !== null && (
        <div id={ids.custom} className="flex min-w-0 flex-col gap-0.5">
          {customWords !== null && (
            <p className="text-fg">{customWords[0].toUpperCase() + customWords.slice(1)}</p>
          )}
          <p className="font-mono text-sql text-muted [overflow-wrap:anywhere]">{task.rrule}</p>
          <p className="text-small text-muted">{CUSTOM_NOTE}</p>
        </div>
      )}

      {draft.choice === "weekly-on" && (
        <fieldset
          id={ids.days}
          aria-describedby={daysError ? ids.daysError : undefined}
          className="flex min-w-0 flex-col gap-1.5"
        >
          <legend className="mb-1.5 text-muted">Days</legend>
          <div className="flex flex-wrap gap-1.5">
            {WEEKDAYS.map((day, i) => {
              const pressed = draft.days.includes(day);
              return (
                <button
                  key={day}
                  ref={i === 0 ? firstDayRef : undefined}
                  type="button"
                  aria-pressed={pressed}
                  aria-label={DAY_NAMES[day][1]}
                  onClick={() =>
                    change({
                      days: pressed ? draft.days.filter((d) => d !== day) : [...draft.days, day],
                    })
                  }
                  className={cn(
                    "inline-flex items-center justify-center gap-1 rounded-md border px-2 py-1",
                    pressed
                      ? "border-inverse bg-inverse text-on-inverse"
                      : "border-control bg-raised text-fg",
                    phone && "min-h-11 min-w-11",
                  )}
                >
                  {pressed && <Check aria-hidden="true" className="size-3" strokeWidth={3} />}
                  {DAY_NAMES[day][0]}
                </button>
              );
            })}
          </div>
          {daysError && (
            <p id={ids.daysError} role="alert" className="text-small text-warn">
              {daysError}
            </p>
          )}
        </fieldset>
      )}

      {draft.choice === "every" && (
        <div className="flex flex-col gap-1">
          <div className="flex items-center gap-2">
            <label htmlFor={ids.interval}>Every</label>
            <input
              ref={intervalRef}
              id={ids.interval}
              type="number"
              inputMode="numeric"
              min={2}
              max={MAX_INTERVAL}
              step={1}
              required
              value={draft.n}
              aria-invalid={intervalError ? true : undefined}
              aria-describedby={intervalError ? ids.intervalError : undefined}
              onChange={(e) => change({ n: e.target.value })}
              className={cn(control, "w-20", phone && "min-h-11")}
            />
            <VisuallyHidden asChild>
              <label htmlFor={ids.unit}>Unit</label>
            </VisuallyHidden>
            <select
              id={ids.unit}
              value={draft.unit}
              onChange={(e) => change({ unit: e.target.value as Unit })}
              className={cn(control, phone && "min-h-11")}
            >
              {UNITS.map((u) => (
                <option key={u.value} value={u.value}>
                  {u.label}
                </option>
              ))}
            </select>
          </div>
          {draft.unit === "month" && (
            <label
              htmlFor={ids.lastDay}
              className={cn("flex items-center gap-2", phone && "min-h-11")}
            >
              <input
                id={ids.lastDay}
                type="checkbox"
                checked={draft.lastDay}
                onChange={(e) => change({ lastDay: e.target.checked })}
                className={cn("accent-fg", phone && "size-5")}
              />
              {EVERY_LAST_DAY_LABEL}
            </label>
          )}
          {intervalError && (
            <p id={ids.intervalError} role="alert" className="text-small text-warn">
              {intervalError}
            </p>
          )}
        </div>
      )}

      {repeats && (
        <div className="flex flex-col gap-1">
          <div className="flex items-center gap-2">
            <label htmlFor={ids.mode} className="text-muted">
              Next date
            </label>
            <select
              id={ids.mode}
              value={draft.mode}
              aria-invalid={refused.mode ? true : undefined}
              aria-describedby={refused.mode ? ids.modeError : undefined}
              onChange={(e) => change({ mode: e.target.value })}
              className={cn(control, phone && "min-h-11")}
            >
              {modes.map((m) => {
                const words = modeWords(m);
                return (
                  <option key={m} value={m}>
                    {words[0].toUpperCase() + words.slice(1)}
                  </option>
                );
              })}
            </select>
          </div>
          {refused.mode && (
            <p id={ids.modeError} role="alert" className="text-small text-warn">
              {refused.mode}
            </p>
          )}
        </div>
      )}

      <p id={ids.warning} role="status" className="text-warn empty:hidden">
        {warning}
      </p>
      {notes.length > 0 && (
        <div id={ids.notes} className="flex flex-col gap-0.5 text-small text-muted">
          {notes.map((n) => (
            <p key={n}>{n}</p>
          ))}
        </div>
      )}
      {refused.other && (
        <p id={ids.other} role="alert" className="text-small text-warn">
          {refused.other}
        </p>
      )}

      <div className="flex items-center gap-2">
        <Button
          variant="plain"
          type="submit"
          size={layout}
          disabled={undated || saving}
          aria-describedby={undated ? ids.undated : undefined}
        >
          {saving ? "Saving…" : "Save"}
        </Button>
        <Button variant="ghost" size={layout} onClick={onClose} disabled={saving}>
          Cancel
        </Button>
      </div>
      {undated && (
        <p id={ids.undated} className="text-small text-muted">
          {UNDATED_NOTE}
        </p>
      )}
    </form>
  );
}

/** The When overdue row: what an overdue task does, shown, not edited, in version 1 (web design 6). */
export function OverdueField({
  task,
  layout = "desktop",
}: {
  task: Pick<Task, "overdue_mode">;
  layout?: FieldLayout;
}) {
  return (
    <div className={rowClass[layout]}>
      <span className={labelClass[layout]}>When overdue</span>
      <span className="text-fg">{overdueWords(task.overdue_mode)}</span>
    </div>
  );
}
