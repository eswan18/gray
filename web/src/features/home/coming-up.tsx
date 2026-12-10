import { ChevronRight } from "lucide-react";
import { useId } from "react";

import type { Beyond } from "@/features/home/beyond";
import type { SectionProps } from "@/features/home/section";
import { SectionQuery } from "@/features/home/section-query";
import { ShowAll, tasksText } from "@/features/home/show-all";
import { formatDay } from "@/lib/dates";
import { cn } from "@/ui/cn";
import { sectionHeadingText } from "@/ui/section-heading";
import { rowSheet } from "@/ui/surface";
import { TaskRow } from "@/ui/task-row";

/** What Coming up says when none of its seven days has a task: Upcoming's words too. */
const NOTHING_THIS_WEEK = "Nothing due in the next seven days.";

/**
 * Coming up's rows, by day: one disclosure per entry of
 * section.days, collapsed at first, each saying how many tasks the day
 * has. The count is the server's whole-section count for the day, from
 * days, never the tasks the answer happens to hold: the section's limit of
 * 50 is for the section, so a day can have more than the answer carries,
 * or none of them. Opening a day shows its rows; when it has more than the
 * answer holds, the section's "Show all" follows them.
 *
 * Each day is a heading holding its button, as an accordion's are, so the
 * page's headings stay in order: h2 the section, h3 its days.
 *
 * The days are followed by Beyond (the Overview's, a project's), a toggle
 * like a day's (BeyondGroup), and a week with no task says so in a line of
 * its own, since Beyond may follow it.
 */
export function ComingUp(props: SectionProps) {
  const { beyond, layout } = props;
  return (
    <>
      {props.section.days.length > 0 ? (
        <Days {...props} />
      ) : (
        <p className={cn("px-4 text-muted", layout === "phone" ? "py-4" : "py-3.5")}>
          {NOTHING_THIS_WEEK}
        </p>
      )}
      {beyond && beyond.section.count > 0 ? <BeyondGroup {...props} beyond={beyond} /> : null}
    </>
  );
}

function Days({
  section,
  today,
  layout,
  selectedId,
  completing,
  advanced,
  onComplete,
  openDays,
  onToggleDay,
  scope,
}: SectionProps) {
  const base = useId();
  const phone = layout === "phone";
  return (
    <ul aria-label={`${section.name}, by day`} className="[&>li:first-child]:border-t-0">
      {section.days.map((day) => {
        const open = openDays.has(day.date);
        const listId = `${base}-${day.date}`;
        const tasks = section.tasks.filter((t) => t.display_due_date === day.date);
        return (
          <li key={day.date} className="border-t border-line">
            <h3>
              <button
                type="button"
                // Its words, with a pause between them for a screen reader:
                // "Fri 4 Dec, 2 tasks". It starts with the day as written,
                // and holds the words it shows (WCAG 2.5.3, axe's
                // label-content-name-mismatch), which the space between the
                // two below keeps apart: "Fri 4 Dec 2 tasks", not "Dec2".
                aria-label={`${formatDay(day.date)}, ${tasksText(day.count)}`}
                aria-expanded={open}
                aria-controls={listId}
                onClick={() => onToggleDay(day.date)}
                className={cn(
                  "flex w-full items-center gap-2.5 px-4 text-left font-bold",
                  phone ? "min-h-[56px]" : "min-h-12",
                )}
              >
                <ChevronRight
                  aria-hidden="true"
                  size={12}
                  strokeWidth={2.5}
                  className={cn(
                    "shrink-0 text-muted transition-transform duration-150",
                    open && "rotate-90",
                  )}
                />
                <span>{formatDay(day.date)}</span>{" "}
                <span className="text-meta font-normal text-muted">{tasksText(day.count)}</span>
              </button>
            </h3>
            <ul id={listId} hidden={!open} className="border-t border-line">
              {open
                ? tasks.map((t) => (
                    <TaskRow
                      key={t.id}
                      // The day's heading says the date: the row, only its time.
                      withinDay
                      task={t}
                      today={today}
                      layout={layout}
                      selected={t.id === selectedId}
                      completing={completing.has(t.id)}
                      advanced={advanced.has(t.id)}
                      onComplete={onComplete}
                      meta={scope ? "labels" : "project"}
                    />
                  ))
                : null}
            </ul>
            {open && day.count > tasks.length ? (
              <div className={cn("flex border-t border-line px-4", phone ? "pb-1" : "py-2")}>
                <ShowAll section={section} layout={layout} projectId={scope?.projectId} />
              </div>
            ) : null}
          </li>
        );
      })}
    </ul>
  );
}

