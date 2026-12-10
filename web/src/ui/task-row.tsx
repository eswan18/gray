import { Folder, Repeat, Text } from "lucide-react";
import {
  useCallback,
  useId,
  useLayoutEffect,
  useMemo,
  type CSSProperties,
  type ReactNode,
} from "react";
import { Link, useLocation } from "react-router";

import type { DateString, Task } from "@/api/types.gen";
import { useCompletionState } from "@/features/complete/completions";
import { CHECK_MS, COLLAPSE_MS } from "@/features/complete/timing";
import type { CompleteHow } from "@/features/complete/use-complete";
import { focusRow, takeRowFocus } from "@/features/keyboard/selection";
import { taskLink } from "@/features/task/task-entry";
import { dueLabel } from "@/lib/dates";
import { lateText } from "@/lib/due-when";
import { descriptionLine } from "@/lib/description-line";
import { describedInSnapshot } from "@/lib/snapshot";
import type { Layout } from "@/lib/use-layout";
import { RowSwipe } from "@/features/phone/swipe-row";
import { MoreButton, useRowMenu } from "@/features/row-menu/row-menu";
import { cn } from "@/ui/cn";
import { latePill } from "@/ui/overdue";
import { PriorityBadge } from "@/ui/priority-badge";
import { RoundCheck } from "@/ui/round-check";
import { tellRowsWait, useRowsWait } from "@/ui/rows-wait";

