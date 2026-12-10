import { useEffect, useState, type ReactNode } from "react";

import type { Layout } from "@/lib/use-layout";
import { cn } from "@/ui/cn";
import { rowSheet } from "@/ui/surface";
import { sectionHeadingRoom, sectionHeadingText } from "@/ui/section-heading";

/**
 * Skeletons: the shapes of what is on its way, drawn where it will land so
 * that nothing moves when it does. One
 * look for all of them, the placeholder bars' (bg-chip, a small radius),
 * breathing only where motion is welcome (motion-safe), still otherwise.
 *
 * A region that waits for data is one Skeleton: busy, its shapes hidden
 * from assistive technology and holding nothing focusable, and one polite
 * status that says what is loading. Nothing of it shows for the first
 * BLINK_MS: an answer that comes sooner replaces it before it was ever
 * seen, so a quick screen never flashes grey. Its room is kept all the
 * while (visibility, never display), and no data waits for it.
 */

/** How long a skeleton stays unseen: an answer within it never shows one. */
export const BLINK_MS = 150;

/** False until BLINK_MS after the component first rendered. */
export function useBlinkPassed(): boolean {
  const [passed, setPassed] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setPassed(true), BLINK_MS);
    return () => clearTimeout(timer);
  }, []);
  return passed;
}

/**
 * A region waiting for data: busy, its status (label, said once the blink
 * has passed, politely) and its shapes, which take className.
 */
export function Skeleton({
  label = "Loading…",
  className,
  children,
  testId,
}: {
  label?: string;
  className?: string;
  children: ReactNode;
  testId?: string;
}) {
  const shown = useBlinkPassed();
  return (
    <div data-skeleton="" data-testid={testId} data-shown={shown ? "" : undefined} aria-busy="true">
      {/* Mounted empty, so that the words are heard as they arrive. */}
      <span role="status" className="sr-only">
        {shown ? label : ""}
      </span>
      <div aria-hidden="true" className={cn(className, !shown && "invisible")}>
        {children}
      </div>
    </div>
  );
}

/** The bar every skeleton is made of: give it its size. */
export function Bar({ className }: { className?: string }) {
  return (
    <span
      data-placeholder=""
      className={cn("block rounded-sm bg-chip motion-safe:animate-skeleton", className)}
    />
  );
}

/**
 * A bar standing for a line of text: in a line box of textClass, so that
 * it is exactly as tall as the text it stands for, whatever its font.
 */
export function TextBar({ textClass, width }: { textClass?: string; width: string }) {
  return (
    <span className={cn("block", textClass)}>
      <span
        data-placeholder=""
        className={cn(
          "inline-block h-[0.75em] rounded-sm bg-chip align-[-0.05em] motion-safe:animate-skeleton",
          width,
        )}
      />
      {/* A zero-width space gives the line its text's height. */}
      {"​"}
    </span>
  );
}

/** A row's widths, varied so that the rows read as rows of words. */
const ROW_WIDTHS = ["w-[52%]", "w-[38%]", "w-[64%]", "w-[45%]", "w-[30%]", "w-[58%]"];

/**
 * Rows as TaskRow draws them: the rule above, the check's circle and the
 * title's line, at a row's height on each layout.
 */
export function SkeletonRows({ layout, count }: { layout: Layout; count: number }) {
  const phone = layout === "phone";
  return (
    <ul className={rowSheet}>
      {Array.from({ length: count }, (_, i) => (
        <li
          key={i}
          className={cn(
            "flex items-center border-t border-line first:border-t-0",
            phone ? "min-h-[60px] gap-3 px-4" : "min-h-12 gap-3 py-1.5 pr-2.5 pl-4",
          )}
        >
          <span
            className={cn(
              "flex shrink-0 items-center justify-center",
              phone ? "size-11 -ml-[9.5px]" : "size-6 -m-px",
            )}
          >
            <span
              className={cn(
                "rounded-lg border-2 border-line-strong",
                phone ? "size-[25px]" : "size-[22px]",
              )}
            />
          </span>
          <Bar className={cn("h-3", ROW_WIDTHS[i % ROW_WIDTHS.length])} />
        </li>
      ))}
    </ul>
  );
}

/**
 * A section's heading line as Section draws them (section.tsx), the room
 * under it, then rows. The query's icon on the heading's line is not
 * drawn: it is no taller than the line's words.
 */
export function SkeletonSection({
  layout,
  rows,
  heading = "w-20",
}: {
  layout: Layout;
  rows: number;
  heading?: string;
}) {
  return (
    <div className="flex flex-col">
      <span className={cn("block", sectionHeadingRoom(layout))}>
        <TextBar textClass={sectionHeadingText} width={heading} />
      </span>
      <SkeletonRows layout={layout} count={rows} />
    </div>
  );
}

/**
 * A screen of sections waiting for them (the Overview, Today, Upcoming, a
 * project's): two sections' headings and rows, spaced as the
 * sections are, the first heading where the first section's will be.
 */
export function SkeletonSections({
  layout,
  label = "Loading your tasks…",
  testId,
}: {
  layout: Layout;
  label?: string;
  testId?: string;
}) {
  return (
    <Skeleton
      label={label}
      testId={testId}
      className={cn("flex flex-col", layout === "phone" ? "gap-[22px]" : "gap-[30px]")}
    >
      <SkeletonSection layout={layout} rows={3} heading="w-16" />
      <SkeletonSection layout={layout} rows={4} heading="w-24" />
    </Skeleton>
  );
}
