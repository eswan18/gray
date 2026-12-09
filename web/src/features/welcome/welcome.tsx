import { useEffect, useId, useRef } from "react";

import type { DateString } from "@/api/types.gen";
import { DRAFT_NAME, quickAddRef } from "@/features/quick-add/quick-add";
import { screenHeadingClass } from "@/features/shell/screen-heading";
import { Demo } from "@/features/welcome/demo";
import { EXAMPLES } from "@/features/welcome/script";
import { useWelcome } from "@/features/welcome/welcome-state";
import { readDraftEntry, writeDraft } from "@/lib/drafts";
import type { Layout } from "@/lib/use-layout";
import { phoneAddRef } from "@/features/phone/add-button";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

/** The welcome's heading: the owner's words. */
export const WELCOME = "Welcome to Gray Tasks!";

/** The line under it: the owner's caption for the example. */
export const CAPTION = "Gray lets you add tasks in natural language.";

/** The invitation to add a first task, by layout: on desktop quick add is above; on a phone the + button opens it. */
export const TRY_IT: Readonly<Record<Layout, string>> = {
  desktop: "Try it: type a task above and press Enter.",
  phone: "Try it: tap + at the bottom of the screen and type a task.",
};

/**
 * The introduction: the Overview shows it
 * in its column, under quick add, in place of the empty sections, to an
 * account that has never had a task, and to anyone who asks for it from
 * the account menu, above the sections. Nothing of it lies over the app,
 * or takes the person's field: quick add, the rail and the search work
 * around it throughout.
 *
 * The heading "Welcome to Gray Tasks!", which takes focus only when the
 * person asked for the introduction; the owner's caption; the example
 * (demo.tsx); then the invitation to try it, and lines to start from, each
 * a button that puts its line into the person's own field, focused, the
 * caret at its end, and sends nothing (on a phone, opens the add sheet with
 * it). "Hide" puts it away for the visit (welcome-state.ts), and focus on
 * main, where it was.
 *
 * This file and what it imports alone are a chunk of their own, loaded
 * only when the introduction is shown (slots/welcome.tsx).
 */
export function Welcome({ today, layout }: { today: DateString; layout: Layout }) {
  const { focus, store } = useWelcome();
  const heading = useRef<HTMLHeadingElement>(null);
  const headingId = useId();
  const examplesId = useId();
  const phone = layout === "phone";

  useEffect(() => {
    if (!focus) return;
    heading.current?.focus();
    store.focused();
  }, [focus, store]);

  function tryLine(text: string) {
    if (phone) {
      // The sheet's field reads the draft as it opens. The details stay,
      // as quickAddRef.fill keeps them: the line is only a title.
      writeDraft(DRAFT_NAME, text, [], readDraftEntry(DRAFT_NAME).details);
      phoneAddRef.open();
    } else {
      quickAddRef.fill(text);
    }
  }

  return (
    <section aria-labelledby={headingId} className="flex min-w-0 flex-col gap-4">
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <h2
            id={headingId}
            ref={heading}
            tabIndex={-1}
            className={cn(screenHeadingClass, "outline-none")}
          >
            {WELCOME}
          </h2>
          <p className="text-body">{CAPTION}</p>
        </div>
        <Button
          variant="ghost"
          size={layout}
          aria-label="Hide the introduction"
          onClick={() => {
            store.hide();
            document.getElementById("main")?.focus();
          }}
          className={cn("text-muted hover:text-fg", phone ? "-mr-3" : "-mr-2")}
        >
          Hide
        </Button>
      </div>
      <Demo today={today} layout={layout} />
      <div className="flex flex-col gap-2">
        <p>{TRY_IT[layout]}</p>
        <p id={examplesId} className="text-muted">
          Or start from one of these, and change it as you like:
        </p>
        <ul aria-labelledby={examplesId} className="flex flex-wrap gap-2">
          {EXAMPLES.map((text) => (
            <li key={text} className="min-w-0">
              <Button
                variant="plain"
                size={layout}
                aria-label={`Try “${text}”`}
                onClick={() => tryLine(text)}
                className="max-w-full whitespace-normal"
              >
                {text}
              </Button>
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}
