import { useId } from "react";

import type { DateString, HomeSection, Task } from "@/api/types.gen";
import type { CompleteHow } from "@/features/complete/use-complete";
import { ComingUp } from "@/features/home/coming-up";
import type { Beyond } from "@/features/home/beyond";
import { SectionQuery } from "@/features/home/section-query";
import { ShowAll, tasksText } from "@/features/home/show-all";
import type { Layout } from "@/lib/use-layout";
import { cn } from "@/ui/cn";
import { countPill, sectionHeadingRoom, sectionHeadingText } from "@/ui/section-heading";
import { rowSheet } from "@/ui/surface";
import { TaskRow } from "@/ui/task-row";
import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * The project a screen's sections are narrowed to (a project's screen):
 * each section is then the Overview's rule within the
 * project, which the screen says in words, never as SQL.
 */
export type SectionScope = { projectId: string; projectName: string };

export interface SectionProps {
  section: HomeSection;
  today: DateString;
  layout: Layout;
  selectedId: string | null;
  completing: ReadonlySet<string>;
  advanced: ReadonlySet<string>;
  onComplete(task: Task, how?: CompleteHow): void;
  /** The days of Coming up that are open, by date: the home screen holds them, so the keyboard's order can follow them. */
  openDays: ReadonlySet<DateString>;
  onToggleDay(date: DateString): void;
  /** The project the section is narrowed to, on a project's screen. */
  scope?: SectionScope;
  /** The section grouped by day ends in Beyond, when given (sections.tsx). */
  beyond?: Beyond | null;
}

/** What an empty section says, by key; any other says nothing. */
const EMPTY: Readonly<Record<string, string>> = {
  today: "Nothing due today.",
};

/**
 * One section of the home: its name as a heading (Overdue's in
 * warn), its count in a pill, and beside them the info icon that opens its SQL
 * exactly as the server sent it, which is the truth of what it shows
 * (SectionQuery); then its rows on one sheet (ui/surface.ts). Rendered from the server's data
 * alone, so a screen of user-defined sections would be this component
 * with other data. Narrowed to a project (scope), its query's
 * popover says so, its "Show all" keeps the project, and its rows show
 * their labels, the project being every row's.
 */
export function Section(props: SectionProps) {
  const { section, today, layout, selectedId, completing, advanced, onComplete, scope } = props;
  const headingId = useId();
  if (section.hide_when_empty && section.count === 0) return null;

  const phone = layout === "phone";
  const empty = EMPTY[section.key];

  let body;
  if (section.group_by_day) {
    body = (
      <div className={rowSheet}>
        <ComingUp {...props} />
      </div>
    );
  } else if (section.tasks.length > 0) {
    body = (
      <ul className={rowSheet}>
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
    );
  } else if (section.count === 0 && empty) {
    body = <p className={cn(rowSheet, "px-4 text-muted", phone ? "py-4" : "py-3.5")}>{empty}</p>;
  }

  return (
    <section aria-labelledby={headingId} className="flex flex-col">
      <div
        className={cn("flex items-center", phone ? "gap-2" : "gap-2.5", sectionHeadingRoom(layout))}
      >
        <h2
          id={headingId}
          className={cn(sectionHeadingText, section.key === "overdue" ? "text-warn" : "text-fg")}
        >
          {section.name}
        </h2>
        <span className={countPill}>
          <span aria-hidden="true">{section.count}</span>
          <VisuallyHidden>{tasksText(section.count)}</VisuallyHidden>
        </span>
        <SectionQuery
          name={section.name}
          sql={section.sql}
          layout={layout}
          place="section"
          scope={scope?.projectName}
        />
      </div>
      {body}
      {!section.group_by_day && section.count > section.tasks.length ? (
        <ShowAll section={section} layout={layout} projectId={scope?.projectId} />
      ) : null}
    </section>
  );
}