export interface TaskRowProps {
  task: Task;
  /** The account's date (Home.today or User.today), never the browser's. */
  today: DateString;
  layout: Layout;
  /** The keyboard's selection (features/keyboard): the chip background. */
  selected?: boolean;
  /** Shown completed before the server's lists say so (useCompletionState): its check and its title's strike come in. */
  completing?: boolean;
  /** A repeating task's new date, shown for a moment after completion (useCompletionState). */
  advanced?: boolean;
  /** In a list under its date already (an open Coming up day): the row says only its time, or nothing. */
  withinDay?: boolean;
  /**
   * What the row shows beside its title: the task's project, or, on a
   * project's screen, where every row shares it, its labels.
   * The project when left out.
   */
  meta?: "project" | "labels";
  /** Its checkbox pressed, or the row swiped (how, "swipe"): features/complete's complete. */
  onComplete(task: Task, how?: CompleteHow): void;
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
 * One task in a list, on its section's sheet, a faint rule above it but
 * the first. On desktop one line: the square checkbox, the title (one
 * line, cut with an ellipsis) with the start of its description under it
 * (TitleColumn, DescriptionLine), then in columns that line up down the
 * list the project with its folder (MetaCell), the repeat mark, the
 * priority's pill and the due cell (DUE_COLUMN); the title and the
 * project share what the line leaves them, the title first, and the
 * description has what is left beside and under the title. On a phone
 * the title, with a mark when the task has a description, across the
 * whole row beside a 44 px checkbox, over a line of the project, with the
 * priority's pill, the repeat mark and the due cell at that line's end
 * (PhoneMeta). The title is the link to the
 * task, by its whole id, and its click area is stretched over
 * the whole line, so a row is opened from anywhere but its checkbox. The
 * link tells the task where it was opened from (task-entry.ts), which a
 * phone shows behind the task's sheet; beside another task's panel, it
 * opens its task in that one's place in history (taskLink).
 *
 * Its menu of quick actions (features/row-menu)
 * opens, on desktop, from the ⋮ at its end (shown while the row is
 * hovered or holds focus, always taking its room), from a right-click
 * anywhere on it, and from the keyboard's "."; on a phone, from a finger
 * held on it. While the menu, or what it opened, is open, the row shows
 * current, as the keyboard's selection does.
 *
 * Checked off (features/complete), its checkbox rings, then checks, the
 * title going muted and struck through over the check's time; then the
 * row, a repeating task's too, fades and collapses to nothing (leaving),
 * after which the screen leaves it out; one put back (gone, then
 * returning) opens out again where it was, and a repeating task's next
 * occurrence, once the lists are read, opens out where they place it,
 * highlighted (advanced). Its times are features/complete/timing.ts's.
 *
 * Every string of the task's is a React text child: nothing here can
 * become HTML. Titles and project names take their own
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
  const shown = useCompletionState();
  const ringSince = shown.ringing.get(task.id);
  const leaving = shown.leaving.has(task.id);
  const returning = shown.returning.has(task.id);
  // Sent and not yet ended: shown open again (an Undo on its way), a press
  // would still ask nothing.
  const busy = shown.busy.has(task.id);
  // The keyboard's j or k moved here: the row takes focus as it shows
  // selected, mounted already or mounted for it (selection.ts).
  useLayoutEffect(() => {
    if (selected && takeRowFocus(task.id)) focusRow(task.id);
  }, [selected, task.id]);
  const menu = useRowMenu(task, today, layout);
  // The list is the snapshot's, not yet read: the row's actions wait.
  const waits = useRowsWait();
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
  // The panel's test of having one: not null, not empty. The snapshot's
  // copy of a task holds none of its words, only whether it has some.
  const described = Boolean(task.description) || (waits && describedInSnapshot(task.id));
  const preview = useMemo(
    () => (phone || !task.description ? "" : descriptionLine(task.description)),
    [phone, task.description],
  );
  const previewId = useId();
  const title = (
    <Link
      to={opens.to}
      state={opens.state}
      replace={opens.replace}
      dir="auto"
      // The keyboard's selection, said where focus lands as j and k move it.
      aria-current={selected ? "true" : undefined}
      // The description's start, said after the title as the link takes
      // focus, and only there (DescriptionLine).
      aria-describedby={preview ? previewId : undefined}
      className={cn(
        "max-w-full min-w-0 truncate text-left font-medium",
        // Under a mouse or the keyboard's focus; a tap leaves none (index.css).
        "mouse-hover:underline focus-visible:underline",
        // The link's click area covers the line; the checkbox sits above it.
        "after:absolute after:inset-0 after:content-['']",
        // As wide as its words, and cut only when the line has no room for
        // them beside the project's least (MetaCell, TitleColumn).
        phone ? "text-[16px]" : "self-start",
        done && "text-muted line-through",
      )}
      // Muted and struck over the check's time, the strike coming in with
      // it while the row is being completed.
      style={{
        transition: `color ${CHECK_MS}ms`,
        animation: completing ? `gray-strike ${CHECK_MS}ms ease-in` : undefined,
      }}
    >
      {task.title}
    </Link>
  );
  const check = (
    <span className="relative z-[1] flex shrink-0">
      <RoundCheck
        size={phone ? "phone-row" : "row"}
        checked={done}
        // While the ring sweeps, a press cancels it (complete).
        ringSince={ringSince}
        // Completed, or being completed: a press would ask the server to
        // complete it again. Undo, or the panel's Reopen, takes it back.
        readOnly={done || busy}
        disabled={waits && !done && !busy}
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
      style={{
        ...virtual?.style,
        // The highlight's fade; the collapse, which the screen's leaving it
        // out then ends; and, put back, the opening out.
        transition: `background-color 300ms, grid-template-rows ${COLLAPSE}, opacity ${COLLAPSE}, border-top-width ${COLLAPSE}`,
        animation: returning ? `gray-row-in ${COLLAPSE}` : undefined,
      }}
      onContextMenu={
        waits && menu.onContextMenu
          ? (e) => {
              if (e.shiftKey) return;
              e.preventDefault();
              tellRowsWait();
            }
          : menu.onContextMenu
      }
      className={cn(
        // A grid of one row, so that it collapses from its own height to
        // nothing (grid-template-rows) without measuring it.
        "group/row grid grid-cols-1 border-line",
        // The first row of its sheet has no rule above it: in a virtual
        // list, the one at index 0, whichever is first in the document.
        virtual ? virtual.index === 0 && "border-t-0!" : "[&:first-child]:border-t-0",
        leaving ? "grid-rows-[0fr] border-t-0 opacity-0" : "grid-rows-[1fr] border-t",
        (selected || advanced || menu.open) && "bg-chip",
      )}
    >
      <div className={cn("min-h-0", (leaving || returning) && "overflow-hidden")}>
        <RowSwipe
          layout={layout}
          onComplete={() => onComplete(task, "swipe")}
          onLongPress={menu.onLongPress}
          disabled={waits}
        >
          <div
            data-row-line=""
            className={cn(
              "relative flex items-center",
              phone ? "min-h-[60px] gap-3 px-4" : "min-h-12 gap-3 py-1.5 pr-2.5 pl-4",
            )}
          >
            {check}
            {phone ? (
              <>
                <div className="flex min-w-0 flex-1 flex-col py-1">
                  <div className="flex min-w-0 items-center">
                    {title}
                    {described ? (
                      <Text
                        role="img"
                        aria-label="Has a description"
                        size={13}
                        className="ml-1.5 shrink-0 text-muted"
                      />
                    ) : null}
                  </div>
                  <PhoneMeta
                    task={task}
                    meta={meta}
                    due={<Due task={task} today={today} withinDay={withinDay} className="" />}
                  />
                </div>
              </>
            ) : (
              <>
                <TitleColumn>
                  {title}
                  {preview ? <DescriptionLine id={previewId} text={preview} /> : null}
                </TitleColumn>
                {meta === "labels" ? (
                  <MetaCell copy={labelsText(task.labels)}>
                    <LabelsWords labels={task.labels} />
                  </MetaCell>
                ) : (
                  <MetaCell copy={task.project_name} dir="auto" icon>
                    {task.project_name}
                  </MetaCell>
                )}
                <span className="flex w-3.5 shrink-0 justify-center">
                  {task.is_recurring ? (
                    <Repeat role="img" aria-label="Repeats" size={13} className="text-muted" />
                  ) : null}
                </span>
                <span className="flex w-[30px] shrink-0 justify-end">
                  <PriorityBadge priority={task.priority} />
                </span>
                <Due task={task} today={today} withinDay={withinDay} className={DUE_COLUMN} />
              </>
            )}
            {menu.more ? <MoreButton {...menu.more} disabled={waits} /> : null}
          </div>
        </RowSwipe>
      </div>
    </li>
  );
}

