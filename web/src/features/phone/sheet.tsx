import * as Dialog from "@radix-ui/react-dialog";
import { useRef, type ComponentProps, type CSSProperties } from "react";

import { useVisibleArea } from "@/features/phone/viewport";
import { cn } from "@/ui/cn";
import { sheet } from "@/ui/surface";

/** The least room a sheet that fits its content leaves above itself, so the page behind still shows. */
export const SHEET_TOP_GAP = 24;

/**
 * The strip of the page the task's sheet leaves above itself, past the
 * top's safe area (the status bar of the app installed to the home
 * screen): enough of the page to see that the sheet lies over it, and a
 * 44 px target, the phone's, to tap to close it.
 */
export const SHEET_GAP = 44;

/**
 * How tall a sheet is: "fit", as tall as what it holds, at most the
 * window's height less SHEET_TOP_GAP, above every other layer (the add
 * sheet, "Go to", a row's actions, Due…, a menu's); "full", the task's,
 * the window's height less SHEET_GAP and the safe area, a layer under the
 * dialogs and sheets it opens.
 */
export type SheetHeight = "fit" | "full";

/** A sheet's layer, which its foot shares. */
const layer: Record<SheetHeight, string> = { fit: "z-50", full: "z-40" };

const heightClass: Record<SheetHeight, string> = {
  fit: "max-h-[calc(100dvh-24px)]",
  // The window's height less SHEET_GAP's 44 px, where there is no
  // visualViewport (useSheetPlacement sizes it where there is).
  full: "h-[calc(100dvh-44px-env(safe-area-inset-top))]",
};

/**
 * Where a sheet lies: its foot on the
 * visual viewport's, so that with the on-screen keyboard up, the visual
 * viewport being shorter than the layout viewport fixed elements sit in, it
 * is raised by the difference and kept within the height that shows.
 * Undefined where the browser has no visualViewport: CSS alone (dvh) places
 * it then.
 */
export function useSheetPlacement(height: SheetHeight = "fit"): CSSProperties | undefined {
  const visible = useVisibleArea();
  if (!visible) return undefined;
  return height === "fit"
    ? { bottom: visible.bottom, maxHeight: Math.max(0, visible.height - SHEET_TOP_GAP) }
    : {
        bottom: visible.bottom,
        height: `calc(${visible.height}px - ${SHEET_GAP}px - env(safe-area-inset-top))`,
      };
}

/**
 * A phone's sheet: Radix's Dialog.Content on the sheet surface
 * (ui/surface.ts), placed by useSheetPlacement, and marked
 * data-phone-sheet, which moves the toasts under its header
 * (ui/toast.tsx). Every sheet a phone shows is one: what a sheet holds, its
 * padding, its drag and its focus are its own (className, style and the
 * rest go to the content).
 *
 * Below it lies its foot, a block of the sheet's colour from the visual
 * viewport's bottom down, as far as a screen is tall. Safari (iOS 26)
 * draws its address bar and the keyboard's bar of arrows and Done over the
 * page, and ends the visual viewport, and with the keyboard up the layout
 * viewport too, above them; beneath them it draws the document, but no
 * fixed element: the sheet and the scrim end at that line, and the page's
 * own rows showed under the bars, between the sheet and the keyboard, and
 * under the toolbar below a sheet at rest. The foot is in the document's
 * own coordinates (absolute, not fixed), so it is drawn there and the
 * sheet seems to run on under the bars. It is placed by the visual
 * viewport's pageTop, which follows the page's scroll (viewport.ts), and
 * drawn under the sheet, so that it never covers what the sheet holds. It
 * is the sheet's to Radix: a press on it closes nothing. It moves as the
 * sheet does when dragged (style's translate).
 */
export function SheetContent({
  height = "fit",
  className,
  style,
  onPointerDownOutside,
  ...props
}: ComponentProps<typeof Dialog.Content> & { height?: SheetHeight }) {
  const visible = useVisibleArea();
  const placement = useSheetPlacement(height);
  const foot = useRef<HTMLDivElement>(null);
  return (
    <>
      {/* Before the sheet, in its layer: drawn under it, over the scrim. */}
      {visible ? (
        <div
          ref={foot}
          aria-hidden="true"
          data-sheet-foot=""
          style={{ top: visible.foot, translate: style?.translate }}
          className={cn("pointer-events-auto absolute inset-x-0 h-lvh bg-raised", layer[height])}
        />
      ) : null}
      <Dialog.Content
        // A phone's sheet: the toasts lie under its header (ui/toast.tsx).
        data-phone-sheet=""
        {...props}
        onPointerDownOutside={(e) => {
          if (e.target instanceof Node && foot.current?.contains(e.target)) e.preventDefault();
          onPointerDownOutside?.(e);
        }}
        style={placement || style ? { ...placement, ...style } : undefined}
        className={cn(sheet, layer[height], heightClass[height], className)}
      />
    </>
  );
}
