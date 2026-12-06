import * as Dialog from "@radix-ui/react-dialog";
import * as Popover from "@radix-ui/react-popover";
import { Check, X } from "lucide-react";
import type { CSSProperties } from "react";
import { createPortal } from "react-dom";

import type { DateString, Task, TaskPatch, User } from "@/api/types.gen";
import { useVisibleArea } from "@/features/phone/viewport";
import type { Box } from "@/features/row-menu/session";
import { DueField } from "@/features/task/fields/due-field";
import type { FieldLayout } from "@/features/task/fields/field-row";
import { OverdueField, RepeatField } from "@/features/task/fields/repeat-field";
import { addDays, formatDate } from "@/lib/dates";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { popover, scrim } from "@/ui/surface";

/** The least room the sheet leaves above itself (the add sheet's). */
const SHEET_TOP_GAP = 24;

export type DueLayerProps = {
  open: boolean;
  onClose(): void;
  /** The task as the menu shows it. */
  task: Task;
  me: User;
  /** The account's date, as the row read it: what the quick dates count from. */
  today: DateString;
  layout: FieldLayout;
  /** The task's row, where the desktop's popover hangs from; null until it opens. */
  anchor: Box | null;
  /** A field's save (the panel's), which rejects with the server's refusal for the field to show. */
  save(patch: TaskPatch): Promise<unknown>;
  /** A quick date's, whose refusal is a toast, the editor having closed. */
  send(patch: TaskPatch): void;
  onCloseAutoFocus(e: Event): void;
};

/** The quick dates: today, tomorrow and a week on, counted from the account's today. */
export function quickDates(today: DateString): { label: string; date: DateString }[] {
  return [
    { label: "Today", date: today },
    { label: "Tomorrow", date: addDays(today, 1) },
    { label: "In a week", date: addDays(today, 7) },
  ];
}

/** The due date input of the editor open within el: where focus goes as it opens. */
function focusTheDate(el: Element | null) {
  el?.querySelector<HTMLInputElement>("input[type='date']")?.focus();
}

/**
 * "Due…" from a row's menu (web design 6, "Quick actions"): the panel's own
 * Due, Repeats and When overdue rows (DueField, RepeatField, OverdueField),
 * the Due row's editor open from the start with focus in its date, so that
 * nothing here is a second date or repeat editor; above them, the quick
 * dates, each a press: Today, Tomorrow and In a week, from the account's
 * today, each with its date; and No date, for a one-off task with one (a
 * repeating task needs a date, as the panel's Clear says). A quick date
 * sends and closes; the rows save as the panel's do, and stay, so that the
 * date and its repeat can both be changed; Done, Escape or a click outside
 * closes it, and focus goes back to the row. On desktop a popover under the
 * task's row, modal, named "Due date of “<title>”"; on a phone a sheet,
 * as the row's menu's is.
 */
export function DueLayer(props: DueLayerProps) {
  return props.layout === "phone" ? <DueSheet {...props} /> : <DuePopover {...props} />;
}

function Body({
  task,
  me,
  today,
  layout,
  save,
  onQuick,
}: Pick<DueLayerProps, "task" | "me" | "today" | "layout" | "save"> & {
  onQuick(patch: TaskPatch | null): void;
}) {
  const phone = layout === "phone";
  const repeating = task.rrule !== null;
  return (
    <>
      <div role="group" aria-label="Quick dates" className="flex flex-wrap gap-1.5">
        {quickDates(today).map((q) => (
          <Button
            key={q.label}
            variant="plain"
            size={layout}
            aria-pressed={task.due_date === q.date}
            onClick={() => onQuick(task.due_date === q.date ? null : { due_date: q.date })}
            className={cn("aria-pressed:border-inverse", !phone && "px-2.5 py-1")}
          >
            {/* The task's date now: marked by more than its border's colour. */}
            {task.due_date === q.date ? (
              <Check aria-hidden="true" size={14} className="shrink-0" />
            ) : null}
            {q.label} <span className="text-meta text-muted">{formatDate(q.date, today)}</span>
          </Button>
        ))}
        {!repeating && task.due_date !== null ? (
          <Button
            variant="plain"
            size={layout}
            onClick={() => onQuick({ due_date: null, due_time: null })}
            className={cn(!phone && "px-2.5 py-1")}
          >
            No date
          </Button>
        ) : null}
      </div>
      <div
        className={cn(
          "flex flex-col",
          phone ? "border-t border-line" : "gap-[10px] border-t border-line pt-3",
        )}
      >
        <DueField task={task} today={today} layout={layout} save={save} startEditing />
        <RepeatField task={task} me={me} onSave={save} layout={layout} />
        <OverdueField task={task} layout={layout} />
      </div>
    </>
  );
}

