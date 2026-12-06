import { useEffect, useRef, useState, type ReactNode } from "react";
import { useMatch, useNavigationType } from "react-router";

import { useDocumentTitle } from "@/lib/document-title";
import { cn } from "@/ui/cn";
import { VisuallyHidden } from "@/ui/visually-hidden";

/** A screen's level-one heading's look: the search's, and the task panel title's size. */
export const screenHeadingClass = "text-[19px] leading-[1.3] font-semibold max-md:text-[21px]";

/**
 * Whether the calling screen is the list behind an open task (phase 2
 * design 6.9): the address is a task's, so the screen is shown only as
 * what the task was opened over. Such a screen names no page and takes no
 * focus (ScreenHeading), and need not read again, as it mounts, what it
 * already has (as the search behind a phone's sheet does not).
 */
export function useBehindTask(): boolean {
  return useMatch("/task/:id") !== null;
}

/**
 * Whether focus is already somewhere of the screen's own, inside main: a
 * screen that takes it as it arrives (quick add, when the n key brought
 * the person) keeps it. main itself, which the skip link focuses, is not
 * the screen's.
 */
function focusTaken(heading: HTMLElement): boolean {
  const active = document.activeElement;
  const main = heading.closest("main");
  return main !== null && active !== null && active !== main && main.contains(active);
}

/** Names the page while it is mounted (lib/document-title.ts). */
function PageTitle({ title }: { title: string }) {
  useDocumentTitle(title);
  return null;
}

/**
 * A screen's level-one heading (phase 2 design 6.1 and 6.10): its name,
 * which also names the page ("Today · Gray"), and, beside it, what the
 * screen shows there (children: a count, a menu's button), outside the
 * heading's own name. hidden keeps it from sight, still the heading and
 * the page's name (the Overview's).
 *
 * When a link brings a person to the screen (the rail, the phone's "Go
 * to", the g keys, a project's name in Manage, a not-found screen's link:
 * a push or a replace), focus goes to the heading, so that a screen reader
 * says where they arrived; quick add is the next stop. Not on a first
 * load, nor on Back or Forward (a pop), when focus goes nowhere, nor when
 * the screen already put focus somewhere of its own as it arrived. Whether
 * it arrived by a link is decided once, as the screen first shows: a
 * screen of one of many (a project's, a filter's) is rendered keyed by its
 * id (slots/screens.tsx), so that it shows afresh, and decides again, for
 * each.
 *
 * Behind an open task (useBehindTask) it names no page and takes no focus:
 * the task does both. Once the task closes it names the page again, and
 * leaves focus to the task's close, which gives it back to the task's row.
 */
export function ScreenHeading({
  title,
  hidden = false,
  children,
}: {
  title: string;
  hidden?: boolean;
  children?: ReactNode;
}) {
  const ref = useRef<HTMLHeadingElement>(null);
  const behind = useBehindTask();
  const navigation = useNavigationType();
  const [byLink] = useState(() => !behind && navigation !== "POP");
  useEffect(() => {
    const heading = ref.current;
    if (byLink && heading && !focusTaken(heading)) heading.focus();
  }, [byLink]);

  const heading = (
    <h1
      ref={ref}
      tabIndex={-1}
      className={cn(screenHeadingClass, "min-w-0 outline-none [overflow-wrap:anywhere]")}
    >
      {title}
    </h1>
  );
  return (
    <>
      {behind ? null : <PageTitle title={title} />}
      {hidden ? (
        <>
          <VisuallyHidden asChild>{heading}</VisuallyHidden>
          {children}
        </>
      ) : children === undefined ? (
        heading
      ) : (
        <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
          {heading}
          {children}
        </div>
      )}
    </>
  );
}
