import { useRef, type KeyboardEvent } from "react";

import type { FieldLayout } from "@/features/task/fields/field-row";
import { cn } from "@/ui/cn";

export type SegmentedProps<T extends string> = {
  /** The group's name ("Unit", "Next date"). */
  label: string;
  options: readonly { value: T; label: string }[];
  value: T;
  onChange(value: T): void;
  layout: FieldLayout;
  invalid?: boolean;
  describedBy?: string;
};

/**
 * A choice of a few, side by side in one frame, in a picker's form (the
 * repeat's unit and its next date): a radio group, the chosen drawn as the
 * weekday toggles' pressed ones are (inverse). One Tab stop, the chosen;
 * the arrows move and choose, as a radio group's do.
 */
export function Segmented<T extends string>({
  label,
  options,
  value,
  onChange,
  layout,
  invalid,
  describedBy,
}: SegmentedProps<T>) {
  const buttons = useRef<(HTMLButtonElement | null)[]>([]);
  const at = Math.max(
    0,
    options.findIndex((o) => o.value === value),
  );
  const onKeyDown = (e: KeyboardEvent) => {
    const by =
      e.key === "ArrowRight" || e.key === "ArrowDown"
        ? 1
        : e.key === "ArrowLeft" || e.key === "ArrowUp"
          ? -1
          : 0;
    if (by === 0) return;
    e.preventDefault();
    const next = (at + by + options.length) % options.length;
    onChange(options[next]!.value);
    buttons.current[next]?.focus();
  };
  const phone = layout === "phone";
  return (
    <div
      role="radiogroup"
      aria-label={label}
      aria-invalid={invalid ? true : undefined}
      aria-describedby={describedBy}
      className={cn(
        "inline-flex rounded-md border border-control bg-raised p-0.5",
        invalid && "border-warn",
      )}
    >
      {options.map((o, i) => {
        const checked = i === at;
        return (
          <button
            key={o.value}
            ref={(el) => void (buttons.current[i] = el)}
            type="button"
            role="radio"
            aria-checked={checked}
            tabIndex={checked ? 0 : -1}
            onClick={() => onChange(o.value)}
            onKeyDown={onKeyDown}
            className={cn(
              "inline-flex items-center justify-center rounded-[5px] px-2.5 whitespace-nowrap",
              phone ? "min-h-11" : "h-7",
              checked ? "bg-inverse text-on-inverse" : "text-fg hover:bg-chip",
            )}
          >
            {o.label}
          </button>
        );
      })}
    </div>
  );
}
