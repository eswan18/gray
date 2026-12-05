import { Repeat } from "lucide-react";
import { useCallback, useLayoutEffect, type CSSProperties } from "react";
import { Link, useLocation } from "react-router";

import type { DateString, Task } from "@/api/types.gen";
import { focusRow, takeRowFocus } from "@/features/keyboard/selection";
import { taskLink } from "@/features/task/task-entry";
import { dueLabel } from "@/lib/dates";
import type { Layout } from "@/lib/use-layout";
import { RowSwipe } from "@/slots/phone";
import { MoreButton, useRowMenu } from "@/slots/row-menu";
import { cn } from "@/ui/cn";
import { OverdueWords, overdueDate } from "@/ui/overdue";
import { PriorityBadge } from "@/ui/priority-badge";
import { RoundCheck } from "@/ui/round-check";

export interface TaskRowProps {
  task: Task;
  /** The account's date (Home.today or User.today), never the browser's. */
  today: DateString;
  layout: Layout;
  /** The keyboard's selection (Task 16): the chip background. */
  selected?: boolean;
  /** Completed on screen before the server answers (Task 10). */
  completing?: boolean;
  /** A repeating task's new date, shown for a moment after completion (Task 10). */
  advanced?: boolean;
  /** In a list under its date already (an open Coming up day): the row says only its time, or nothing. */
  withinDay?: boolean;
  /**
   * What the row shows beside its title: the task's project, or, on a
   * project's screen, where every row shares it, its labels (phase 2
   * design 6.5). The project when left out.
   */
  meta?: "project" | "labels";
  onComplete(task: Task): void;
  /**
   * The row's place in a virtualised list (features/search/results.tsx),
   * which mounts only the rows near the screen: its 0-based index in the
   * whole list and the list's size (-1 while more may come), which
   * assistive technology reads as "3 of 120"; where it is drawn; and the
   * ref that measures it. A list that renders every row leaves it out.
   */
  virtual?: {
    index: number;
    setSize: number;
    style: CSSProperties;
    ref: (el: HTMLLIElement | null) => void;
  };
}

/**
 * One task in a list (the plan's row anatomy). On desktop one line: the
 * round checkbox, the title (one line, cut with an ellipsis), the repeat
 * mark, the priority badge, the project and the due date or time in a
 * 124 px column (DUE_COLUMN). On a phone two lines beside a 44 px
 * checkbox: the title over the project, priority and repeat, the due date
 * or time beside them. The title is the link to the
 * task, by its whole id (design 6), and its click area is stretched over
 * the whole line, so a row is opened from anywhere but its checkbox. The
 * link tells the task where it was opened from (task-entry.ts), which a
 * phone shows behind the task's sheet; beside another task's panel, it
 * opens its task in that one's place in history (taskLink).
 *
 * Its menu of quick actions (web design 6, "Quick actions"; slots/row-menu)
 * opens, on desktop, from the ⋮ at its end (shown while the row is
 * hovered or holds focus, always taking its room), from a right-click
 * anywhere on it, and from the keyboard's "."; on a phone, from a finger
 * held on it. While the menu, or what it opened, is open, the row shows
 * current, as the keyboard's selection does.
 *
 * Every string of the task's is a React text child: nothing here can
 * become HTML (design 9). Titles and project names take their own
 * direction (dir="auto"), so a right-to-left one reads and is cut
 * correctly without moving the columns.
 */
