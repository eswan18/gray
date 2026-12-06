import { Circle, CircleCheck } from "lucide-react";
import type { ReactNode } from "react";

import { useSwipeToComplete } from "@/features/complete/use-swipe";
import { usePinchZoomed } from "@/features/phone/viewport";
import type { Layout } from "@/lib/use-layout";
import { cn } from "@/ui/cn";

// The row's return, and the band's with it: only where motion is welcome.
// With reduced motion the row still follows the finger, and is back at
// once when released.
const RETURN = "motion-safe:duration-200 motion-safe:ease-out";

/**
 * Swipe right on a row to complete it (web design 9), on a phone. Every
 * TaskRow wraps its line in this; on desktop it is the line as it is.
 *
 * On a phone the line slides with the finger (useSwipeToComplete), over a
 * band in `inverse` that it uncovers, saying "Complete" with a ring that
 * becomes a check once letting go would complete it. The band is
 * decorative (aria-hidden, nothing in it to focus), shown only while the
 * row is moved, and the swipe adds nothing to the accessibility tree: the
 * row's checkbox stays the way to complete it, by every means.
 *
 * touch-action is pan-y pinch-zoom: the browser keeps vertical scrolling
 * and zooming, and leaves a sideways drag to the row. While the page is
 * pinch-zoomed it is left alone (auto), so a sideways drag pans the page,
 * and nothing swipes.
 *
 * A finger held on the row opens its actions (onLongPress: the row menu's
 * sheet). So the browser's own long press does nothing of its own there:
 * no text is selected (user-select: none) and iOS shows no callout or
 * link preview (-webkit-touch-callout: none), on the row alone; Android's
 * contextmenu the row turns down itself (the row menu's onContextMenu).
 */
export function RowSwipe(props: {
  layout: Layout;
  onComplete(): void;
  /** A finger held on the row (swipe.ts's long press): the row's actions open. */
  onLongPress?(): void;
  /** The row's actions wait (ui/rows-wait.ts): no swipe, no long press. */
  disabled?: boolean;
  children: ReactNode;
}) {
  if (props.layout !== "phone") return props.children;
  return (
    <SwipeRow
      onComplete={props.onComplete}
      onLongPress={props.onLongPress}
      disabled={props.disabled === true}
    >
      {props.children}
    </SwipeRow>
  );
}

function SwipeRow({
  onComplete,
  onLongPress,
  disabled,
  children,
}: {
  onComplete(): void;
  onLongPress?(): void;
  disabled: boolean;
  children: ReactNode;
}) {
  const zoomed = usePinchZoomed();
  const swipe = useSwipeToComplete(onComplete, !zoomed && !disabled, onLongPress);
  const moved = swipe.offset > 0 || swipe.settling;
  return (
    <div
      data-swipe-row=""
      {...swipe.bind}
      className={cn(
        "relative select-none [-webkit-touch-callout:none]",
        !zoomed && "touch-pan-y touch-pinch-zoom",
        // The line moved right would widen the page: clipped while it is.
        moved && "overflow-hidden",
      )}
    >
      {moved ? (
        <div
          aria-hidden="true"
          data-swipe-band=""
          style={{ width: swipe.offset, opacity: swipe.progress }}
          className={cn(
            "absolute inset-y-0 left-0 overflow-hidden bg-inverse text-on-inverse",
            swipe.settling && cn("motion-safe:transition-[width,opacity]", RETURN),
          )}
        >
          {/* Its own width, uncovered by the band's as the row moves. */}
          <span className="flex h-full w-max items-center gap-2 pl-3 font-medium whitespace-nowrap">
            {swipe.armed ? (
              <CircleCheck aria-hidden="true" size={20} className="shrink-0" />
            ) : (
              <Circle aria-hidden="true" size={20} className="shrink-0" />
            )}
            Complete
          </span>
        </div>
      ) : null}
      <div
        data-swipe-line=""
        style={moved ? { transform: `translateX(${swipe.offset}px)` } : undefined}
        className={cn("relative", swipe.settling && cn("motion-safe:transition-transform", RETURN))}
      >
        {children}
      </div>
    </div>
  );
}
