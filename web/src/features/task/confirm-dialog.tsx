import * as AlertDialog from "@radix-ui/react-alert-dialog";
import type { ReactNode, RefObject } from "react";

import type { FieldLayout } from "@/features/task/fields/field-row";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { dialog, dialogTitle, scrim } from "@/ui/surface";

export type ConfirmDialogProps = {
  open: boolean;
  onOpenChange(open: boolean): void;
  /** The question: "Delete this task?", "Move to Work?". It names the dialog. */
  title: string;
  /** What will happen, in a sentence: the dialog's description. */
  description: string;
  /** The button that goes ahead: "Delete", "Move". */
  confirmLabel: string;
  /** The button goes ahead with something that cannot be undone: in the warn colour. */
  danger?: boolean;
  onConfirm(): void;
  layout: FieldLayout;
  /** The control that opens the dialog, which focus goes back to; none when the dialog is opened by a choice (a select). */
  trigger?: ReactNode;
  /** Where focus goes back to when there is no trigger. */
  returnFocus?: RefObject<HTMLElement | null>;
};

/**
 * A question asked before a change that cannot be undone or that takes
 * something away (web design 6: delete asks first; a move says the labels
 * go): Radix's AlertDialog, modal, so focus stays in it and goes back where
 * it came from when it closes. Cancel has focus when it opens, so Enter
 * cancels and the change is never the default; Escape cancels too, and the
 * panel behind it stays open (Radix uses up the key before the panel hears
 * it). The words are plain text.
 */
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  danger = false,
  onConfirm,
  layout,
  trigger,
  returnFocus,
}: ConfirmDialogProps) {
  return (
    <AlertDialog.Root open={open} onOpenChange={onOpenChange}>
      {trigger !== undefined && <AlertDialog.Trigger asChild>{trigger}</AlertDialog.Trigger>}
      <AlertDialog.Portal>
        <AlertDialog.Overlay className={scrim} />
        <AlertDialog.Content
          onCloseAutoFocus={(e) => {
            if (trigger !== undefined || !returnFocus) return;
            e.preventDefault();
            returnFocus.current?.focus();
          }}
          className={cn(dialog, "w-[min(400px,calc(100vw-32px))] gap-3")}
        >
          <AlertDialog.Title className={dialogTitle}>{title}</AlertDialog.Title>
          <AlertDialog.Description className="text-body [overflow-wrap:anywhere]">
            {description}
          </AlertDialog.Description>
          <div className="mt-1 flex justify-end gap-2">
            <AlertDialog.Cancel asChild>
              <Button variant="plain" size={layout}>
                Cancel
              </Button>
            </AlertDialog.Cancel>
            <AlertDialog.Action asChild>
              <Button variant={danger ? "danger" : "plain"} size={layout} onClick={onConfirm}>
                {confirmLabel}
              </Button>
            </AlertDialog.Action>
          </div>
        </AlertDialog.Content>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  );
}
