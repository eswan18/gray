import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { setMedia } from "@/test/media";
import { resolveTheme, THEME_KEY, ThemeProvider, useTheme, type ThemeChoice } from "@/theme/theme";
import { palette } from "@/theme/tokens";

function Probe() {
  const { choice, theme, setChoice } = useTheme();
  return (
    <div>
      <p>
        choice {choice}, theme {theme}
      </p>
      {(["system", "light", "dark"] as const).map((c: ThemeChoice) => (
        <button key={c} type="button" onClick={() => setChoice(c)}>
          {c}
        </button>
      ))}
    </div>
  );
}

const html = () => document.documentElement;
const themeColor = () =>
  document.head.querySelector<HTMLMetaElement>('meta[name="theme-color"]')!.content;

beforeEach(() => {
  // index.html has this meta; the provider keeps it in step.
  const meta = document.createElement("meta");
  meta.name = "theme-color";
  meta.content = palette.light.bg;
  document.head.append(meta);
});

afterEach(() => {
  document.head.querySelectorAll('meta[name="theme-color"]').forEach((m) => m.remove());
});

it("resolves each choice to a theme", () => {
  expect(resolveTheme("system", false)).toBe("light");
  expect(resolveTheme("system", true)).toBe("dark");
  expect(resolveTheme("light", false)).toBe("light");
  expect(resolveTheme("light", true)).toBe("light");
  expect(resolveTheme("dark", false)).toBe("dark");
  expect(resolveTheme("dark", true)).toBe("dark");
});

it("follows a dark system when nothing is stored", () => {
  setMedia({ dark: true });
  render(
    <ThemeProvider>
      <Probe />
    </ThemeProvider>,
  );
  expect(screen.getByText("choice system, theme dark")).toBeInTheDocument();
  expect(html()).toHaveAttribute("data-theme", "dark");
  expect(html().style.colorScheme).toBe("dark");
  expect(themeColor()).toBe(palette.dark.bg);
});

it("prefers a stored choice to the system's", () => {
  localStorage.setItem(THEME_KEY, "light");
  setMedia({ dark: true });
  render(
    <ThemeProvider>
      <Probe />
    </ThemeProvider>,
  );
  expect(html()).toHaveAttribute("data-theme", "light");
  expect(themeColor()).toBe(palette.light.bg);
});

it("follows the system as it changes while the choice is system", () => {
  render(
    <ThemeProvider>
      <Probe />
    </ThemeProvider>,
  );
  expect(html()).toHaveAttribute("data-theme", "light");
  act(() => setMedia({ dark: true }));
  expect(html()).toHaveAttribute("data-theme", "dark");
  expect(themeColor()).toBe(palette.dark.bg);
  act(() => setMedia({ dark: false }));
  expect(html()).toHaveAttribute("data-theme", "light");
  expect(themeColor()).toBe(palette.light.bg);
});

it("keeps both of index.html's theme colours, for a light and a dark system, at the theme's", async () => {
  // index.html starts each at its system theme's background, before this
  // runs; once a theme is chosen, the frame is that theme's whatever the
  // system's.
  const dark = document.createElement("meta");
  dark.name = "theme-color";
  dark.media = "(prefers-color-scheme: dark)";
  dark.content = palette.dark.bg;
  document.head.append(dark);
  const contents = () =>
    [...document.head.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')].map(
      (m) => m.content,
    );
  const user = userEvent.setup();
  render(
    <ThemeProvider>
      <Probe />
    </ThemeProvider>,
  );
  expect(contents()).toEqual([palette.light.bg, palette.light.bg]);
  await user.click(screen.getByRole("button", { name: "dark" }));
  expect(contents()).toEqual([palette.dark.bg, palette.dark.bg]);
});

it("stores a choice and applies it, and then ignores the system", async () => {
  const user = userEvent.setup();
  render(
    <ThemeProvider>
      <Probe />
    </ThemeProvider>,
  );
  await user.click(screen.getByRole("button", { name: "dark" }));
  expect(localStorage.getItem(THEME_KEY)).toBe("dark");
  expect(html()).toHaveAttribute("data-theme", "dark");
  expect(html().style.colorScheme).toBe("dark");
  expect(themeColor()).toBe(palette.dark.bg);
  act(() => setMedia({ dark: false }));
  expect(html()).toHaveAttribute("data-theme", "dark");

  await user.click(screen.getByRole("button", { name: "system" }));
  expect(localStorage.getItem(THEME_KEY)).toBe("system");
  expect(html()).toHaveAttribute("data-theme", "light");
});

it("still renders, and follows the system, when storage throws", async () => {
  const denied = () => {
    throw new DOMException("The operation is insecure.", "SecurityError");
  };
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(denied);
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(denied);
  setMedia({ dark: true });
  const user = userEvent.setup();
  render(
    <ThemeProvider>
      <Probe />
    </ThemeProvider>,
  );
  expect(html()).toHaveAttribute("data-theme", "dark");
  await user.click(screen.getByRole("button", { name: "light" }));
  expect(screen.getByText("choice light, theme light")).toBeInTheDocument();
  expect(html()).toHaveAttribute("data-theme", "light");
});

it("refuses useTheme outside the provider", () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  expect(() => render(<Probe />)).toThrow(/ThemeProvider/);
});
