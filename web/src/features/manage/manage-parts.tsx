import { Plus } from "lucide-react";
import {
  useCallback,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type Ref,
} from "react";

import type { Home, Project } from "@/api/types.gen";
import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * What the Manage screen's three sections share (phase 2 design 6.8): the
 * order of projects, their open counts, a section's frame, a row's look,
 * the "New …" button, the status line that says what was done, and where
 * focus goes after a change.
 */

/** Which of the screen's forms is open: one at a time, so opening another cancels the first, which has sent nothing. */
export type FormKey =
  | "new-project"
  | `rename-project:${string}`
  | `new-label:${string}`
  | `rename-label:${string}`
  | "new-filter";

/** What a section is given by the screen: the layout, and the one form open. */
export type SectionProps = {
  layout: Layout;
  open: FormKey | null;
  onOpen(form: FormKey | null): void;
};

/**
 * Projects in the rail's order (design 5.4): the personal project first,
 * whatever its date, then as the server lists them, by when they were made.
 */
export function inRailOrder(projects: readonly Project[]): Project[] {
  return [...projects].sort((a, b) => Number(b.is_personal) - Number(a.is_personal));
}

/**
 * A project's open tasks from the Overview's data (keys.home's
 * open_counts, design 10.1): 0 when the data leaves it out, which it does
 * for a project with none; null when the data is not (yet) there.
 */
export function openCount(home: Home | undefined, projectId: string): number | null {
  if (home === undefined) return null;
  return home.open_counts.find((c) => c.project_id === projectId)?.count ?? 0;
}

/** n and what it counts, in words: "1 project", "4 projects". */
export function counted(n: number, one: string, many: string): string {
  return `${n.toLocaleString("en-GB")} ${n === 1 ? one : many}`;
}

/** A row of a section's list: a rule above, its controls on one line. */
export function rowClass(layout: Layout): string {
  return cn(
    "flex min-w-0 items-center gap-3 border-t border-line",
    layout === "phone" ? "min-h-12 py-1" : "min-h-10 py-1",
  );
}

/** A thing's name as a link to its screen: one line, cut with an ellipsis, as tall as a target. */
export function nameLinkClass(layout: Layout): string {
  return cn(
    "inline-flex max-w-full min-w-0 items-center rounded-sm text-fg hover:underline",
    layout === "phone" ? "min-h-11" : "min-h-8",
  );
}

/**
 * One of the screen's sections: a region named by its heading, in the
 * panel's small caps, with its count beside it (said in words), then what
 * it holds.
 */
export function ManageSection({
  title,
  count,
  children,
}: {
  title: string;
  /** The count, and the count in words, once known. */
  count?: { n: number; words: string };
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section aria-labelledby={id} className="flex flex-col">
      <div className="flex items-baseline gap-2.5 pb-2">
        <h2 id={id} className="text-small font-semibold tracking-[0.08em] text-fg uppercase">
          {title}
        </h2>
        {count !== undefined ? (
          <span className="text-small text-muted tabular-nums">
            <span aria-hidden="true">{count.n.toLocaleString("en-GB")}</span>
            <VisuallyHidden>{count.words}</VisuallyHidden>
          </span>
        ) : null}
      </div>
      {children}
    </section>
  );
}

/** "New project", "New filter": the button that opens a section's form in its place. */
export function NewButton({
  layout,
  onClick,
  children,
  ref,
}: {
  layout: Layout;
  onClick(): void;
  children: ReactNode;
  ref?: Ref<HTMLButtonElement>;
}) {
  return (
    <Button
      ref={ref}
      variant="ghost"
      size={layout}
      onClick={onClick}
      className={cn("-mx-1 self-start text-muted hover:text-fg", layout === "desktop" && "px-1")}
    >
      <Plus aria-hidden="true" size={14} />
      {children}
    </Button>
  );
}

/** A section's status: what was just done ("Created the project “Garden”."), said politely. Always there, so that it is announced. */
export function Status({ children }: { children: ReactNode }) {
  return (
    <p role="status" className="min-h-[17px] text-small text-muted [overflow-wrap:anywhere]">
      {children}
    </p>
  );
}

/** A list that could not be read: why, and Try again. */
export function Unread({
  message,
  layout,
  onRetry,
}: {
  message: string;
  layout: Layout;
  onRetry(): void;
}) {
  return (
    <div className="flex flex-wrap items-center gap-2 border-t border-line py-2">
      <p className="text-muted">{message}</p>
      <Button variant="plain" size={layout} onClick={onRetry}>
        Try again
      </Button>
    </div>
  );
}

/**
 * Where focus goes after a change (design 6.8, "Focus"): the elements a
 * section can send it to, each registered under a key, and a wish to send
 * it to the first of some keys that is on the page, once the element of
 * another key (the row just deleted) has gone from it. Only when focus has
 * fallen to the page (what held it, a form or a deleted row's ⋮, went with
 * it): focus the person put somewhere meanwhile stays.
 */
export function useFocusLater() {
  const targets = useRef(new Map<string, HTMLElement>());
  const wish = useRef<{ keys: readonly string[]; gone?: string } | null>(null);
  // A render after a wish, so that it is looked at.
  const [, setWished] = useState(0);

  const register = useCallback(
    (key: string) => (el: HTMLElement | null) => {
      if (el === null) return;
      targets.current.set(key, el);
      return () => {
        if (targets.current.get(key) === el) targets.current.delete(key);
      };
    },
    [],
  );

  // After every render while a wish is held: the deleted row may go only
  // once its list is read again, renders later.
  useLayoutEffect(() => {
    const w = wish.current;
    if (w === null) return;
    if (w.gone !== undefined && targets.current.get(w.gone)?.isConnected) return;
    wish.current = null;
    const active = document.activeElement;
    if (active !== null && active !== document.body) return;
    for (const key of w.keys) {
      const el = targets.current.get(key);
      if (el?.isConnected) {
        el.focus();
        return;
      }
    }
  });

  return {
    register,
    /** The element registered under key, now. */
    element: (key: string): HTMLElement | null => targets.current.get(key) ?? null,
    /** Focus to the first of keys on the page, once gone's element has left it. */
    later: (keys: readonly string[], gone?: string) => {
      wish.current = { keys, gone };
      setWished((n) => n + 1);
    },
  };
}

/** The keys of what is after and before id in ids, by key, then fallback: where focus goes once id is deleted. */
export function neighbours(
  ids: readonly string[],
  id: string,
  key: (id: string) => string,
  fallback: string,
): string[] {
  const i = ids.indexOf(id);
  const next = i >= 0 ? ids[i + 1] : undefined;
  const prev = i > 0 ? ids[i - 1] : undefined;
  return [...(next ? [key(next)] : []), ...(prev ? [key(prev)] : []), fallback];
}
