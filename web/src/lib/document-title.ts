import { useEffect, useRef } from "react";

/**
 * The page's title, "<screen> · Gray" (and "Gray" alone where no screen
 * names it): what a browser's tab and history show, and what a screen
 * reader says on arrival. Every screen that is shown names itself; the
 * newest shown wins, as the task's panel opened over the home does, and
 * when it goes the one under it names the page again.
 */

const APP = "Gray";
let entries: { id: number; title: string }[] = [];
let next = 0;

function apply(): void {
  const top = entries.at(-1);
  document.title = top && top.title ? `${top.title} · ${APP}` : APP;
}

/** Names the page title while the calling screen is shown; "" says nothing yet (still loading). */
export function useDocumentTitle(title: string): void {
  const id = useRef(-1);
  useEffect(() => {
    id.current = next++;
    entries.push({ id: id.current, title: "" });
    return () => {
      entries = entries.filter((e) => e.id !== id.current);
      apply();
    };
  }, []);
  useEffect(() => {
    const entry = entries.find((e) => e.id === id.current);
    if (entry) entry.title = title;
    apply();
  }, [title]);
}