const COLLAPSE = `${COLLAPSE_MS}ms ease-out`;

/**
 * The desktop's title and, under it, the start of its description: a
 * column that takes the title's width (the description adds none to it),
 * grows only into what MetaCell, which outgrows it by far, leaves, and
 * shrinks with the title, so that the title and the project share the
 * line as before and the description has what is left beside the title
 * as well as under it.
 */
function TitleColumn({ children }: { children: ReactNode }) {
  return <div className="flex min-w-0 flex-[1_1_auto] flex-col items-start">{children}</div>;
}

/**
 * The start of the task's description under the title on a desktop row:
 * descriptionLine's plain text, a React text child, muted and small, cut
 * with an ellipsis at the column's width, which it adds nothing to (w-0,
 * min-w-full), on a 16 px line, so that with the title's it fits the
 * row's 48 px and a row with a description is as tall as one without. It takes its own direction (dir="auto"), and lies under the
 * title's click area. Hidden from assistive technology as text: the
 * title's link reads it as its description (aria-describedby), once, as
 * the row takes focus.
 */
function DescriptionLine({ id, text }: { id: string; text: string }) {
  return (
    <span
      id={id}
      aria-hidden="true"
      data-description-line=""
      dir="auto"
      className="block w-0 min-w-full truncate text-left text-meta leading-4 text-muted"
    >
      {text}
    </span>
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

/** LabelsWords as plain text, for MetaCell's measuring copy. */
function labelsText(labels: readonly string[]): string {
  if (labels.length === 0) return "";
  return `#${labels[0]}` + (labels.length > 1 ? ` +${labels.length - 1}` : "");
}

/**
 * The desktop's project, or on a project's screen its labels (the labels
 * variant), which ends where the due column begins, as every row's does.
 * The title takes what it needs first; the cell takes the room left, up
 * to its own width and at most 320 px, and is cut only there, but never
 * below 160 px of it (all of it, when shorter), beside however long a
 * title: a long title leaves it as wide as it always was, a short one lets
 * it show more. The row's line is a flexbox: the title keeps its own width
 * and shrinks first (flex 0 1 auto, then mr-auto, or the description's
 * start, for what is left over); the cell grows from nothing (flex-basis
 * 0) into what the title leaves, up to its widest (max-w-max), and never
 * shrinks below its least (a flex item's automatic minimum, its
 * min-content).
 *
 * Its least and widest are set by invisible copies of its text (copy:
 * the project's name, or the labels' words), CSS's attr() in its ::before
 * and ::after, each no taller than nothing: the ::before does not wrap and
 * stops at 160 px, so its min-content is the least; the ::after may wrap
 * anywhere, so it adds nothing to the least, and stops at 320 px, so its
 * max-content is the widest. What is shown (children) adds nothing to
 * either (w-0), fills the cell (min-w-full), and is cut in it. A copy in a
 * pseudo-element is no text of the page: not read out, found, selected or
 * copied, and drawn as text, never markup.
 */
function MetaCell({
  copy,
  dir,
  icon = false,
  children,
}: {
  copy: string;
  dir?: "auto";
  /** The project's folder before its name, whose room the copies count too. */
  icon?: boolean;
  children: ReactNode;
}) {
  return (
    <span
      data-meta={copy}
      className={cn(
        // flex-grow beyond the title column's: TitleColumn.
        "max-w-max flex-[1000000_1_0%] text-[13px]",
        "before:invisible before:block before:h-0 before:overflow-hidden",
        "before:whitespace-nowrap before:content-[attr(data-meta)]",
        "after:invisible after:block after:h-0 after:overflow-hidden",
        "after:[overflow-wrap:anywhere] after:content-[attr(data-meta)]",
        icon
          ? "before:max-w-[178px] before:pl-[18px] after:max-w-[338px] after:pl-[18px]"
          : "before:max-w-[160px] after:max-w-[320px]",
      )}
    >
      <span className="flex w-0 min-w-full items-center gap-[5px] text-muted">
        {icon ? <Folder aria-hidden="true" size={13} className="shrink-0" /> : null}
        <span dir={dir} className="min-w-0 truncate">
          {children}
        </span>
      </span>
    </span>
  );
}

/**
 * The phone's second line, under the title: the project (or, in the
 * labels variant, the labels), and at the line's end the priority's pill,
 * then the repeat mark beside the due cell (due), whole, so that the title
 * above has the row's width and every row's date ends at one edge. They
 * are read in the order they are drawn. The project is what is cut when
 * the line is short. The line is a pill's height, its words centred on the
 * pills, so that with the title's line it fits the row's 60 px.
 */
function PhoneMeta({
  task,
  meta,
  due,
}: {
  task: Task;
  meta: "project" | "labels";
  due: ReactNode;
}) {
  return (
    <span className="flex min-h-[22px] min-w-0 items-center text-[13px] text-muted">
      {meta === "labels" ? (
        <span className="min-w-0 truncate text-left">
          <LabelsWords labels={task.labels} />
        </span>
      ) : (
        <span dir="auto" className="min-w-0 truncate text-left">
          {task.project_name}
        </span>
      )}
      <span className="ml-auto flex shrink-0 items-center gap-2 pl-3">
        <PriorityBadge priority={task.priority} />
        <span className="flex items-center gap-1.5">
          {task.is_recurring ? (
            <Repeat role="img" aria-label="Repeats" size={12} className="shrink-0" />
          ) : null}
          {due}
        </span>
      </span>
    </span>
  );
}

/**
 * The desktop's due column, as wide as the widest of what it shows: a
 * time's pill, a date in bold ("27 Nov 2027"), or an overdue pill ("11
 * months late"), so that every row's project ends at one edge. On a phone
 * the cell takes what it needs from the project's line (PhoneMeta).
 */
const DUE_COLUMN = "w-[104px]";

/** A time alone, "09:30", which a row draws as a pill. */
const TIME = /^[0-9]{2}:[0-9]{2}$/;

/**
 * The due cell, right-aligned: a <time> holding what the row says of the
 * date. A time is a pill in the inverse colours (in the face's own
 * figures: its tabular ones set the colon as wide as a digit); a
 * date ("Today", "Fri 18 Dec") bold words; an overdue date the warning's
 * pill saying how late it is ("2 days late", lateText), so that its
 * meaning is in its words as well as its colour. Empty, but keeping its
 * width on desktop, when the task has no date.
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
  const words = overdue ? lateText(task, today) : label;
  return (
    <time
      dateTime={task.display_due_date}
      className={cn("flex shrink-0 justify-end text-[12.5px] whitespace-nowrap", className)}
    >
      <span
        className={cn(
          overdue
            ? latePill
            : TIME.test(label)
              ? "inline-flex h-[22px] items-center rounded-full bg-inverse px-2.5 font-bold text-on-inverse"
              : "font-bold text-fg",
        )}
      >
        {words}
      </span>
    </time>
  );
}
