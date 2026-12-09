import { useLayoutEffect, useRef, type CSSProperties } from "react";

import { CHECK_FILL, CHECK_MS, RING_MS } from "@/features/complete/timing";
import { cn } from "@/ui/cn";

export type RoundCheckSize = "row" | "phone-row" | "panel" | "phone-panel";

export type RoundCheckProps = {
  checked: boolean;
  /** The accessible name, such as "Complete Pay rent". */
  label: string;
  onChange(next: boolean): void;
  size: RoundCheckSize;
  disabled?: boolean;
  /**
   * Shown as it is and not changed by a press, though it keeps its place in
   * the tab order (aria-readonly): a row's task already completed, which
   * only the panel's Reopen, or an Undo, takes back.
   */
  readOnly?: boolean;
  /**
   * When the ring began to sweep (Date.now()), while it does: the press
   * that started it is not yet sent, and the box shows checked, so that a
   * second press, which cancels, asks for unchecked.
   */
  ringSince?: number;
};

// The square's size, and the button around it: on a phone a 44 px target,
// the square centred in it, its left edge on the row's.
const square: Record<RoundCheckSize, string> = {
  row: "size-[22px]",
  "phone-row": "size-[25px]",
  panel: "size-[22px]",
  "phone-panel": "size-[25px]",
};
/** The square's side in px, square's: the drawing's units are px. */
const SIDE: Record<RoundCheckSize, number> = {
  row: 22,
  "phone-row": 25,
  panel: 22,
  "phone-panel": 25,
};
// On desktop a target of 24 px (WCAG 2.5.8), the square centred in it, and
// a negative margin, so the row and the panel lay out around the square
// alone.
const target: Record<RoundCheckSize, string> = {
  row: "size-6 -m-px",
  "phone-row": "size-11 -ml-[9.5px]",
  panel: "size-6 -m-px",
  "phone-panel": "size-11",
};

/** The tick, drawn in an 18 px box and scaled to the others, and its length. */
const TICK = "M5.5 9.3l2.4 2.4 4.6-5";
const TICK_LENGTH = 10.2;
/** The square's stroke, and its corners' radius at the 22 px size (scaled to the others). */
const STROKE = 2;
const RADIUS = 8 / 22;

/**
 * The square's outline as a path that starts at the top's centre and runs
 * clockwise, as the sweep travels: its stroke centred on the line STROKE/2
 * in from the edge, so that it lies on the drawn square's own.
 */
function squarePath(d: number): string {
  const i = STROKE / 2;
  const e = d - STROKE / 2;
  const r = d * RADIUS - STROKE / 2;
  const c = d / 2;
  return [
    `M${c} ${i}H${e - r}A${r} ${r} 0 0 1 ${e} ${i + r}`,
    `V${e - r}A${r} ${r} 0 0 1 ${e - r} ${e}`,
    `H${i + r}A${r} ${r} 0 0 1 ${i} ${e - r}`,
    `V${i + r}A${r} ${r} 0 0 1 ${i + r} ${i}Z`,
  ].join("");
}

/**
 * The checkbox that completes a task, a rounded square (the file keeps the
 * name of the circle it was): a real button with the checkbox role, so it
 * is reached by Tab and toggled by Space or Enter. The square's stroke is
 * fg (3:1 or more on every background). Pressed, the square goes mid and a
 * stroke in fg travels once round it from the top's centre (RING_MS,
 * ringSince); then, checked, the square fills with fg (the first
 * CHECK_FILL of CHECK_MS) and an on-inverse tick draws (the rest). A box
 * shown checked from the start
 * draws nothing; under reduced motion the app's styles end every
 * animation at once (index.css). The drawing is hidden from assistive
 * technology: the role, aria-checked and the name say it all.
 */
export function RoundCheck({
  checked,
  label,
  onChange,
  size,
  disabled,
  readOnly,
  ringSince,
}: RoundCheckProps) {
  const ringing = ringSince !== undefined;
  const d = SIDE[size];
  const inset = STROKE / 2;
  const r = d * RADIUS - inset;
  const fill = CHECK_MS * CHECK_FILL;
  return (
    <button
      type="button"
      role="checkbox"
      aria-checked={checked || ringing}
      aria-label={label}
      aria-readonly={readOnly || undefined}
      disabled={disabled}
      onClick={() => {
        if (!readOnly) onChange(!(checked || ringing));
      }}
      className={cn(
        "inline-flex shrink-0 items-center justify-center rounded-lg",
        "disabled:cursor-not-allowed disabled:opacity-60",
        readOnly && "cursor-default",
        target[size],
      )}
    >
      <span aria-hidden="true" className={cn("flex", square[size])}>
        <svg
          aria-hidden="true"
          width={d}
          height={d}
          viewBox={`0 0 ${d} ${d}`}
          className="overflow-visible"
        >
          <rect
            x={inset}
            y={inset}
            width={d - STROKE}
            height={d - STROKE}
            rx={r}
            fill="none"
            strokeWidth={STROKE}
            className={ringing && !checked ? "stroke-mid" : "stroke-fg"}
          />
          {ringing || checked ? <Sweep d={d} since={ringSince} /> : null}
          <rect
            data-fill=""
            width={d}
            height={d}
            rx={r + inset}
            className="fill-fg"
            style={{
              transformBox: "fill-box",
              transformOrigin: "center",
              transform: `scale(${checked ? 1 : 0})`,
              transition: `transform ${fill}ms ease-out`,
            }}
          />
          <path
            data-tick=""
            d={TICK}
            fill="none"
            strokeWidth={2}
            strokeLinecap="round"
            strokeLinejoin="round"
            transform={`scale(${d / 18})`}
            className="stroke-on-inverse"
            style={{
              strokeDasharray: TICK_LENGTH,
              strokeDashoffset: checked ? 0 : TICK_LENGTH,
              transition: checked
                ? `stroke-dashoffset ${CHECK_MS - fill}ms ease-in-out ${fill}ms`
                : "none",
            }}
          />
        </svg>
      </span>
    </button>
  );
}

/**
 * The stroke in fg over the square: travelling round from the top's centre
 * while since is given, whole once the box is checked (the fill then grows
 * over it). Its path is measured as 100 long (pathLength), the distance
 * the animation runs. A box drawn again mid-ring (its row scrolled back
 * into view) goes on from where the stroke has got to, not from the top:
 * the animation starts that far in, which is worked out as it is drawn,
 * before it is painted.
 */
function Sweep({ d, since }: { d: number; since: number | undefined }) {
  const ref = useRef<SVGPathElement>(null);
  useLayoutEffect(() => {
    if (since !== undefined && ref.current) {
      ref.current.style.animationDelay = `${Math.min(0, since - Date.now())}ms`;
    }
  }, [since]);
  return (
    <path
      ref={ref}
      data-sweep=""
      d={squarePath(d)}
      pathLength={SWEEP_LENGTH}
      fill="none"
      strokeWidth={STROKE}
      strokeLinecap="round"
      className="stroke-fg"
      style={
        {
          strokeDasharray: SWEEP_LENGTH,
          "--gray-sweep": SWEEP_LENGTH,
          animation: since !== undefined ? `gray-sweep ${RING_MS}ms linear both` : undefined,
        } as CSSProperties
      }
    />
  );
}

/** The sweep's path length, as its pathLength names it. */
const SWEEP_LENGTH = 100;
