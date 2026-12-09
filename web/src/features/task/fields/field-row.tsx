import type { LucideIcon } from "lucide-react";
import { ChevronRight } from "lucide-react";
import { useEffect, useId, useRef, type ReactNode, type RefObject } from "react";

import { Picker, type PickerProps } from "@/features/task/pickers/picker";
import { cn } from "@/ui/cn";

export type FieldLayout = "desktop" | "phone";

export type FieldRowProps = {
  /** The row's icon, before its label. */
  icon: LucideIcon;
  label: string;
  layout: FieldLayout;
  /** What the row shows. */
  value?: ReactNode;
  /** Small words after the value, on its line ("on schedule"), shown only. */
  aside?: ReactNode;
  /** value is the row's empty state ("None", "Add a label"), drawn muted. */
  empty?: boolean;
  /** value in words, for the button's name, "<label>: <valueText>[, <aside>], change". */
  valueText?: string;
  /** The button's whole name, in place of "<label>: <valueText>, change". */
  name?: string;
  /** A message for the row (the server's refusal, or why nothing was sent), shown under it and read out. */
  error?: string;
  /** The value's button, for a caller that gives focus to it (a row that takes a pill's place). */
  valueRef?: RefObject<HTMLButtonElement | null>;
  /**
   * The picker the value opens (features/task/pickers/picker.tsx), named
   * by the row's label unless it says otherwise. Without it the row has no
   * button: it shows its value as text.
   */
  picker?: Omit<PickerProps, "layout" | "trigger" | "title"> & { title?: string };
};

/** The selector of what an editor's first control may be. */
const FOCUSABLE =
  "input:not([disabled]), select:not([disabled]), textarea:not([disabled]), button:not([disabled])";

/**
 * Focus for an editor that takes the place of a value: on its first
 * control when it opens, and back on the value when it closes, unless
 * focus has already gone somewhere else on purpose (a click elsewhere
 * saved it). An editor open from the start (a draft restored) takes no
 * focus.
 */
export function useEditorFocus(
  editing: boolean,
  value: RefObject<HTMLElement | null>,
  editor: RefObject<HTMLElement | null>,
): void {
  const was = useRef(editing);
  useEffect(() => {
    if (editing && !was.current) {
      editor.current?.querySelector<HTMLElement>(FOCUSABLE)?.focus();
    } else if (!editing && was.current) {
      const active = document.activeElement;
      if (active === null || active === document.body) value.current?.focus();
    }
    was.current = editing;
  }, [editing, value, editor]);
}

/**
 * A box one line of the text beside it tall, holding a mark (a row's icon,
 * a phone's chevron) centred on that line. Its zero-width space gives it
 * the line's baseline, so that in a row aligned by baseline it sits on the
 * first line of the text beside it, however that text wraps.
 */
export function LineMark({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn("flex h-[1lh] shrink-0 items-center justify-center", className)}
    >
      {"​"}
      {children}
    </span>
  );
}

/**
 * The rows' columns, which every row of both groups shares, so that their
 * values start at one left edge: the icon, then the label, wide enough for
 * the longest, "When overdue" (96.4 px at the desktop's 14 px, 103.3 px at
 * a phone's 15 px), on one line, then the value.
 */
export const rowGrid: Record<FieldLayout, string> = {
  desktop: "grid grid-cols-[16px_100px_minmax(0,1fr)] items-baseline gap-x-2.5",
  phone: "grid grid-cols-[18px_108px_minmax(0,1fr)] items-baseline gap-x-3",
};

/** A row's icon, at its layout's size. */
export function RowIcon({ icon: Icon, layout }: { icon: LucideIcon; layout: FieldLayout }) {
  return (
    <LineMark className="text-muted">
      <Icon size={layout === "phone" ? 18 : 15} />
    </LineMark>
  );
}

