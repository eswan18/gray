import { cn } from "@/ui/cn";
import { fieldFrame, framedField } from "@/ui/field-frame";

const FOCUSED = "has-[[data-framed-field]:focus]:";
const classes = (s: string) => s.split(" ");

it("turns the frame's border the focus colour, thickened 1 px outward, only while its field has focus", () => {
  const focused = classes(fieldFrame)
    .filter((c) => c.startsWith(FOCUSED))
    .map((c) => c.slice(FOCUSED.length));
  expect(focused).toEqual([
    "border-focus",
    "shadow-[0_0_0_1px_var(--gray-focus)]",
    // Seen only in forced colours, which paint it (and drop the shadow).
    "outline-2",
    "outline-offset-2",
    "outline-transparent",
  ]);
  // Nothing else in the recipe answers focus: another control in the frame
  // (quick add's More) keeps its own ring, and the frame keeps its line.
  expect(classes(fieldFrame).filter((c) => !c.startsWith(FOCUSED))).toEqual([
    "border",
    "border-line",
  ]);
});

it("draws the field bare: no ring and no background of its own", () => {
  expect(classes(framedField).sort()).toEqual(["bg-transparent", "outline-none"]);
});

it("keeps every class through cn, beside a frame's or a field's own", () => {
  // tailwind-merge drops what it reads as an earlier class of the same kind.
  const frame = classes(cn(fieldFrame, "rounded-lg bg-raised focus-within:border-control"));
  for (const c of classes(fieldFrame)) expect(frame).toContain(c);
  const field = classes(cn(framedField, "min-w-0 flex-1 text-fg placeholder:text-muted"));
  for (const c of classes(framedField)) expect(field).toContain(c);
});
