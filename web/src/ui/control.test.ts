import { control, controlClass } from "@/ui/control";

it("draws the global focus ring over the field's own border, so the two read as one frame", () => {
  // index.css's ring is 2 px; 1 px in from the border's outer edge it
  // covers the 1 px border and adds 1 px outside it: a framed field's
  // focus (ui/field-frame.ts), with nothing between the two.
  for (const style of [control, controlClass]) {
    expect(style.split(" ")).toContain("focus-visible:-outline-offset-1");
  }
});

it("is 32 px tall as a one-line control, a text button's height", () => {
  expect(controlClass.split(" ")).toContain("h-8");
});
