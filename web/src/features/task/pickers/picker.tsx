import * as Dialog from "@radix-ui/react-dialog";
import * as Popover from "@radix-ui/react-popover";
import type { ReactElement, ReactNode } from "react";

import { SheetContent } from "@/features/phone/sheet";
import type { FieldLayout } from "@/features/task/fields/field-row";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { popover, scrim } from "@/ui/surface";

export type PickerProps = {
  layout: FieldLayout;
  /** What it is for, the row's label: the popover's name, the sheet's title. */
  title: string;
  open: boolean;
  onOpenChange(open: boolean): void;
  /** The row's value, a button: it opens the picker, and focus goes back to it when it closes. */
  trigger: ReactElement;
  children: ReactNode;
  /**
   * The desktop's popover has Done under it too: a picker where more than
   * one thing is changed (Labels, Due). A choice of one thing closes the
   * picker itself; a phone's sheet always has its word for closing.
   */
  done?: boolean;
  /**
   * The phone's sheet's word for closing it. Done says that everything in
   * it is saved already, as a choice made or a value typed and left is.
   * Cancel is for a form with a Save of its own (Repeats, in its own
   * picker or in Due's place), which closing leaves unsent; the desktop's
   * popover then has no Done, and the form its own Cancel.
   */
  closeWord?: "Done" | "Cancel";
  /** "list", a list of choices; "form", controls laid out with room (Due, Repeats). */
  shape?: "list" | "form";
  /** Where focus goes as it opens: the first control in it unless this prevents that. */
  onOpenAutoFocus?(e: Event): void;
  /** Where focus goes as it closes: back to trigger unless this prevents that. */
  onCloseAutoFocus?(e: Event): void;
};

/**
 * One of the task's pickers, where a row's value is changed: on desktop a
 * popover (ui/surface.ts) hung from the value, modal, named by title; on a
 * phone a sheet over the task's (features/phone/sheet.tsx), its title at
 * the top beside Done. Escape, Done, a click or tap outside close it, and
 * focus goes back to the value; nothing under it closes (the task's own
 * Escape waits until it has, features/task/escape.ts).
 */
export function Picker(props: PickerProps) {
  return props.layout === "phone" ? <PickerSheet {...props} /> : <PickerPopover {...props} />;
}

function PickerPopover({
  title,
  open,
  onOpenChange,
  trigger,
  children,
  done = false,
  shape = "list",
  onOpenAutoFocus,
  onCloseAutoFocus,
}: PickerProps) {
  return (
    <Popover.Root open={open} onOpenChange={onOpenChange} modal>
      <Popover.Trigger asChild>{trigger}</Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          aria-label={title}
          align="start"
          sideOffset={6}
          collisionPadding={16}
          onOpenAutoFocus={onOpenAutoFocus}
          onCloseAutoFocus={onCloseAutoFocus}
          // Above the phone's task sheet (z-40), as every popover is.
          className={cn(
            popover,
            "z-50 flex max-h-[min(640px,var(--radix-popover-content-available-height))] flex-col",
            "overflow-y-auto",
            shape === "list"
              ? "w-[min(280px,calc(100vw-32px))] gap-1 p-1"
              : "w-[min(400px,calc(100vw-32px))] gap-3 p-3",
          )}
        >
          {children}
          {done && (
            <Popover.Close asChild>
              <Button variant="plain" className={cn("self-end", shape === "list" && "m-1 mt-0")}>
                Done
              </Button>
            </Popover.Close>
          )}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

function PickerSheet({
  title,
  open,
  onOpenChange,
  trigger,
  children,
  shape = "list",
  closeWord = "Done",
  onOpenAutoFocus,
  onCloseAutoFocus,
}: PickerProps) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Trigger asChild>{trigger}</Dialog.Trigger>
      <Dialog.Portal>
        <Dialog.Overlay
          className={cn(
            scrim,
            "motion-safe:transition-opacity motion-safe:duration-200 motion-safe:starting:opacity-0",
          )}
        />
        <SheetContent
          aria-describedby={undefined}
          onOpenAutoFocus={onOpenAutoFocus}
          onCloseAutoFocus={onCloseAutoFocus}
        >
          <div className="flex shrink-0 items-center gap-2 border-b border-line pr-2 pl-4">
            <Dialog.Title dir="auto" className="min-w-0 flex-1 truncate font-bold">
              {title}
            </Dialog.Title>
            <Dialog.Close asChild>
              <Button variant="ghost" size="phone">
                {closeWord}
              </Button>
            </Dialog.Close>
          </div>
          <div
            className={cn(
              "flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-contain",
              shape === "list" ? "gap-1 px-2 pt-2" : "gap-4 px-4 pt-3",
              "pb-[calc(16px+env(safe-area-inset-bottom)+var(--sheet-covered,0px))]",
            )}
          >
            {children}
          </div>
        </SheetContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