function DuePopover({
  open,
  onClose,
  task,
  me,
  today,
  layout,
  anchor,
  save,
  send,
  onCloseAutoFocus,
}: DueLayerProps) {
  const quick = (patch: TaskPatch | null) => {
    if (patch !== null) send(patch);
    onClose();
  };
  return (
    <Popover.Root
      open={open}
      onOpenChange={(o) => {
        if (!o) onClose();
      }}
      modal
    >
      {anchor !== null
        ? createPortal(
            <Popover.Anchor asChild>
              <span
                aria-hidden="true"
                data-row-menu-anchor=""
                style={{
                  position: "absolute",
                  left: anchor.left + window.scrollX,
                  top: anchor.top + window.scrollY,
                  width: anchor.width,
                  height: anchor.height,
                  pointerEvents: "none",
                }}
              />
            </Popover.Anchor>,
            document.body,
          )
        : null}
      <Popover.Portal>
        <Popover.Content
          aria-label={`Due date of “${task.title}”`}
          side="bottom"
          align="end"
          sideOffset={4}
          collisionPadding={16}
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            focusTheDate(e.currentTarget instanceof Element ? e.currentTarget : null);
          }}
          onCloseAutoFocus={onCloseAutoFocus}
          className={cn(
            popover,
            "z-50 flex max-h-[min(560px,var(--radix-popover-content-available-height))]",
            "w-[min(400px,calc(100vw-32px))] flex-col gap-3 overflow-y-auto p-4",
          )}
        >
          <Body task={task} me={me} today={today} layout={layout} save={save} onQuick={quick} />
          <Popover.Close asChild>
            <Button variant="plain" className="self-end">
              Done
            </Button>
          </Popover.Close>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

function DueSheet({
  open,
  onClose,
  task,
  me,
  today,
  layout,
  save,
  send,
  onCloseAutoFocus,
}: DueLayerProps) {
  const visible = useVisibleArea();
  const style: CSSProperties | undefined = visible
    ? { bottom: visible.bottom, maxHeight: Math.max(0, visible.height - SHEET_TOP_GAP) }
    : undefined;
  const quick = (patch: TaskPatch | null) => {
    if (patch !== null) send(patch);
    onClose();
  };
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(o) => {
        if (!o) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className={scrim} />
        <Dialog.Content
          // A phone's sheet: the toasts lie under its header (ui/toast.tsx).
          data-phone-sheet=""
          aria-label={`Due date of “${task.title}”`}
          aria-labelledby={undefined}
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            focusTheDate(e.currentTarget instanceof Element ? e.currentTarget : null);
          }}
          onCloseAutoFocus={onCloseAutoFocus}
          style={style}
          className={cn(
            "fixed inset-x-0 bottom-0 z-50 flex max-h-[calc(100dvh-24px)] flex-col gap-3",
            "overflow-y-auto overscroll-contain rounded-t-lg border-t border-line bg-raised",
            "px-4 pt-1 pb-[calc(16px+env(safe-area-inset-bottom))] text-fg",
            "shadow-[0_-4px_14px_rgba(0,0,0,0.12)]",
            "motion-safe:transition-transform motion-safe:duration-200 motion-safe:ease-out",
            "motion-safe:starting:translate-y-full",
          )}
        >
          <div className="flex items-center gap-2">
            <Dialog.Title dir="auto" className="min-w-0 flex-1 truncate font-semibold">
              {task.title}
            </Dialog.Title>
            <Dialog.Close asChild>
              <Button variant="icon" size="phone" aria-label="Close" className="-mr-3">
                <X aria-hidden="true" size={20} />
              </Button>
            </Dialog.Close>
          </div>
          <Body task={task} me={me} today={today} layout={layout} save={save} onQuick={quick} />
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
