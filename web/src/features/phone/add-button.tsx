import * as Dialog from "@radix-ui/react-dialog";
import { useQueryClient } from "@tanstack/react-query";
import { Plus, X } from "lucide-react";
import { useEffect, useState, type CSSProperties } from "react";
import { useMatch } from "react-router";

import { useMe, useProjects } from "@/api/hooks";
import type { Task, User } from "@/api/types.gen";
import { useHomeShown, useJustAdded } from "@/features/quick-add/just-added";
import { QuickAdd, type QuickAddScreen } from "@/features/quick-add/quick-add";
import { useVisibleArea } from "@/features/phone/viewport";
import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { scrim } from "@/ui/surface";

/** The least room the sheet leaves above itself, so the page behind still shows. */
const SHEET_TOP_GAP = 24;

/**
 * The room kept below the page's last row, so the add button (26 px up,
 * 56 px tall, above the safe area) never covers it: the button's top and
 * 14 px more. The toasts lie at the top on a phone (ui/toast.tsx), clear of
 * the button, which never moves for them.
 */
export const ADD_BUTTON_SPACE = "h-[calc(96px+env(safe-area-inset-bottom))]";

// What opens the sheet while the button is shown, for phoneAddRef.
let openSheet: (() => void) | null = null;

/**
 * What an example the introduction offers calls on a phone (features/welcome),
 * once it has put its line in quick add's draft: opens the add sheet, whose
 * field reads the draft and takes focus with the caret at its end. False
 * where the button is not shown (a wider window, a task's sheet open).
 */
export const phoneAddRef = {
  open(): boolean {
    if (!openSheet) return false;
    openSheet();
    return true;
  },
};

/**
 * The phone's add button (web design 5: "On a phone the field is opened by
 * a round add button at the bottom right"): a 56 px round button named
 * "Add a task", fixed above the bottom's safe area, that opens quick add in
 * a sheet. Phone only. The shell renders it once, inside the session gate,
 * after main. While a task's sheet is open it stays where it is, under the
 * sheet, inert as the page is, so that nothing behind the sheet moves.
 *
 * It keeps room for itself: an empty block after main as tall as the
 * button's reach, so the last row can scroll clear of it.
 *
 * The sheet is a Radix dialog named "Add a task" holding QuickAdd's sheet
 * variant, whose draft is the inline field's. It rises from the bottom
 * (not with reduced motion), puts focus in the field, and closes on
 * Escape, on a tap outside, on Close, and once a task is added; focus then
 * returns to the button, which is hidden while the sheet is open. What was
 * typed is kept when it closes unsent. A task added while an undo window
 * holds the lists back is shown at once in the home's "Just added" strip,
 * as one added from the desktop's field is (just-added.tsx). The page behind cannot scroll
 * (Radix's scroll lock; a phone's scroll bars take no room, so nothing
 * shifts). The sheet sits on the bottom of the visual viewport, so the
 * on-screen keyboard never covers the field.
 *
 * The sheet takes the defaults of the screen it opens over, read from the
 * address (phase 2 design 8): on a project's screen (/projects/<id>) the
 * task goes to that project, on Today's (/today) it is dated today, and
 * anywhere else neither. Behind a task's sheet nothing opens it.
 */
