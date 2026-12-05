import { Check } from "lucide-react";

import { cn } from "@/ui/cn";

export type RoundCheckSize = "row" | "phone-row" | "panel" | "phone-panel";

export type RoundCheckProps = {
  checked: boolean;
  /** The accessible name, such as "Complete Pay rent". */
  label: string;
  onChange(next: boolean): void;
  size: RoundCheckSize;
  disabled?: boolean;
  /**
   * Shown as it is and not changed by a press, though it keeps its place in
   * the tab order (aria-readonly): a row's task already completed, which
   * only the panel's Reopen, or an Undo, takes back.
   */
  readOnly?: boolean;
};

// The circle's size, and the button around it: on a phone a 44 px target,
// the circle centred in it.
const circle: Record<RoundCheckSize, string> = {
  row: "size-[18px]",
  "phone-row": "size-[21px]",
  panel: "size-[22px]",
  "phone-panel": "size-[24px]",
};
// On desktop a target of 24 px (WCAG 2.5.8), the circle centred in it, and
// a negative margin, so the row and the panel lay out as they did around
// the circle alone.
const target: Record<RoundCheckSize, string> = {
  row: "size-6 -m-[3px]",
  "phone-row": "size-11 -ml-3",
  panel: "size-6 -mx-px mt-[2px] -mb-px",
  "phone-panel": "size-11",
};

/**
 * The round checkbox that completes a task: a real button with the
 * checkbox role, so it is reached by Tab and toggled by Space or Enter. The
 * ring is muted (3:1 or more on every background); checked, the circle is
 * filled fg with an on-inverse check.
 */
export function RoundCheck({
  checked,
  label,
  onChange,
  size,
  disabled,
  readOnly,
}: RoundCheckProps) {
  return (
    <button
      type="button"
      role="checkbox"
      aria-checked={checked}
      aria-label={label}
      aria-readonly={readOnly || undefined}
      disabled={disabled}
      onClick={() => {
        if (!readOnly) onChange(!checked);
      }}
      className={cn(
        "inline-flex shrink-0 items-center justify-center rounded-full",
        "disabled:cursor-not-allowed disabled:opacity-60",
        readOnly && "cursor-default",
        target[size],
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "flex items-center justify-center rounded-full border-[1.5px] border-muted",
          "transition-colors duration-150",
          circle[size],
          checked && "border-fg bg-fg text-on-inverse",
        )}
      >
        {checked && <Check aria-hidden="true" className="size-[70%]" strokeWidth={3} />}
      </span>
    </button>
  );
}