/**
 * Beyond (beyond.ts), at the end of Coming up: a toggle as a day's is, a
 * heading holding a button named by its name and its count
 * ("Beyond, 12 tasks"), closed until opened (the owner's decision: it can
 * hold tens of tasks, every undated one among them). Right after its words,
 * open or closed, the info icon of its query, as every list in the app
 * shows the query that made it (SectionQuery): its count stands by that
 * clause whether its rows show or not. The icon is the toggle's sibling,
 * never inside it (a button in a button), and lies over the toggle's
 * target, which spans the row as a day's does: the toggle is as wide as
 * its words, its ::after the row's width, under the icon. Open, it shows
 * its rows, each saying its date (no heading says it), then "Show all"
 * when the section holds more than the answer carries. Its count is its
 * own: Coming up's heading counts the days alone, as its query says.
 * Narrowed to a project (scope), as every section there is: its popover
 * says so, its rows show their labels, and its "Show all" keeps the
 * project.
 */
function BeyondGroup({
  beyond,
  today,
  layout,
  selectedId,
  completing,
  advanced,
  onComplete,
  scope,
}: SectionProps & { beyond: Beyond }) {
  const panelId = useId();
  const phone = layout === "phone";
  const { section, open, onToggle } = beyond;
  return (
    <div className="border-t border-line">
      <div className={cn("relative flex items-center", phone ? "gap-2" : "gap-2.5")}>
        <h3 className="min-w-0">
          <button
            type="button"
            // As a day's: "Beyond, 12 tasks", holding the words it shows.
            aria-label={`${section.name}, ${tasksText(section.count)}`}
            aria-expanded={open}
            aria-controls={panelId}
            onClick={onToggle}
            className={cn(
              "flex items-center gap-2.5 pl-4 text-left font-bold",
              // The row's whole width is the toggle's target, as a day's is.
              "after:absolute after:inset-0 after:content-['']",
              phone ? "min-h-[56px]" : "min-h-12",
            )}
          >
            <ChevronRight
              aria-hidden="true"
              size={12}
              strokeWidth={2.5}
              className={cn(
                "shrink-0 text-muted transition-transform duration-150",
                open && "rotate-90",
              )}
            />
            <span>{section.name}</span>{" "}
            <span className="text-meta font-normal text-muted">{tasksText(section.count)}</span>
          </button>
        </h3>
        <SectionQuery
          name={section.name}
          sql={section.sql}
          layout={layout}
          place="row"
          scope={scope?.projectName}
        />
      </div>
      <div id={panelId} hidden={!open}>
        {open ? (
          <>
            <ul className="border-t border-line">
              {section.tasks.map((t) => (
                <TaskRow
                  key={t.id}
                  task={t}
                  today={today}
                  layout={layout}
                  selected={t.id === selectedId}
                  completing={completing.has(t.id)}
                  advanced={advanced.has(t.id)}
                  onComplete={onComplete}
                  meta={scope ? "labels" : "project"}
                />
              ))}
            </ul>
            {section.count > section.tasks.length ? (
              <div className={cn("flex border-t border-line px-4", phone ? "pb-1" : "py-2")}>
                <ShowAll section={section} layout={layout} projectId={scope?.projectId} />
              </div>
            ) : null}
          </>
        ) : null}
      </div>
    </div>
  );
}

export type UpcomingDaysProps = Pick<
  SectionProps,
  "section" | "today" | "layout" | "selectedId" | "completing" | "advanced" | "onComplete"
>;

/**
 * Coming up, open (Upcoming's): each day of section.days
 * a section of its own headed by the day as the app writes it and its
 * count, "Mon 7 Dec · 2 tasks", then its rows. The days are what the
 * screen is for, so they are headings, not the Overview's toggles. As
 * there, the count is the server's whole-section count for the day, and a
 * day past the answer's 50 tasks shows its count with fewer rows, or none.
 * Within its day a row says only its time, or nothing.
 */
export function UpcomingDays({
  section,
  today,
  layout,
  selectedId,
  completing,
  advanced,
  onComplete,
}: UpcomingDaysProps) {
  const base = useId();
  const phone = layout === "phone";
  return (
    <div className={cn("flex flex-col", phone ? "gap-[22px]" : "gap-[30px]")}>
      {section.days.map((day) => {
        const headingId = `${base}-${day.date}`;
        const tasks = section.tasks.filter((t) => t.display_due_date === day.date);
        return (
          <section key={day.date} aria-labelledby={headingId} className="flex flex-col">
            <h2
              id={headingId}
              className={cn(sectionHeadingText, phone ? "mb-3 px-1" : "mb-2.5 px-3.5")}
            >
              <span>{formatDay(day.date)}</span>{" "}
              <span className="text-[15px] font-medium tracking-normal text-muted">
                · {tasksText(day.count)}
              </span>
            </h2>
            {tasks.length > 0 ? (
              <ul className={rowSheet}>
                {tasks.map((t) => (
                  <TaskRow
                    key={t.id}
                    withinDay
                    task={t}
                    today={today}
                    layout={layout}
                    selected={t.id === selectedId}
                    completing={completing.has(t.id)}
                    advanced={advanced.has(t.id)}
                    onComplete={onComplete}
                  />
                ))}
              </ul>
            ) : null}
          </section>
        );
      })}
    </div>
  );
}
