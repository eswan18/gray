import { useId } from "react";

import type { DateString, HomeSection, Task } from "@/api/types.gen";
import { ComingUp } from "@/features/home/coming-up";
import { ShowAll, tasksText } from "@/features/home/show-all";
import type { Layout } from "@/lib/use-layout";
import { cn } from "@/ui/cn";
import { TaskRow } from "@/ui/task-row";
import { VisuallyHidden } from "@/ui/visually-hidden";

export interface SectionProps {
  section: HomeSection;
  today: DateString;
  layout: Layout;
  selectedId: string | null;
  completing: ReadonlySet<string>;
  advanced: ReadonlySet<string>;
  onComplete(task: Task): void;
  /** The days of Coming up that are open, by date: the home screen holds them, so the keyboard's order can follow them. */
  openDays: ReadonlySet<DateString>;
  onToggleDay(date: DateString): void;
}

/** What an empty section says, by key; any other says nothing. */
const EMPTY: Readonly<Record<string, string>> = {
  today: "Nothing due today.",
  ready: "Nothing ready.",
};

/**
 * One section of the home (design 5): its name as a heading (Overdue's in
 * warn), its count, its SQL exactly as the server sent it, which is the
 * truth of what it shows, and its rows. Rendered from the server's data
 * alone, so a screen of the user's own sections later is this component
 * with other data (design 12).
 */
export function Section(props: SectionProps) {
  const { section, today, layout, selectedId, completing, advanced, onComplete } = props;
  const headingId = useId();
  if (section.hide_when_empty && section.count === 0) return null;

  const phone = layout === "phone";
  const empty = EMPTY[section.key];

  let body;
  if (section.group_by_day) {
    body = <ComingUp {...props} />;
  } else if (section.tasks.length > 0) {
    body = (
      <ul>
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
          />
        ))}
      </ul>
    );
  } else if (section.count === 0 && empty) {
    body = (
      <p className={cn("border-t border-line text-muted", phone ? "py-3" : "py-[9px]")}>{empty}</p>
    );
  }

  return (
    <section aria-labelledby={headingId} className="flex flex-col">
      <div className={cn("flex items-baseline", phone ? "gap-2" : "gap-2.5")}>
        <h2
          id={headingId}
          className={cn(
            "text-small font-semibold tracking-[0.08em] uppercase",
            section.key === "overdue" ? "text-warn" : "text-fg",
          )}
        >
          {section.name}
        </h2>
        <span className="text-small text-muted tabular-nums">
          <span aria-hidden="true">{section.count}</span>
          <VisuallyHidden>{tasksText(section.count)}</VisuallyHidden>
        </span>
      </div>
      <p
        className={cn(
          "font-mono break-words text-muted [overflow-wrap:anywhere]",
          phone ? "mt-[3px] mb-1.5 text-[11px]" : "mt-1 mb-2 text-sql",
        )}
      >
        <VisuallyHidden>Rule: </VisuallyHidden>
        <code className={cn("font-mono text-muted", phone ? "text-[11px]" : "text-sql")}>
          {section.sql}
        </code>
      </p>
      {body}
      {!section.group_by_day && section.count > section.tasks.length ? (
        <ShowAll section={section} layout={layout} />
      ) : null}
    </section>
  );
}
