import * as Dialog from "@radix-ui/react-dialog";
import * as Popover from "@radix-ui/react-popover";
import { X } from "lucide-react";
import { useState } from "react";
import { createPortal } from "react-dom";

import type { DateString, Task, TaskPatch, User } from "@/api/types.gen";
import { SheetContent } from "@/features/phone/sheet";
import type { Box } from "@/features/row-menu/session";
import type { FieldLayout } from "@/features/task/fields/field-row";
import { useFieldSave } from "@/features/task/fields/field-save";
import { DueBody, FIELD_NAMES } from "@/features/task/pickers/due-picker";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { popover, scrim } from "@/ui/surface";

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
  onCloseAutoFocus(e: Event): void;
};

/**
 * "More…" from a row's Due menu: the task panel's own Due picker (DueBody), so
 * that nothing here is a second date or repeat editor: the quick dates,
 * the calendar with focus on its day, the time, and the lines for Repeats,
 * Ready and When overdue. What is chosen saves as the panel's does, and
 * the picker stays open, so that the date and its repeat can both be
 * changed; Done, Escape or a click outside closes it, and focus goes back
 * to the row. On desktop a popover under the task's row, modal, named
 * "Due date of “<title>”", with no Done while it shows the repeat's form,
 * which closing leaves unsent; on a phone a sheet, as the row's menu's is,
 * closed by its Close, which promises nothing.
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
  onDrafting,
}: DueLayerProps & { onDrafting?(drafting: boolean): void }) {
  const due = useFieldSave(save, FIELD_NAMES.due);
  const ready = useFieldSave(save, FIELD_NAMES.ready);
  const overdue = useFieldSave(save, FIELD_NAMES.overdue);
  return (
    <DueBody
      task={task}
      me={me}
      today={today}
      layout={layout}
      due={due}
      ready={ready}
      overdue={overdue}
      save={save}
      onDrafting={onDrafting}
    />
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
  onCloseAutoFocus,
}: DueLayerProps) {
  const [drafting, setDrafting] = useState(false);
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
          onCloseAutoFocus={onCloseAutoFocus}
          className={cn(
            popover,
            "z-50 flex max-h-[min(560px,var(--radix-popover-content-available-height))]",
            "w-[min(400px,calc(100vw-32px))] flex-col gap-3 overflow-y-auto p-4",
          )}
        >
          <Body
            open={open}
            onClose={onClose}
            task={task}
            me={me}
            today={today}
            layout={layout}
            anchor={anchor}
            save={save}
            onCloseAutoFocus={onCloseAutoFocus}
            onDrafting={setDrafting}
          />
          {!drafting && (
            <Popover.Close asChild>
              <Button variant="plain" className="self-end">
                Done
              </Button>
            </Popover.Close>
          )}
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
  anchor,
  save,
  onCloseAutoFocus,
}: DueLayerProps) {
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(o) => {
        if (!o) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className={scrim} />
        <SheetContent
          aria-label={`Due date of “${task.title}”`}
          aria-labelledby={undefined}
          aria-describedby={undefined}
          onCloseAutoFocus={onCloseAutoFocus}
          className={cn(
            "gap-3 overflow-y-auto overscroll-contain",
            "px-4 pt-1 pb-[calc(16px+env(safe-area-inset-bottom)+var(--sheet-covered,0px))]",
          )}
        >
          <div className="flex items-center gap-2">
            <Dialog.Title dir="auto" className="min-w-0 flex-1 truncate font-bold">
              {task.title}
            </Dialog.Title>
            <Dialog.Close asChild>
              <Button variant="icon" size="phone" aria-label="Close" className="-mr-3">
                <X aria-hidden="true" size={20} />
              </Button>
            </Dialog.Close>
          </div>
          <Body
            open={open}
            onClose={onClose}
            task={task}
            me={me}
            today={today}
            layout={layout}
            anchor={anchor}
            save={save}
            onCloseAutoFocus={onCloseAutoFocus}
          />
        </SheetContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
