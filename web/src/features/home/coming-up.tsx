import { ChevronRight } from "lucide-react";
import { useId } from "react";

import type { SectionProps } from "@/features/home/section";
import { ShowAll, tasksText } from "@/features/home/show-all";
import { formatDay } from "@/lib/dates";
import { cn } from "@/ui/cn";
import { TaskRow } from "@/ui/task-row";

/**
 * Coming up's rows, by day (design 3 and 5): one disclosure per entry of
 * section.days, collapsed at first, each saying how many tasks the day
 * has. The count is the server's whole-section count for the day, from
 * days, never the tasks the answer happens to hold: the section's limit of
 * 50 is for the section, so a day can have more than the answer carries,
 * or none of them. Opening a day shows its rows; when it has more than the
 * answer holds, the section's "Show all" follows them.
 *
 * Each day is a heading holding its button, as an accordion's are, so the
 * page's headings stay in order: h2 the section, h3 its days.
 */
export function ComingUp({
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
  if (section.days.length === 0) return null;
  return (
    <ul aria-label={`${section.name}, by day`}>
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
                  "flex w-full items-center gap-2 text-left",
                  phone ? "min-h-[52px]" : "min-h-[38px]",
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
                <span className="text-meta text-muted">{tasksText(day.count)}</span>
              </button>
            </h3>
            <ul id={listId} hidden={!open}>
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
              <div className={cn("flex", phone ? "pb-1" : "pb-2")}>
                <ShowAll section={section} layout={layout} projectId={scope?.projectId} />
              </div>
            ) : null}
          </li>
        );
      })}
    </ul>
  );
}

export type UpcomingDaysProps = Pick<
  SectionProps,
  "section" | "today" | "layout" | "selectedId" | "completing" | "advanced" | "onComplete"
>;

/**
 * Coming up, open (phase 2 design 6.4: Upcoming): each day of section.days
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
            <h2 id={headingId} className={cn("font-semibold", phone ? "mb-1" : "mb-2")}>
              <span>{formatDay(day.date)}</span>{" "}
              <span className="text-meta font-normal text-muted">· {tasksText(day.count)}</span>
            </h2>
            {tasks.length > 0 ? (
              <ul>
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