export function TaskRow({
  task,
  today,
  layout,
  selected,
  completing,
  advanced,
  onComplete,
  virtual,
  withinDay = false,
  meta = "project",
}: TaskRowProps) {
  const phone = layout === "phone";
  const location = useLocation();
  const done = Boolean(completing) || task.completed_at !== null;
  // The keyboard's j or k moved here: the row takes focus as it shows
  // selected, mounted already or mounted for it (selection.ts).
  useLayoutEffect(() => {
    if (selected && takeRowFocus(task.id)) focusRow(task.id);
  }, [selected, task.id]);
  const menu = useRowMenu(task, today, layout);
  const measure = virtual?.ref;
  const { rowRef } = menu;
  const liRef = useCallback(
    (el: HTMLLIElement | null) => {
      rowRef(el);
      measure?.(el);
    },
    [rowRef, measure],
  );
  const opens = taskLink(location, task.id);
  const title = (
    <Link
      to={opens.to}
      state={opens.state}
      replace={opens.replace}
      dir="auto"
      // The keyboard's selection, said where focus lands as j and k move it.
      aria-current={selected ? "true" : undefined}
      className={cn(
        "min-w-0 truncate text-left hover:underline",
        // The link's click area covers the line; the checkbox sits above it.
        "after:absolute after:inset-0 after:content-['']",
        phone ? "block" : "flex-1",
        done && "text-muted line-through",
      )}
    >
      {task.title}
    </Link>
  );
  const check = (
    <span className="relative z-[1] flex shrink-0">
      <RoundCheck
        size={phone ? "phone-row" : "row"}
        checked={done}
        // Completed, or being completed: a press would ask the server to
        // complete it again. Undo, or the panel's Reopen, takes it back.
        readOnly={done}
        label={`Complete “${task.title}”`}
        onChange={() => onComplete(task)}
      />
    </span>
  );

  return (
    <li
      id={"row-" + task.id}
      ref={liRef}
      data-index={virtual?.index}
      aria-posinset={virtual ? virtual.index + 1 : undefined}
      aria-setsize={virtual?.setSize}
      style={virtual?.style}
      onContextMenu={menu.onContextMenu}
      className={cn(
        "group/row border-t border-line transition-colors duration-300",
        (selected || advanced || menu.open) && "bg-chip",
      )}
    >
      <RowSwipe layout={layout} onComplete={() => onComplete(task)} onLongPress={menu.onLongPress}>
        <div
          data-row-line=""
          className={cn(
            "relative flex items-center",
            phone ? "min-h-[52px] gap-1" : "min-h-[38px] gap-3",
          )}
        >
          {check}
          {phone ? (
            <div className="flex min-w-0 flex-1 flex-col py-1.5">
              {title}
              <PhoneMeta task={task} meta={meta} />
            </div>
          ) : (
            <>
              {title}
              {task.is_recurring ? (
                <Repeat role="img" aria-label="Repeats" size={13} className="shrink-0 text-muted" />
              ) : null}
              <PriorityBadge priority={task.priority} />
              {meta === "labels" ? (
                <span className="max-w-[160px] shrink-0 truncate text-meta text-muted">
                  <LabelsWords labels={task.labels} />
                </span>
              ) : (
                <span dir="auto" className="max-w-[160px] shrink-0 truncate text-meta text-muted">
                  {task.project_name}
                </span>
              )}
            </>
          )}
          <Due
            task={task}
            today={today}
            withinDay={withinDay}
            className={phone ? "pl-2" : DUE_COLUMN}
          />
          {menu.more ? <MoreButton {...menu.more} /> : null}
        </div>
      </RowSwipe>
    </li>
  );
}

/**
 * A task's labels in a row, in the order the server gives them: the first
 * and how many more ("#finance +1"), nothing for none. The name in a
 * <bdi>, so that a right-to-left one does not carry the count with it.
 */
function LabelsWords({ labels }: { labels: readonly string[] }) {
  if (labels.length === 0) return null;
  return (
    <>
      <bdi>#{labels[0]}</bdi>
      {labels.length > 1 ? ` +${labels.length - 1}` : null}
    </>
  );
}

/**
 * The phone's second line, its parts joined by " · ": the project (or, in
 * the labels variant, the labels), then P1 to P3, then "repeats".
 */
function PhoneMeta({ task, meta }: { task: Task; meta: "project" | "labels" }) {
  const rest = [
    task.priority >= 1 && task.priority <= 3 ? `P${task.priority}` : null,
    task.is_recurring ? "repeats" : null,
  ].filter((p): p is string => p !== null);
  if (meta === "labels") {
    return (
      <span className="truncate text-left text-meta text-muted">
        <LabelsWords labels={task.labels} />
        {task.labels.length > 0 && rest.length > 0 ? " · " : null}
        {rest.join(" · ")}
      </span>
    );
  }
  const parts = [task.project_name, ...rest].filter((p) => p !== "");
  return (
    <span dir="auto" className="truncate text-left text-meta text-muted">
      {parts.join(" · ")}
    </span>
  );
}

/**
 * The desktop's due column, as wide as the widest text dueLabel gives: an
 * earlier day's date of another year with its time, overdue and so bold,
 * "10 May 2025, 23:59", 123.5 px in the app's Inter at 12.5 px (this
 * year's widest, "Wed 13 May, 23:59", is 118.5), so that every row's
 * project ends at one edge. On a phone the cell takes what it needs from
 * the title, which is cut.
 */
const DUE_COLUMN = "w-[124px]";

/**
 * The due cell, right-aligned in tabular figures: dueLabel's text in a
 * <time>, overdue as ui/overdue.tsx draws one (warn and bold, with a hidden
 * "Overdue, " before it) so
 * the meaning does not rest on colour; empty, but keeping its width on
 * desktop, when the task has no date.
 */
function Due({
  task,
  today,
  withinDay,
  className,
}: {
  task: Task;
  today: DateString;
  withinDay: boolean;
  className: string;
}) {
  const label = dueLabel(task, today, { withinDay });
  if (label === "" || task.display_due_date === null) {
    return <span className={cn("shrink-0", className)} />;
  }
  const overdue = task.is_overdue;
  return (
    <time
      dateTime={task.display_due_date}
      className={cn(
        "shrink-0 text-right text-meta whitespace-nowrap tabular-nums",
        overdue ? overdueDate : "text-muted",
        className,
      )}
    >
      {overdue ? <OverdueWords /> : null}
      {label}
    </time>
  );
}
