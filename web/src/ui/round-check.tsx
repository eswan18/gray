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

// The circle's size, and the button around it: on a phone a 44 px target,
// the circle centred in it.
const circle: Record<RoundCheckSize, string> = {
  row: "size-[18px]",
  "phone-row": "size-[21px]",
  panel: "size-[22px]",
  "phone-panel": "size-[24px]",
};
/** The circle's diameter in px, circle's: the drawing's units are px. */
const DIAMETER: Record<RoundCheckSize, number> = {
  row: 18,
  "phone-row": 21,
  panel: 22,
  "phone-panel": 24,
};
// On desktop a target of 24 px (WCAG 2.5.8), the circle centred in it, and
// a negative margin, so the row and the panel lay out as they did around
// the circle alone.
const target: Record<RoundCheckSize, string> = {
  row: "size-6 -m-[3px]",
  "phone-row": "size-11 -ml-3",
  panel: "size-6 -mx-px mt-[2px] -mb-px",
  "phone-panel": "size-11",
};

/** The tick, drawn in an 18 px circle and scaled to the others, and its length. */
const TICK = "M5.5 9.3l2.4 2.4 4.6-5";
const TICK_LENGTH = 10.2;
const RING_WIDTH = 1.5;
const SWEEP_WIDTH = 2;

/**
 * The round checkbox that completes a task: a real button with the
 * checkbox role, so it is reached by Tab and toggled by Space or Enter. The
 * ring is muted (3:1 or more on every background). Pressed, a ring in fg
 * sweeps once around it from the top (RING_MS, ringSince); then, checked,
 * the circle fills with fg (the first CHECK_FILL of CHECK_MS) and an
 * on-inverse tick draws (the rest). A box shown checked from the start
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
  const d = DIAMETER[size];
  const c = d / 2;
  const r = c - RING_WIDTH / 2;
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
        "inline-flex shrink-0 items-center justify-center rounded-full",
        "disabled:cursor-not-allowed disabled:opacity-60",
        readOnly && "cursor-default",
        target[size],
      )}
    >
      <span aria-hidden="true" className={cn("flex", circle[size])}>
        <svg
          aria-hidden="true"
          width={d}
          height={d}
          viewBox={`0 0 ${d} ${d}`}
          className="overflow-visible"
        >
          <circle
            cx={c}
            cy={c}
            r={r}
            fill="none"
            strokeWidth={RING_WIDTH}
            className="stroke-muted"
          />
          {ringing || checked ? <Sweep c={c} r={r} since={ringSince} /> : null}
          <circle
            data-fill=""
            cx={c}
            cy={c}
            r={c}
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
 * The ring in fg over the muted one: sweeping round from the top while
 * since is given, whole once the box is checked (the fill then grows over
 * it). A box drawn again mid-ring (its row scrolled back into view) goes on
 * from where the ring has got to, not from the top: the animation starts
 * that far in, which is worked out as it is drawn, before it is painted.
 */
function Sweep({ c, r, since }: { c: number; r: number; since: number | undefined }) {
  const ref = useRef<SVGCircleElement>(null);
  const length = 2 * Math.PI * r;
  useLayoutEffect(() => {
    if (since !== undefined && ref.current) {
      ref.current.style.animationDelay = `${Math.min(0, since - Date.now())}ms`;
    }
  }, [since]);
  return (
    <circle
      ref={ref}
      data-sweep=""
      cx={c}
      cy={c}
      r={r}
      fill="none"
      strokeWidth={SWEEP_WIDTH}
      strokeLinecap="round"
      transform={`rotate(-90 ${c} ${c})`}
      className="stroke-fg"
      style={
        {
          strokeDasharray: length,
          "--gray-sweep": length,
          animation: since !== undefined ? `gray-sweep ${RING_MS}ms linear both` : undefined,
        } as CSSProperties
      }
    />
  );
}
