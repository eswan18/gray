import { act, render, screen } from "@testing-library/react";
import { useEffect, useState } from "react";

import { sectionHeadingRoom, sectionHeadingText } from "@/ui/section-heading";
import { BLINK_MS, Skeleton, SkeletonRows, SkeletonSection, SkeletonSections } from "@/ui/skeleton";

beforeEach(() => {
  vi.useFakeTimers();
});

const region = () => document.querySelector("[data-skeleton]");
const shapes = () => region()?.querySelector('[aria-hidden="true"]');

describe("a skeleton", () => {
  it("is unseen and unsaid for a blink, then seen and said once", () => {
    render(
      <Skeleton label="Loading your tasks…">
        <SkeletonRows layout="desktop" count={3} />
      </Skeleton>,
    );
    expect(region()).toHaveAttribute("aria-busy", "true");
    expect(shapes()).toHaveClass("invisible");
    expect(screen.getByRole("status")).toHaveTextContent("");
    act(() => vi.advanceTimersByTime(BLINK_MS - 1));
    expect(shapes()).toHaveClass("invisible");
    expect(screen.getByRole("status")).toHaveTextContent("");
    act(() => vi.advanceTimersByTime(1));
    expect(shapes()).not.toHaveClass("invisible");
    expect(screen.getByRole("status")).toHaveTextContent("Loading your tasks…");
    expect(screen.getAllByRole("status")).toHaveLength(1);
  });

  it("is never seen when the data comes within the blink, and never waits for it", () => {
    const seen: boolean[] = [];
    function Screen() {
      const [data, setData] = useState<string | null>(null);
      useEffect(() => {
        const t = setTimeout(() => setData("Water plants"), 60);
        return () => clearTimeout(t);
      }, []);
      useEffect(() => {
        const el = region();
        if (el) seen.push(el.hasAttribute("data-shown"));
      });
      return data ? <p>{data}</p> : <SkeletonSections layout="desktop" />;
    }
    render(<Screen />);
    act(() => vi.advanceTimersByTime(60));
    // The data, at once: not held back for the skeleton.
    expect(screen.getByText("Water plants")).toBeInTheDocument();
    act(() => vi.advanceTimersByTime(1000));
    expect(seen.length).toBeGreaterThan(0);
    expect(seen.every((s) => !s)).toBe(true);
    expect(region()).toBeNull();
  });

  it("holds nothing that takes focus, its shapes hidden from assistive technology", () => {
    render(<SkeletonSections layout="phone" />);
    act(() => vi.advanceTimersByTime(BLINK_MS));
    expect(region()?.querySelectorAll("button, a, input, [tabindex]")).toHaveLength(0);
    expect(shapes()).toHaveAttribute("aria-hidden", "true");
  });

  it.each(["desktop", "phone"] as const)(
    "draws a section as Section does: its heading's line, the room under it, then rows, and no line of SQL (%s)",
    (layout) => {
      const { container } = render(<SkeletonSection layout={layout} rows={2} />);
      const section = container.firstElementChild!;
      const [line, rows] = [...section.children];
      expect(section.children).toHaveLength(2);
      // The heading's line, in the heading's words' line box, and the same
      // room under it as the section's heading leaves (section.tsx).
      expect(line).toHaveClass(sectionHeadingRoom(layout));
      expect(line.querySelectorAll("[data-placeholder]")).toHaveLength(1);
      expect(line.firstElementChild).toHaveClass(...sectionHeadingText.split(" "));
      expect(rows.tagName).toBe("UL");
      expect(rows.children).toHaveLength(2);
      expect(section.querySelector(".font-mono")).toBeNull();
    },
  );

  it("breathes only where motion is welcome", () => {
    render(<SkeletonRows layout="desktop" count={1} />);
    for (const bar of document.querySelectorAll("[data-placeholder]")) {
      expect(bar.className).toContain("motion-safe:animate-skeleton");
      expect(bar.className).not.toMatch(/(^|\s)animate-/);
    }
  });
});
