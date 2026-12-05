import { lineAndColumn, utf16Index } from "@/lib/positions";
import { cn } from "@/ui/cn";
import { VisuallyHidden } from "@/ui/visually-hidden";

export interface WhereErrorProps {
  /** The clause as it was sent. */
  clause: string;
  /** The server's message, shown as text. */
  message: string;
  /** The server's 1-based position in characters (code points), or null when it gave none. */
  position: number | null;
  /** The alert's id, which the clause's field names in aria-describedby. */
  id?: string;
  /**
   * Whether it is an alert of its own: not when it shows inside one, as on
   * a saved filter's screen, under the words saying the filter doesn't run.
   */
  alert?: boolean;
}

/**
 * A clause the server refused (design 6, "Search"), as the CLI shows one:
 * the line of the clause holding the position, a caret under the
 * character there, and the server's message. With no position, the
 * message alone.
 *
 * The caret stands after the line's own text up to the position, kept
 * invisible, rather than after a count of spaces: it then lines up under
 * the character whatever its width (an emoji, a combining accent, a tab),
 * and wraps where the line above wraps, since both break at any character.
 * The drawn caret is hidden from assistive technology, which hears the
 * line and the character's place in words instead.
 */
export function WhereError({ clause, message, position, id, alert = true }: WhereErrorProps) {
  const role = alert ? "alert" : undefined;
  if (position === null || position < 1) {
    return (
      <div role={role} id={id}>
        <p className="text-warn">{message}</p>
      </div>
    );
  }
  const index = utf16Index(clause, position);
  const start = index === 0 ? 0 : clause.lastIndexOf("\n", index - 1) + 1;
  const newline = clause.indexOf("\n", index);
  const end = newline < 0 ? clause.length : newline;
  const where = lineAndColumn(clause, position);
  const mono = "font-mono text-[13px] leading-[1.5] whitespace-pre-wrap break-all";

  return (
    <div role={role} id={id} className="flex flex-col gap-1.5">
      <pre className={cn(mono, "m-0 rounded-md border border-line bg-raised px-2.5 py-2 text-fg")}>
        <code className={mono}>{clause.slice(start, end)}</code>
        {"\n"}
        <span data-caret="" aria-hidden="true" className="font-semibold text-warn">
          <span data-before="" className="invisible">
            {clause.slice(start, index)}
          </span>
          ^
        </span>
      </pre>
      <p className="text-warn">
        <VisuallyHidden>
          Line {where.line + 1}, character {where.column + 1}:{" "}
        </VisuallyHidden>
        {message}
      </p>
    </div>
  );
}
