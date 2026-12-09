import { X } from "lucide-react";
import { createContext, useContext, type ReactNode } from "react";

import type { SheetDrag } from "@/features/phone/use-sheet-drag";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

/** What the sheet's header and body need from the sheet around them (task-sheet.tsx). */
export type SheetFrame = {
  /** The task's close (useCloseTask's): Close, and the drag past its threshold. */
  onClose(): void;
  /** The header's drag (use-sheet-drag.ts). */
  drag: SheetDrag["bind"];
};

const FrameContext = createContext<SheetFrame | null>(null);

export const SheetFrameProvider = FrameContext.Provider;

function useFrame(): SheetFrame {
  const frame = useContext(FrameContext);
  if (!frame) throw new Error("the sheet's header and body need a TaskSheet around them");
  return frame;
}

/**
 * The top of the task's sheet, which never scrolls: a grab handle, then a
 * row of the task's actions (Skip this one, Reopen, Delete task) on the
 * left and Close on the right, each a 44 px target. The whole of it is
 * where a finger drags the sheet down to close it (use-sheet-drag.ts), so
 * its touch-action is none, and a long press selects nothing. The handle
 * is drawn only: Close, the backdrop, Escape and Back close the sheet for
 * anyone the drag is not for, and assistive technology is told of Close.
 *
 * Close is at the top right, where a sheet's close is looked for, on the
 * header a finger already reaches to drag; for a phone held in the right
 * hand, the nearer of the top corners. The drag, the strip of the page
 * above the sheet, and the system's Back are the one-handed ways.
 */
export function SheetHeader({ children }: { children?: ReactNode }) {
  const { onClose, drag } = useFrame();
  return (
    <div
      {...drag}
      data-sheet-header=""
      className="shrink-0 touch-none border-b border-line px-2 pb-1 select-none"
    >
      <div aria-hidden="true" className="mx-auto mt-2 mb-1 h-1 w-10 rounded-full bg-control" />
      <div className="flex min-h-11 items-center gap-1">
        <div className="flex min-w-0 flex-1 items-center">{children}</div>
        <Button variant="icon" size="phone" aria-label="Close" onClick={onClose}>
          <X aria-hidden="true" size={22} />
        </Button>
      </div>
    </div>
  );
}

/**
 * The task in the sheet, below its header: the part that scrolls, within
 * the sheet (overscroll-contain: never the page behind it). Its end keeps
 * clear of the home indicator (the safe area) and of what the on-screen
 * keyboard covers (--sheet-covered, SheetContent's), so that the comment
 * box, last, can be scrolled above the keyboard; its sides clear a
 * landscape phone's notch.
 */
export function SheetBody({ children }: { children: ReactNode }) {
  return (
    <div
      data-sheet-body=""
      className={cn(
        "min-h-0 flex-1 overflow-y-auto overscroll-contain pt-[18px]",
        "pr-[max(16px,env(safe-area-inset-right))] pl-[max(16px,env(safe-area-inset-left))]",
        "pb-[calc(24px+env(safe-area-inset-bottom)+var(--sheet-covered,0px))]",
        // With less motion, index.css makes every change a 0.01 ms
        // transition, and the room made for the keyboard would not be there
        // yet when useTypingInSight scrolls into it.
        "motion-reduce:transition-none",
      )}
    >
      {children}
    </div>
  );
}
