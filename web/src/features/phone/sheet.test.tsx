import * as Dialog from "@radix-ui/react-dialog";
import { act, render, screen } from "@testing-library/react";
import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { SheetContent } from "@/features/phone/sheet";
import { expectPhoneSheet } from "@/test/sheet";
import { sheet } from "@/ui/surface";

type FakeViewport = EventTarget & {
  height: number;
  offsetTop: number;
  pageTop: number;
  scale: number;
};
function visualViewport(height: number, offsetTop = 0, pageTop = offsetTop): FakeViewport {
  const vv = Object.assign(new EventTarget(), {
    height,
    offsetTop,
    pageTop,
    scale: 1,
    width: 390,
  });
  Object.defineProperty(window, "visualViewport", { configurable: true, value: vv });
  return vv;
}
function layout(height: number) {
  Object.defineProperty(document.documentElement, "clientHeight", {
    configurable: true,
    value: height,
  });
}
afterEach(() => {
  Object.defineProperty(window, "visualViewport", { configurable: true, value: undefined });
  Object.defineProperty(document.documentElement, "clientHeight", { configurable: true, value: 0 });
  Object.defineProperty(window, "scrollY", { configurable: true, value: 0 });
  vi.restoreAllMocks();
});

function Sheet(props: Omit<Parameters<typeof SheetContent>[0], "children">) {
  return (
    <Dialog.Root open>
      <Dialog.Portal>
        <SheetContent aria-label="A sheet" aria-describedby={undefined} {...props}>
          <Dialog.Title>A sheet</Dialog.Title>
        </SheetContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

const dialog = () => screen.getByRole("dialog", { name: "A sheet" });

describe("a phone's sheet", () => {
  it("is drawn on the sheet surface, and marked as a phone's sheet for the toasts (ui/toast.tsx)", () => {
    render(<Sheet />);
    expectPhoneSheet(dialog());
    expect(dialog()).toHaveClass(...sheet.split(" "));
  });

  it("has one box, a 44 px strip past the safe area below the screen's top down to its bottom, over every other layer", () => {
    render(<Sheet />);
    expect(dialog()).toHaveClass("top-[calc(44px+env(safe-area-inset-top))]", "bottom-0", "z-50");
    expect(dialog().className).not.toMatch(/max-h-|\bh-/);
    expect(dialog().style.getPropertyValue("--sheet-covered")).toBe("0px");
  });

  it("as the task's, has the same box, a layer under what it opens", () => {
    render(<Sheet layer="task" />);
    expectPhoneSheet(dialog());
    expect(dialog()).toHaveClass("top-[calc(44px+env(safe-area-inset-top))]", "z-40");
    expect(dialog()).not.toHaveClass("z-50");
  });

  it("neither moves nor changes size as the on-screen keyboard comes and goes: it says what the keyboard covers", () => {
    layout(768);
    const vv = visualViewport(400);
    render(<Sheet />);
    const box = dialog().className;
    expect(dialog().style.bottom).toBe("");
    expect(dialog().style.height).toBe("");
    expect(dialog().style.maxHeight).toBe("");
    expect(dialog().style.getPropertyValue("--sheet-covered")).toBe("368px");
    act(() => {
      vv.height = 768;
      vv.dispatchEvent(new Event("resize"));
    });
    expect(dialog().className).toBe(box);
    expect(dialog().style.bottom).toBe("");
    expect(dialog().style.getPropertyValue("--sheet-covered")).toBe("0px");
  });

  it("keeps a sheet's own classes and style", () => {
    visualViewport(400);
    render(<Sheet className="gap-3 px-4" style={{ paddingBottom: 16, translate: "0 10px" }} />);
    expect(dialog()).toHaveClass("gap-3", "px-4", "z-50");
    expect(dialog().style.paddingBottom).toBe("16px");
    expect(dialog().style.translate).toBe("0px 10px");
  });

  it("holds the page where it was scrolled to while open, and puts it back as it closes", () => {
    const scrollTo = vi.spyOn(window, "scrollTo").mockImplementation(() => {});
    Object.defineProperty(window, "scrollY", { configurable: true, value: 240 });
    const { unmount } = render(<Sheet />);
    expect(document.body.style.position).toBe("fixed");
    expect(document.body.style.top).toBe("-240px");
    unmount();
    expect(document.body.style.position).toBe("");
    expect(document.body.style.top).toBe("");
    expect(scrollTo).toHaveBeenCalledWith(0, 240);
  });

  it("holds it once for a sheet opened over another, until the last closes", () => {
    const scrollTo = vi.spyOn(window, "scrollTo").mockImplementation(() => {});
    Object.defineProperty(window, "scrollY", { configurable: true, value: 120 });
    const first = render(<Sheet />);
    Object.defineProperty(window, "scrollY", { configurable: true, value: 0 });
    const second = render(<Sheet layer="task" />);
    expect(document.body.style.top).toBe("-120px");
    second.unmount();
    expect(document.body.style.position).toBe("fixed");
    expect(scrollTo).not.toHaveBeenCalled();
    first.unmount();
    expect(document.body.style.position).toBe("");
    expect(scrollTo).toHaveBeenCalledWith(0, 120);
  });
});

// Every phone sheet is a SheetContent: only it marks a sheet for the
// toasts, and only the surface holds a sheet's look, so that a new sheet
// gets both by construction or is caught here.
describe("phone sheets are drawn one way", () => {
  const src = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
  function filesUnder(dir: string): string[] {
    return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
      const full = path.join(dir, entry.name);
      return entry.isDirectory() ? filesUnder(full) : [full];
    });
  }
  const app = filesUnder(src)
    .filter(
      (f) =>
        /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) && !f.includes(`${path.sep}test${path.sep}`),
    )
    .map((f) => path.relative(src, f).split(path.sep).join("/"));
  const naming = (text: string) =>
    app.filter((f) => readFileSync(path.join(src, f), "utf8").includes(text)).sort();

  it("reads the app's files", () => {
    expect(app).toEqual(expect.arrayContaining(["features/phone/sheet.tsx", "ui/surface.ts"]));
  });

  it("marks a sheet only in SheetContent (the toasts read the mark)", () => {
    expect(naming("data-phone-sheet")).toEqual(["features/phone/sheet.tsx", "ui/toast.tsx"]);
  });

  it("holds a sheet's look only in the surface", () => {
    expect(naming("rounded-t-2xl")).toEqual(["ui/surface.ts"]);
    expect(naming("starting:translate-y-full")).toEqual(["ui/surface.ts"]);
  });
});
