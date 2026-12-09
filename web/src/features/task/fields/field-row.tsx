import type { LucideIcon } from "lucide-react";
import { ChevronRight } from "lucide-react";
import {
  useEffect,
  useId,
  useRef,
  type ComponentProps,
  type ReactNode,
  type RefObject,
} from "react";

import { escapeUsed } from "@/features/task/escape";
import { Picker, type PickerProps } from "@/features/task/pickers/picker";
import { cn } from "@/ui/cn";

export type FieldLayout = "desktop" | "phone";

/** The ids an editor's controls use: labelled by the row's label, described by its message. */
export type FieldIds = {
  labelId: string;
  /** The message under the row; undefined while there is none. */
  errorId: string | undefined;
};

export type FieldRowProps = {
  /** The row's icon, before its label. */
  icon: LucideIcon;
  label: string;
  layout: FieldLayout;
  /** What the row shows when not editing. */
  value?: ReactNode;
  /** Small words after the value, on its line ("on schedule"), shown only. */
  aside?: ReactNode;
  /** value is the row's empty state ("None", "Add a label"), drawn muted. */
  empty?: boolean;
  /** value in words, for the button's name, "<label>: <valueText>, change". */
  valueText?: string;
  /** The button's whole name, in place of "<label>: <valueText>, change". */
  name?: string;
  /**
   * Opens the editor. Without it the row has no button: it shows its
   * children or its value as text.
   */
  onEdit?(): void;
  editing?: boolean;
  /** Escape in the editor: the edit is cancelled and focus goes back to the value. */
  onCancel?(): void;
  /** A message for the row (the server's refusal, or why nothing was sent), shown under it and read out. */
  error?: string;
  /** The editor while editing, or the row's control; given the ids its controls use. */
  children?(ids: FieldIds): ReactNode;
  /** The value's button, for a caller that gives focus back to it (a dialog the editor opened). */
  valueRef?: RefObject<HTMLButtonElement | null>;
  /** More of the value button's own props: what it opens (aria-haspopup, aria-expanded). */
  buttonProps?: Omit<ComponentProps<"button">, "ref" | "onClick" | "children" | "className">;
  /**
   * The picker the value opens (features/task/pickers/picker.tsx), named
   * by the row's label unless it says otherwise: in place of onEdit and an
   * editor in the row.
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
 * One row of the task panel's fields: its icon,
 * its label, then the value as a button named "<label>: <value>, change"
 * that opens the row's editor, labelled by the row's label. The label and
 * the value's first line share one baseline, and the icon is centred on
 * that line. A message sits under the value (role="alert"), and the value or
 * the editor's controls are described by it. Escape in the editor cancels
 * the edit without closing the panel.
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
  name,
  onEdit,
  editing = false,
  onCancel,
  error,
  children,
  valueRef: givenValueRef,
  buttonProps,
  picker,
}: FieldRowProps) {
  const id = useId();
  // While a picker is open the rest of the page is hidden from assistive
  // technology (it is modal): a message waits under the row until it closes.
  const message = picker?.open ? undefined : error;
  const ids: FieldIds = { labelId: `${id}-label`, errorId: message ? `${id}-error` : undefined };
  const ownValueRef = useRef<HTMLButtonElement>(null);
  const valueRef = givenValueRef ?? ownValueRef;
  const editorRef = useRef<HTMLDivElement>(null);
  useEditorFocus(onEdit !== undefined && editing, valueRef, editorRef);

  const phone = layout === "phone";
  const words = valueText ?? (typeof value === "string" ? value : label);
  const shown = <ValueWords value={value} aside={aside} empty={empty} layout={layout} />;
  let body: ReactNode;
  if (onEdit && editing && children) {
    body = (
      // Escape cancels from any of the editor's controls, unless a dialog
      // above used it (escape.ts). The listener only hears keys bubbling
      // from those real controls; the wrapper takes no focus and does
      // nothing else.
      // eslint-disable-next-line jsx-a11y/no-static-element-interactions
      <div
        ref={editorRef}
        className="flex w-full min-w-0 flex-col items-start gap-2"
        onKeyDown={(e) => {
          if (e.key !== "Escape" || escapeUsed(e) || !onCancel) return;
          e.preventDefault();
          e.stopPropagation();
          onCancel();
        }}
      >
        {children(ids)}
      </div>
    );
  } else if (onEdit || picker) {
    const button = (
      <button
        ref={valueRef}
        type="button"
        aria-label={name ?? `${label}: ${words}, change`}
        aria-describedby={ids.errorId}
        {...buttonProps}
        onClick={onEdit}
        className={valueButtonClass(layout)}
      >
        <ValueInside layout={layout}>{shown}</ValueInside>
      </button>
    );
    body = picker ? (
      <Picker {...picker} title={picker.title ?? label} layout={layout} trigger={button} />
    ) : (
      button
    );
  } else if (children) {
    body = children(ids);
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
      <span id={ids.labelId} className="whitespace-nowrap text-muted">
        {label}
      </span>
      <div className={cn("flex min-w-0 flex-col gap-1", phone ? "items-stretch" : "items-start")}>
        {body}
        {message && (
          <p id={ids.errorId} role="alert" className="text-small text-warn">
            {message}
          </p>
        )}
      </div>
    </div>
  );
}
