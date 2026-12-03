import { cn } from "@/ui/cn";

it("joins classes and drops falsy ones", () => {
  expect(cn("a", false, null, undefined, "b", { c: true, d: false })).toBe("a b c");
});

it("lets a later utility win over an earlier one of its kind", () => {
  expect(cn("px-2", "px-3")).toBe("px-3");
  expect(cn("text-fg", "text-warn")).toBe("text-warn");
});

it("keeps the app's text sizes apart from its text colours", () => {
  // tailwind-merge would otherwise read text-meta as a colour and drop it.
  expect(cn("text-meta", "text-muted")).toBe("text-meta text-muted");
  expect(cn("text-badge text-fg", "text-sql")).toBe("text-fg text-sql");
});
