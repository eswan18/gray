import { useEffect, useId, useRef, type ReactNode, type RefObject } from "react";

import { escapeUsed } from "@/features/task/escape";
import { cn } from "@/ui/cn";
import { control, controlHeight } from "@/ui/control";

export type FieldLayout = "desktop" | "phone";

/** The ids an editor's controls use: labelled by the row's label, described by its message. */
export type FieldIds = {
  labelId: string;
  /** The message under the row; undefined while there is none. */
  errorId: string | undefined;
};

export type FieldRowProps = {
  label: string;
  layout: FieldLayout;
  /** What the row shows when not editing. */
  value?: ReactNode;
  /** value in words, for the button's name, "<label>: <valueText>, change". */
  valueText?: string;
  /**
   * Opens the editor. Without it the row has no button: it shows its
   * children, a control that is always there (Priority), or else its value
   * as text (When overdue).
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

const rowClass: Record<FieldLayout, string> = {
  desktop: "grid grid-cols-[104px_minmax(0,1fr)] items-baseline gap-x-3",
  phone: "flex min-h-12 items-center gap-3 border-b border-line py-2",
};
const labelClass: Record<FieldLayout, string> = {
  desktop: "text-muted",
  // "When overdue" is 103.3 px at a phone's 15 px; any wider, and a
  // repeat's "Next date" no longer fits beside its select.
  phone: "w-26 shrink-0 whitespace-nowrap text-muted",
};

/** A one-line control's look while being edited (ui/control.ts): the app's field box, at the height of the buttons beside it. */
export const controlClass = cn(control, controlHeight);

/**
 * One row of the task panel's fields (web design 6, "Edit"): the label,
 * then the value as a button named "<label>: <value>, change" that opens
 * the row's editor in its place, labelled by the row's label. A message
 * sits under the row (role="alert"), and the value or the editor's
 * controls are described by it. Escape in the editor cancels the edit
 * without closing the panel. On desktop the rows are a grid with a 104 px
 * label column; on a phone each is a row of at least 48 px with a rule
 * under it, and its value a 44 px target.
 */
export function FieldRow({
  label,
  layout,
  value,
  valueText,
  onEdit,
  editing = false,
  onCancel,
  error,
  children,
  valueRef: givenValueRef,
}: FieldRowProps) {
  const id = useId();
  const ids: FieldIds = { labelId: `${id}-label`, errorId: error ? `${id}-error` : undefined };
  const ownValueRef = useRef<HTMLButtonElement>(null);
  const valueRef = givenValueRef ?? ownValueRef;
  const editorRef = useRef<HTMLDivElement>(null);
  useEditorFocus(onEdit !== undefined && editing, valueRef, editorRef);

  const phone = layout === "phone";
  const words = valueText ?? (typeof value === "string" ? value : label);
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
  } else if (onEdit) {
    body = (
      <button
        ref={valueRef}
        type="button"
        aria-label={`${label}: ${words}, change`}
        aria-describedby={ids.errorId}
        onClick={onEdit}
        className={cn(
          "min-w-0 rounded-sm text-left text-fg [overflow-wrap:anywhere] hover:underline",
          phone && "min-h-11",
        )}
      >
        {value}
      </button>
    );
  } else if (children) {
    body = children(ids);
  } else {
    body = <span className="min-w-0 text-fg [overflow-wrap:anywhere]">{value}</span>;
  }

  return (
    // Editing, the label sits on the first line of the editor, level with
    // the words in its first control.
    <div className={cn(rowClass[layout], onEdit && editing && "items-baseline")}>
      <span id={ids.labelId} className={labelClass[layout]}>
        {label}
      </span>
      <div className="flex min-w-0 flex-1 flex-col items-start gap-1">
        {body}
        {error && (
          <p id={ids.errorId} role="alert" className="text-small text-warn">
            {error}
          </p>
        )}
      </div>
    </div>
  );
}