export function PhoneAddButton({ layout }: { layout: Layout }) {
  const me = useMe().data;
  const underTask = useMatch("/task/:id") !== null;
  const [open, setOpen] = useState(false);
  const justAdded = useJustAdded();
  const shown = layout === "phone" && me !== undefined;
  // Gone (a wider window), or a task opened over it: the sheet closes, and
  // does not come back by itself.
  if ((!shown || underTask) && open) setOpen(false);
  const opens = shown && !underTask;
  useEffect(() => {
    if (!opens) return;
    const own = () => setOpen(true);
    openSheet = own;
    return () => {
      if (openSheet === own) openSheet = null;
    };
  }, [opens]);
  if (!shown) return null;

  return (
    <>
      <div
        aria-hidden="true"
        data-add-button-space=""
        className={cn("shrink-0", ADD_BUTTON_SPACE)}
      />
      <Dialog.Root open={open} onOpenChange={setOpen}>
        <Dialog.Trigger
          aria-label="Add a task"
          inert={underTask}
          className={cn(
            "fixed right-[18px] bottom-[calc(26px+env(safe-area-inset-bottom))] z-30",
            "inline-flex size-14 items-center justify-center rounded-full",
            "bg-inverse text-on-inverse shadow-[0_4px_14px_rgba(0,0,0,0.22)]",
            open && "invisible",
          )}
        >
          <Plus aria-hidden="true" size={24} />
        </Dialog.Trigger>
        <Dialog.Portal>
          <Dialog.Overlay
            className={cn(
              scrim,
              "motion-safe:transition-opacity motion-safe:duration-200 motion-safe:starting:opacity-0",
            )}
          />
          <AddSheet
            me={me}
            onAdded={(task) => {
              justAdded.onAdded(task);
              setOpen(false);
            }}
          />
        </Dialog.Portal>
      </Dialog.Root>
    </>
  );
}

/**
 * The sheet itself, mounted while open. Its bottom follows the visual
 * viewport's: with the on-screen keyboard up, the visual viewport is
 * shorter than the layout viewport fixed elements sit in, so the sheet is
 * raised by the difference and kept within the height that shows. Where
 * there is no visualViewport, it sits on the bottom, at most 100dvh tall.
 */
/**
 * The screen at the address, as quick add's defaults read it: a project's,
 * named by the cached projects (which a rename writes at once), Today's, or
 * any other.
 */
function useScreenAtAddress(): QuickAddScreen {
  const projectId = useMatch("/projects/:id")?.params.id ?? null;
  const today = useMatch("/today") !== null;
  // Read only as cached: the screen beneath has read them.
  const projects = useProjects({ enabled: false });
  if (projectId !== null) {
    const name = projects.data?.find((p) => p.id === projectId)?.name ?? null;
    return { kind: "project", projectId, projectName: name };
  }
  return today ? { kind: "today" } : { kind: "overview" };
}

function AddSheet({ me, onAdded }: { me: User; onAdded(task: Task): void }) {
  const visible = useVisibleArea();
  const screen = useScreenAtAddress();
  // The home's today, which is the account's, as the inline field reads it.
  const today = useHomeShown(useQueryClient(), (h) => h.data?.today ?? me.today, me.today);
  const style: CSSProperties | undefined = visible
    ? {
        bottom: visible.bottom,
        maxHeight: Math.max(0, visible.height - SHEET_TOP_GAP),
        // Above the keyboard, the home indicator's safe area is covered.
        paddingBottom: visible.bottom > 0 ? 16 : undefined,
      }
    : undefined;
  return (
    <Dialog.Content
      // A phone's sheet: the toasts lie under its header (ui/toast.tsx).
      data-phone-sheet=""
      aria-describedby={undefined}
      style={style}
      className={cn(
        "fixed inset-x-0 bottom-0 z-50 flex max-h-[calc(100dvh-24px)] flex-col gap-3",
        "overflow-y-auto overscroll-contain rounded-t-lg border-t border-line bg-raised",
        "px-4 pt-2 pb-[calc(16px+env(safe-area-inset-bottom))] text-fg",
        "shadow-[0_-4px_14px_rgba(0,0,0,0.12)]",
        "motion-safe:transition-transform motion-safe:duration-200 motion-safe:ease-out",
        "motion-safe:starting:translate-y-full",
      )}
    >
      <div className="flex items-center justify-between gap-2">
        <Dialog.Title className="font-semibold">Add a task</Dialog.Title>
        <Dialog.Close asChild>
          <Button variant="icon" size="phone" aria-label="Close" className="-mr-3">
            <X aria-hidden="true" size={20} />
          </Button>
        </Dialog.Close>
      </div>
      {/* The person opened this dialog to type in it: focus belongs in its
          field (the dialog pattern), not on Close, the first in order. */}
      <QuickAdd
        me={me}
        today={today}
        layout="phone"
        variant="sheet"
        screen={screen}
        // eslint-disable-next-line jsx-a11y/no-autofocus
        autoFocus
        onAdded={onAdded}
      />
    </Dialog.Content>
  );
}
