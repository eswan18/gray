import { useEffect, useEffectEvent, useRef } from "react";

/**
 * How a value typed in a picker (the due time, the ready lead) is saved:
 * as it is left, with no Save of its own. save runs once for what was
 * typed since it last ran, when focus leaves the field (left) and when the
 * field goes with focus still in it: Done, Back or a press outside closes
 * the picker, and nothing promises that the press takes focus out of the
 * field first.
 *
 * Escape is the one way out that sends nothing, as it closes a picker
 * unsent everywhere. It is heard on the window as it is captured, so
 * before Radix, which hears it on the document, closes the picker and
 * the field goes.
 */
export function useSaveOnLeaving(save: () => void) {
  const unsaved = useRef(false);
  const going = useEffectEvent(() => {
    if (unsaved.current) save();
  });
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") unsaved.current = false;
    };
    window.addEventListener("keydown", onKey, true);
    return () => {
      window.removeEventListener("keydown", onKey, true);
      going();
    };
  }, []);
  return {
    /** The field was typed in: there is something to save as it is left. */
    typed: () => {
      unsaved.current = true;
    },
    /** Focus left the field, or Enter was pressed in it. */
    left: () => {
      if (!unsaved.current) return;
      unsaved.current = false;
      save();
    },
    /** What was typed is not to be saved: something else took its place (Clear). */
    dropped: () => {
      unsaved.current = false;
    },
  };
}
