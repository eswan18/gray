import { Pause, Play, Plus, RotateCcw, SkipForward } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";

import type { DateString } from "@/api/types.gen";
import { ChipsPicture } from "@/features/quick-add/chips";
import {
  chipsOfLine,
  describeExample,
  LINES,
  nextStill,
  taskOfLine,
  timeline,
} from "@/features/welcome/script";
import { useReducedMotion } from "@/lib/motion";
import type { Layout } from "@/lib/use-layout";
import { NoRowMenus } from "@/features/row-menu/row-menu";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { control } from "@/ui/control";
import { TaskRow } from "@/ui/task-row";
import { VisuallyHidden } from "@/ui/visually-hidden";

const noop = () => {};

/**
 * The introduction's example (web design 5, "A first visit"): a copy of
 * quick add in a frame captioned "An example", into which a few lines are
 * typed a key at a time, each chip appearing as quick add would show it,
 * read by the app's own parser against a made-up account and the person's
 * today (script.ts); each line, once typed, is added, the field empties
 * and its row, the app's own, appears in the list under it. It plays once,
 * from an empty field to the three lines added, and stops there.
 *
 * It is a picture: hidden from assistive technology and inert, so nothing
 * in it can be focused or pressed, and the person's own quick add is never
 * touched. A screen reader hears one description of the whole (in the
 * figure, visually hidden) and none of its typing. Its controls are real
 * buttons, outside the picture: Pause and Play (WCAG 2.2.2), Next, which
 * shows the next line typed whole, or the end, and stops, and Replay.
 *
 * With reduced motion it does not start by itself: it shows the first line
 * typed whole, with its chips, stopped; Play then types it as it would,
 * with nothing fading or sliding (index.css's reduce block, motion-safe:).
 */
export function Demo({ today, layout }: { today: DateString; layout: Layout }) {
  const phone = layout === "phone";
  const reduced = useReducedMotion();
  const tl = useMemo(() => timeline(today), [today]);
  const last = tl.steps.length - 1;
  const [at, setAt] = useState(() => (reduced ? tl.stills[0] : 0));
  const [playing, setPlaying] = useState(() => !reduced);
  const running = playing && at < last;
  // While it plays, the clock's time at the run's start: each moment is
  // shown at its own time after it, so that no delay in showing one (a busy
  // page, a slow render) puts off every one after. Anchored afresh at each
  // Play.
  const origin = useRef<number | null>(null);
  useEffect(() => {
    if (!running) return;
    origin.current ??= Date.now() - tl.steps[at].at;
    const wait = origin.current + tl.steps[at + 1].at - Date.now();
    const timer = setTimeout(() => setAt(at + 1), Math.max(0, wait));
    return () => clearTimeout(timer);
  }, [running, at, tl]);

  const { text, added, line } = tl.steps[at].frame;
  const chips = useMemo(() => chipsOfLine(text, today), [text, today]);
  const rows = useMemo(() => LINES.map((_, i) => taskOfLine(i, today)), [today]);
  const description = useMemo(() => describeExample(today), [today]);
  // Newest first, as a list shows what was just added at its top.
  const shown = rows.slice(0, added).reverse();
  // The row just added keeps a just-changed row's ground until the next
  // line begins.
  const fresh = added > 0 && running && text === "";

  const play = () => {
    origin.current = null;
    if (at >= last) setAt(0);
    setPlaying(true);
  };
  const stop = () => {
    origin.current = null;
    setPlaying(false);
  };
  const controlSize = phone ? "phone" : "desktop";

  return (
    // Named in words, not by its caption, which is styled in capitals,
    // and which Chrome would name it by as shown ("AN EXAMPLE").
    <figure
      aria-label="An example"
      className="flex min-w-0 flex-col gap-3 rounded-lg border border-line p-3 md:p-4"
    >
      <figcaption className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
        <span className="text-small font-semibold tracking-[0.08em] text-muted uppercase">
          An example
        </span>
        <span className="-mr-2 flex flex-wrap items-center">
          <Button
            variant="ghost"
            size={controlSize}
            aria-label={running ? "Pause the example" : "Play the example"}
            onClick={running ? stop : play}
            className="text-muted hover:text-fg"
          >
            {running ? (
              <Pause aria-hidden="true" size={14} />
            ) : (
              <Play aria-hidden="true" size={14} />
            )}
            {running ? "Pause" : "Play"}
          </Button>
          <Button
            variant="ghost"
            size={controlSize}
            aria-label="Next example"
            onClick={() => {
              stop();
              setAt(nextStill(tl, at));
            }}
            className="text-muted hover:text-fg"
          >
            <SkipForward aria-hidden="true" size={14} />
            Next
          </Button>
          <Button
            variant="ghost"
            size={controlSize}
            aria-label="Replay the example"
            onClick={() => {
              origin.current = null;
              setAt(0);
              setPlaying(true);
            }}
            className="text-muted hover:text-fg"
          >
            <RotateCcw aria-hidden="true" size={14} />
            Replay
          </Button>
        </span>
      </figcaption>
      <VisuallyHidden asChild>
        <p>{description}</p>
      </VisuallyHidden>
      <div aria-hidden="true" inert className="flex min-w-0 flex-col gap-3 select-none">
        {phone ? (
          <div className="flex flex-col gap-3">
            <div className={cn(control, "flex min-h-11 w-full items-center px-3")}>
              <Typed text={text} />
            </div>
            <div className="min-h-[52px]">
              <ChipsPicture chips={chips} phone inline={false} />
            </div>
          </div>
        ) : (
          <div className="rounded-lg border border-line bg-raised">
            <div className="flex items-center gap-2.5 px-3 py-[11px]">
              <Plus size={16} className="shrink-0 text-muted" />
              <Typed text={text} />
            </div>
            <div className="min-h-[34px]">
              <ChipsPicture chips={chips} phone={false} inline />
            </div>
          </div>
        )}
        <p className="text-meta text-muted">{LINES[line].lesson}</p>
        <NoRowMenus>
          <ul className={cn("flex flex-col", phone ? "min-h-[212px]" : "min-h-[156px]")}>
            {shown.map((task, i) => (
              <TaskRow
                key={task.id}
                task={task}
                today={today}
                layout={layout}
                advanced={fresh && i === 0}
                onComplete={noop}
              />
            ))}
          </ul>
        </NoRowMenus>
      </div>
    </figure>
  );
}

/**
 * The example's field: its text and a caret after it, one line; a line
 * longer than the field keeps its end, where the caret is, in view, its
 * start going off the left edge as a field's does. Empty, quick add's
 * placeholder.
 */
function Typed({ text }: { text: string }) {
  return (
    // Right to left, its line overflows at its left; its text runs left to
    // right within it, and a short one sits at the left.
    <div
      dir="rtl"
      className="min-w-0 flex-1 overflow-hidden text-left text-[15px] whitespace-nowrap"
    >
      <span dir="ltr">
        {text}
        <span className="ml-px inline-block h-[1.15em] w-px translate-y-[0.2em] bg-fg" />
        {text === "" ? <span className="text-muted">Add a task</span> : null}
      </span>
    </div>
  );
}
