import type { Layout } from "@/lib/use-layout";
import { Kbd } from "@/ui/kbd";

/**
 * Clauses from the CLI's own help (api/internal/cli/task_list.go,
 * listExamples), which its end-to-end tests run against the real server,
 * so none is one the server refuses. search-help.test.ts holds the two
 * lists together.
 */
export const EXAMPLE_CLAUSES = [
  "priority = 1",
  "due_date <= CURRENT_DATE + 7",
  "'errand' = ANY(labels) AND NOT is_overdue",
] as const;

/** The columns a clause may use, as the CLI's help names them. */
export const CLAUSE_COLUMNS =
  "id, title, description, project, labels, priority, due_date, due_time, is_overdue, is_ready, is_recurring, completed_at, created_at and updated_at";

export const TITLE_HELP = "Type part of a title, or start with WHERE to filter with SQL.";
export const CLAUSE_HELP = "Write a SQL WHERE clause over your tasks, then run it.";

/** Whether the person's keyboard calls its command key ⌘ (Apple's) or Ctrl. */
export function commandKey(): "⌘" | "Ctrl" {
  return /Mac|iPhone|iPad|iPod/.test(navigator.platform) ? "⌘" : "Ctrl";
}

/**
 * What an empty search shows: what to type, and three clauses to start
 * from. Never an error.
 */
export function SearchHelp({ mode, layout }: { mode: "q" | "where"; layout: Layout }) {
  const prefix = mode === "q" ? "WHERE " : "";
  return (
    <div className="flex flex-col gap-2 text-muted">
      <p>
        {mode === "q" ? TITLE_HELP : CLAUSE_HELP}
        {mode === "where" && layout === "desktop" ? (
          <>
            {" "}
            <Kbd>{commandKey()}</Kbd> <Kbd>Enter</Kbd> runs it too.
          </>
        ) : null}
      </p>
      {mode === "where" ? <p>Its columns are {CLAUSE_COLUMNS}.</p> : null}
      <p>For example:</p>
      <ul className="flex flex-col gap-1">
        {EXAMPLE_CLAUSES.map((clause) => (
          <li key={clause}>
            <code className="font-mono text-[12.5px] break-words text-fg">
              {prefix}
              {clause}
            </code>
          </li>
        ))}
      </ul>
    </div>
  );
}
