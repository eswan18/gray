import * as Dialog from "@radix-ui/react-dialog";
import type { ComponentProps, CSSProperties } from "react";

import { useHoldPage } from "@/features/phone/hold-page";
import { useVisibleArea } from "@/features/phone/viewport";
import { cn } from "@/ui/cn";
import { sheet } from "@/ui/surface";

/**
 * The strip of the page every phone's sheet leaves above itself, past the
 * top's safe area (the status bar of the app installed to the home
 * screen): about 3 rem, enough of the page to see that the sheet lies over
 * it, and a 44 px target, the phone's, to tap to close it.
 */
export const SHEET_GAP = 44;

/**
 * A sheet's layer: "top", above every other layer (the add sheet, "Go
 * to", a row's actions, Due…, a menu's, a picker's); "task", the task's,
 * a layer under the dialogs and sheets it opens.
 */
export type SheetLayer = "top" | "task";

const layer: Record<SheetLayer, string> = { top: "z-50", task: "z-40" };

/**
 * A phone's sheet: Radix's Dialog.Content on the sheet surface
 * (ui/surface.ts), marked data-phone-sheet, which moves the toasts under
 * its header (ui/toast.tsx). Every sheet a phone shows is one: what a
 * sheet holds, its padding, its drag and its focus are its own
 * (className, style and the rest go to the content).
 *
 * Every sheet has one box, set in CSS from the layout viewport alone:
 * SHEET_GAP and the top's safe area below the screen's top, down to its
 * bottom, however much it holds. The on-screen keyboard does not move or
 * shorten it: it covers the box's lower part, and what the sheet holds is
 * laid out from its top, so that its heading and first fields stay above
 * the keyboard. What scrolls in a sheet pads its end by what the keyboard
 * covers (--sheet-covered, set here), so that a field low in it can be
 * scrolled clear of the keyboard (useTypingInSight does it as the keyboard
 * comes up).
 *
 * While it is open the page behind is held where it was (useHoldPage):
 * Safari scrolls the page to bring a field into sight, and left it
 * scrolled once the keyboard had gone.
 *
 * Safari (iOS 26) draws its floating bars, and with the keyboard up its bar
 * of arrows and Done, over the page, and where they lie below the layout
 * viewport it draws no fixed element there, the sheet included, but the
 * document, or past its end the canvas: with the page held there is no
 * document there, and the canvas is the sheet's colour while a sheet is
 * open (index.css).
 */
export function SheetContent({
  layer: on = "top",
  className,
  style,
  ...props
}: ComponentProps<typeof Dialog.Content> & { layer?: SheetLayer }) {
  const visible = useVisibleArea();
  useHoldPage();
  const covered = { "--sheet-covered": `${visible?.bottom ?? 0}px` } as CSSProperties;
  return (
    <Dialog.Content
      // A phone's sheet: the toasts lie under its header (ui/toast.tsx).
      data-phone-sheet=""
      {...props}
      style={{ ...covered, ...style }}
      className={cn(sheet, layer[on], "top-[calc(44px+env(safe-area-inset-top))]", className)}
    />
  );
}
