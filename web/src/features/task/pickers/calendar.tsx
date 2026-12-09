import { ChevronLeft, ChevronRight } from "lucide-react";
import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";

import type { DateString } from "@/api/types.gen";
import type { FieldLayout } from "@/features/task/fields/field-row";
import {
  clampDate,
  dayName,
  monthOf,
  monthTitle,
  monthWeeks,
  moveDays,
  moveMonths,
  WEEKDAY_NAMES,
  weekdaysFrom,
  weekEdge,
  weekStart,
} from "@/lib/calendar";
import { FIRST_DATE, LAST_DATE } from "@/lib/repeat";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

export type CalendarProps = {
  /** What the days are chosen for ("Due date"): the grid's name, with its month. */
  label: string;
  /** The date the task has: marked chosen. */
  chosen: DateString | null;
  /** The account's today: marked, and where the calendar opens without a chosen date. */
  today: DateString;
  onChoose(date: DateString): void;
  layout: FieldLayout;
  /** Focus goes to the day in the Tab order as it is shown (the picker opens on it). */
  focusDay?: boolean;
};

/**
 * A month of days to choose one from, the app's own (no package): the
 * date grid of the ARIA practices' date picker. The month's name between
 * Previous month and Next month; under it a grid, a column for each
 * weekday from the first of the locale's week (weekStart), each day a
 * button named in full ("Tuesday 15 December 2026"), today marked
 * (aria-current="date", and drawn so), the chosen day selected (and
 * drawn filled), days outside FIRST_DATE to LAST_DATE disabled, as the
 * server refuses them. One day is in the Tab order at a time: the
 * arrows move a day or a week, Home and End to the week's ends, Page Up
 * and Page Down a month (with Shift a year), into the next month when they
 * cross it; Enter or Space chooses.
 */
export function Calendar({ label, chosen, today, onChoose, layout, focusDay }: CalendarProps) {
  const id = useId();
  const first = useState(() => weekStart())[0];
  const [focused, setFocused] = useState(() => clampDate(chosen ?? today, FIRST_DATE, LAST_DATE));
  const [month, setMonth] = useState(() => monthOf(focused));
  const grid = useRef<HTMLTableElement>(null);
  // The keys moved the day: focus follows it once it is drawn.
  const follow = useRef(focusDay === true);
  useEffect(() => {
    if (!follow.current) return;
    follow.current = false;
    grid.current?.querySelector<HTMLButtonElement>("button[tabindex='0']")?.focus();
  });

  const go = (date: DateString) => {
    const next = clampDate(date, FIRST_DATE, LAST_DATE);
    setFocused(next);
    setMonth(monthOf(next));
  };

  const onKeyDown = (e: KeyboardEvent) => {
    const keys: Record<string, () => DateString> = {
      ArrowLeft: () => moveDays(focused, -1),
      ArrowRight: () => moveDays(focused, 1),
      ArrowUp: () => moveDays(focused, -7),
      ArrowDown: () => moveDays(focused, 7),
      Home: () => weekEdge(focused, first, "start"),
      End: () => weekEdge(focused, first, "end"),
      PageUp: () => moveMonths(focused, e.shiftKey ? -12 : -1),
      PageDown: () => moveMonths(focused, e.shiftKey ? 12 : 1),
    };
    const to = keys[e.key];
    if (to === undefined) return;
    e.preventDefault();
    follow.current = true;
    go(to());
  };

  // The header's buttons move the month shown, and the day in the Tab
  // order with it, but leave focus on themselves.
  const turn = (by: number) => go(moveMonths(focused, by));
  const firstMonth = monthOf(FIRST_DATE);
  const lastMonth = monthOf(LAST_DATE);
  const atStart = month.year === firstMonth.year && month.month === firstMonth.month;
  const atEnd = month.year === lastMonth.year && month.month === lastMonth.month;

  const phone = layout === "phone";
  const cell = phone ? "size-11" : "size-8";
  const title = `${id}-title`;
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center justify-between gap-2">
        <Button
          variant="icon"
          size={layout}
          aria-label="Previous month"
          disabled={atStart}
          onClick={() => turn(-1)}
        >
          <ChevronLeft aria-hidden="true" size={phone ? 20 : 16} />
        </Button>
        <h3 id={title} aria-live="polite" className="font-semibold">
          {monthTitle(month)}
        </h3>
        <Button
          variant="icon"
          size={layout}
          aria-label="Next month"
          disabled={atEnd}
          onClick={() => turn(1)}
        >
          <ChevronRight aria-hidden="true" size={phone ? 20 : 16} />
        </Button>
      </div>
      <table
        ref={grid}
        role="grid"
        aria-label={`${label}, ${monthTitle(month)}`}
        onKeyDown={onKeyDown}
        className="mx-auto border-separate border-spacing-0.5"
      >
        <thead>
          <tr>
            {weekdaysFrom(first).map((d) => (
              <th
                key={d}
                scope="col"
                abbr={WEEKDAY_NAMES[d - 1]}
                className={cn(cell, "text-center text-small font-normal text-muted")}
              >
                {WEEKDAY_NAMES[d - 1]!.slice(0, 2)}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {monthWeeks(month, first).map((week, w) => (
            <tr key={w}>
              {week.map((date, i) =>
                date === null ? (
                  <td key={i} />
                ) : (
                  <td key={date} aria-selected={date === chosen} className="p-0">
                    <button
                      type="button"
                      tabIndex={date === focused ? 0 : -1}
                      aria-label={dayName(date)}
                      aria-current={date === today ? "date" : undefined}
                      disabled={date < FIRST_DATE || date > LAST_DATE}
                      onClick={() => {
                        setFocused(date);
                        onChoose(date);
                      }}
                      className={cn(
                        cell,
                        "rounded-md text-center tabular-nums",
                        "disabled:cursor-not-allowed disabled:opacity-40",
                        date === chosen
                          ? "bg-inverse font-semibold text-on-inverse"
                          : "text-fg mouse-hover:bg-chip",
                        // Today: ringed and bold, not marked by colour alone.
                        date === today &&
                          date !== chosen &&
                          "border border-line-strong font-semibold",
                      )}
                    >
                      {Number(date.slice(8))}
                    </button>
                  </td>
                ),
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
