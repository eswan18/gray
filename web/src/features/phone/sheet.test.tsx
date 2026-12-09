import * as Dialog from "@radix-ui/react-dialog";
import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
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
function visualViewport(height: number, offsetTop = 0): FakeViewport {
  const vv = Object.assign(new EventTarget(), {
    height,
    offsetTop,
    pageTop: offsetTop,
    scale: 1,
    width: 390,
  });
  Object.defineProperty(window, "visualViewport", { configurable: true, value: vv });
  return vv;
}
afterEach(() => {
  Object.defineProperty(window, "visualViewport", { configurable: true, value: undefined });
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

  it("fits its content, leaving 24 px of the page above it, over every other layer", () => {
    render(<Sheet />);
    expect(dialog()).toHaveClass("z-50", "max-h-[calc(100dvh-24px)]");
    // No visualViewport: CSS alone places it.
    expect(dialog().getAttribute("style") ?? "").not.toMatch(/bottom|height/);
  });

  it("sits on the visible area's foot, within its height, as the on-screen keyboard comes and goes", () => {
    // jsdom's window is 768 px tall; the keyboard takes 368 of them.
    const vv = visualViewport(400);
    render(<Sheet />);
    expect(dialog().style.bottom).toBe("368px");
    expect(dialog().style.maxHeight).toBe("376px");
    act(() => {
      vv.height = 768;
      vv.dispatchEvent(new Event("resize"));
    });
    expect(dialog().style.bottom).toBe("0px");
    expect(dialog().style.maxHeight).toBe("744px");
  });

  it("as the task's, fills the window but a 44 px strip past the safe area, under what it opens", () => {
    render(<Sheet height="full" />);
    expectPhoneSheet(dialog());
    expect(dialog()).toHaveClass("z-40", "h-[calc(100dvh-44px-env(safe-area-inset-top))]");
    expect(dialog()).not.toHaveClass("z-50");
    expect(dialog().className).not.toMatch(/max-h-/);
  });

  it("as the task's, takes the visible area's height less the strip", () => {
    visualViewport(400);
    render(<Sheet height="full" />);
    expect(dialog().style.bottom).toBe("368px");
    expect(dialog().style.height).toBe("calc(400px - 44px - env(safe-area-inset-top))");
    expect(dialog().style.maxHeight).toBe("");
  });

  it("keeps a sheet's own classes and style beside its placement", () => {
    visualViewport(400);
    render(<Sheet className="gap-3 px-4" style={{ paddingBottom: 16, translate: "0 10px" }} />);
    expect(dialog()).toHaveClass("gap-3", "px-4", "z-50");
    expect(dialog().style.bottom).toBe("368px");
    expect(dialog().style.paddingBottom).toBe("16px");
    expect(dialog().style.translate).toBe("0px 10px");
  });

  // Safari draws its bars and the keyboard's over the page's foot, and
  // beneath them the document, but no fixed element.
  const foot = () => document.querySelector<HTMLElement>("[data-sheet-foot]");

  it("lays its foot in the document from the visible area's bottom down, moving as the sheet does", () => {
    const vv = visualViewport(400, 100);
    render(<Sheet style={{ translate: "0 10px" }} />);
    const f = foot();
    expect(f).not.toBeNull();
    expect(f).toHaveAttribute("aria-hidden", "true");
    expect(f).toHaveClass("absolute", "inset-x-0", "h-lvh", "bg-raised", "z-50");
    expect(f?.style.top).toBe("500px");
    expect(f?.style.translate).toBe("0px 10px");
    act(() => {
      vv.pageTop = 0;
      vv.height = 768;
      vv.dispatchEvent(new Event("resize"));
    });
    expect(foot()?.style.top).toBe("768px");
  });

  it("takes a press on its foot for its own: the sheet stays open, as a press on the scrim closes it", async () => {
    visualViewport(400);
    const onOpenChange = vi.fn();
    // jsdom has no stylesheet: the foot's pointer-events-auto is not seen.
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    render(
      <Dialog.Root open onOpenChange={onOpenChange}>
        <Dialog.Portal>
          <Dialog.Overlay data-testid="scrim" />
          <SheetContent aria-label="A sheet" aria-describedby={undefined}>
            <Dialog.Title>A sheet</Dialog.Title>
          </SheetContent>
        </Dialog.Portal>
      </Dialog.Root>,
    );
    const f = foot();
    expect(f).not.toBeNull();
    if (f) await user.click(f);
    expect(onOpenChange).not.toHaveBeenCalled();
    await user.click(screen.getByTestId("scrim"));
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("has no foot where there is no visualViewport", () => {
    render(<Sheet />);
    expect(foot()).toBeNull();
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
    expect(naming("rounded-t-lg")).toEqual(["ui/surface.ts"]);
    expect(naming("starting:translate-y-full")).toEqual(["ui/surface.ts"]);
  });
});
