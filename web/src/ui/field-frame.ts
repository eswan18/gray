/**
 * A framed field: a text field drawn bare inside a frame that is the
 * visible control, with other things beside it in the frame (an icon, a
 * key, a button). Quick add's inline field and the header's search are
 * framed; every other field in the app is its own box, around which the
 * global :focus-visible ring (index.css) is right.
 *
 * A framed field's focus is drawn on its frame, never as that ring around
 * the bare input, which sat inside the frame like a second box: while the
 * field, marked data-framed-field, has focus, the frame's border turns the
 * focus colour and a 1 px shadow of the same colour thickens it outward,
 * along the frame's own corners, moving nothing. Another control in the
 * frame (quick add's More) keeps its own ring, and its focus leaves the
 * frame as it is.
 *
 * Forced colours (Windows' high contrast) draw no shadow and give every
 * border one colour, so the frame takes a transparent outline with the
 * field's focus as well, which forced colours paint: there the frame gets
 * the ring, 2 px out, that every other control gets.
 *
 *   <label className={cn(fieldFrame, "flex rounded-md px-2.5")}>
 *     <input data-framed-field="" className={cn(framedField, "flex-1")} />
 *   </label>
 */
export const fieldFrame = [
  "border border-line",
  "has-[[data-framed-field]:focus]:border-focus",
  "has-[[data-framed-field]:focus]:shadow-[0_0_0_1px_var(--gray-focus)]",
  "has-[[data-framed-field]:focus]:outline-2",
  "has-[[data-framed-field]:focus]:outline-offset-2",
  "has-[[data-framed-field]:focus]:outline-transparent",
].join(" ");

/** The field inside a frame (fieldFrame): no background, and no ring of its own. */
export const framedField = "bg-transparent outline-none";