/** A value and its aside, beside it on desktop and under it on a phone. */
export function ValueWords({
  value,
  aside,
  empty = false,
  layout,
}: {
  value: ReactNode;
  aside?: ReactNode;
  empty?: boolean;
  layout: FieldLayout;
}) {
  // On a phone the aside has its own line under the value: the column is
  // about 184 px beside the chevron, too narrow for most rules and their
  // mode together, and one rule for every row keeps them alike. On desktop
  // it follows the value, and wraps under it only when it must.
  return (
    <span
      className={cn(
        "flex min-w-0",
        layout === "phone" ? "flex-col items-start" : "flex-wrap items-baseline gap-x-2 gap-y-0.5",
      )}
    >
      <span className={cn("min-w-0 [overflow-wrap:anywhere]", empty ? "text-muted" : "text-fg")}>
        {value}
      </span>
      {/* A space between the two words, which a flex box does not draw:
          read as one string (a name's visible text) they are apart. */}{" "}
      {aside !== undefined && aside !== null && aside !== "" && (
        <span className="text-meta text-muted">{aside}</span>
      )}
    </span>
  );
}

/**
 * A value's button's look: on desktop the chip's ground under a mouse or
 * the keyboard's focus, or while what it opens is open, drawn in its own
 * padding, so that its words stay on the column's edge and nothing moves;
 * on a phone a 44 px target across the row.
 */
export function valueButtonClass(layout: FieldLayout): string {
  return layout === "phone"
    ? "flex min-h-11 w-full min-w-0 items-center rounded-md py-1.5 text-left"
    : cn(
        "-mx-2 min-w-0 rounded-md px-2 py-1 text-left",
        "mouse-hover:bg-chip focus-visible:bg-chip aria-expanded:bg-chip",
      );
}

/** What a value's button holds: its words, and on a phone the chevron at its end, on the first line. */
export function ValueInside({ layout, children }: { layout: FieldLayout; children: ReactNode }) {
  if (layout !== "phone") return children;
  return (
    <span className="flex min-w-0 flex-1 items-baseline gap-2">
      <span className="min-w-0 flex-1">{children}</span>
      <LineMark className="w-4 text-muted">
        <ChevronRight size={16} />
      </LineMark>
    </span>
  );
}

/**
 * One row of the task panel's fields: its icon, its label, then the value
 * as a button named "<label>: <value>, change" that opens the row's
 * picker. The label and the value's first line share one baseline, and
 * the icon is centred on that line. A message sits under the value
 * (role="alert"), and the value is described by it.
 *
 * Every row has the same columns (rowGrid). On desktop the value shows the
 * chip's ground under a mouse or the keyboard's focus (valueButtonClass);
 * on a phone each row is at least 48 px with a rule under it, its value a
 * 44 px target ending in a chevron.
 */
export function FieldRow({
  icon,
  label,
  layout,
  value,
  aside,
  empty = false,
  valueText,
  error,
  valueRef,
  picker,
}: FieldRowProps) {
  const id = useId();
  // While a picker is open the rest of the page is hidden from assistive
  // technology (it is modal): a message waits under the row until it closes.
  const message = picker?.open ? undefined : error;
  const errorId = message ? `${id}-error` : undefined;

  const phone = layout === "phone";
  // The name says what is shown, the aside too, in order: a name that holds
  // the button's visible text (WCAG 2.5.3).
  const words = [valueText ?? (typeof value === "string" ? value : label)];
  if (typeof aside === "string" && aside !== "") words.push(aside);
  const shown = <ValueWords value={value} aside={aside} empty={empty} layout={layout} />;
  let body: ReactNode;
  if (picker) {
    body = (
      <Picker
        {...picker}
        title={picker.title ?? label}
        layout={layout}
        trigger={
          <button
            ref={valueRef}
            type="button"
            aria-label={`${label}: ${words.join(", ")}, change`}
            aria-describedby={errorId}
            className={valueButtonClass(layout)}
          >
            <ValueInside layout={layout}>{shown}</ValueInside>
          </button>
        }
      />
    );
  } else {
    // Text with no button sits where a button's words do.
    body = <span className={phone ? "py-3" : "py-1"}>{shown}</span>;
  }

  return (
    <div
      className={cn(
        rowGrid[layout],
        // 32 px on desktop, a value's button and the padding around it; at
        // least 48 px on a phone, its 44 px target and the same.
        phone ? "min-h-12 border-b border-line py-0.5" : "py-0.5",
      )}
    >
      <RowIcon icon={icon} layout={layout} />
      <span className="whitespace-nowrap text-muted">{label}</span>
      <div className={cn("flex min-w-0 flex-col gap-1", phone ? "items-stretch" : "items-start")}>
        {body}
        {message && (
          <p id={errorId} role="alert" className="text-small text-warn">
            {message}
          </p>
        )}
      </div>
    </div>
  );
}
