import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { contrast } from "@/theme/contrast";
import { THEME_KEY } from "@/theme/theme";
import { controlPairs, palette, textPairs, type ThemeName, type Token } from "@/theme/tokens";

const web = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (file: string) => readFileSync(path.join(web, file), "utf8");

const themes = ["light", "dark"] as const;

it.each(themes)("every text pair reaches 4.5:1 in %s", (theme) => {
  for (const [text, on] of textPairs) {
    expect(
      contrast(palette[theme][text], palette[theme][on]),
      `${text} on ${on}`,
    ).toBeGreaterThanOrEqual(4.5);
  }
});

it.each(themes)("every control pair reaches 3:1 in %s", (theme) => {
  for (const [mark, on] of controlPairs) {
    expect(
      contrast(palette[theme][mark], palette[theme][on]),
      `${mark} on ${on}`,
    ).toBeGreaterThanOrEqual(3);
  }
});

it.each(themes)(
  "a framed field's focus changes its frame's border by 3:1 or more in %s",
  (theme) => {
    // ui/field-frame.ts: the border is line at rest, control while another
    // control in the frame has focus (quick add's More), and focus while the
    // field has it; WCAG 2.4.13 asks 3:1 between a focus indicator's states.
    for (const was of ["line", "control"] as const) {
      expect(
        contrast(palette[theme].focus, palette[theme][was]),
        `focus against ${was}`,
      ).toBeGreaterThanOrEqual(3);
    }
  },
);

it("computes WCAG's ratios", () => {
  expect(contrast("#000000", "#FFFFFF")).toBeCloseTo(21, 5);
  expect(contrast("#FFFFFF", "#000000")).toBeCloseTo(21, 5);
  expect(contrast("#777777", "#777777")).toBeCloseTo(1, 5);
  expect(contrast("#62625C", "#FAFAF8")).toBeCloseTo(5.87, 2); // light muted on light bg
  expect(contrast("#F0946A", "#161615")).toBeCloseTo(7.89, 2); // dark warn on dark bg
  expect(contrast("#A8421C", "#1C1C1A")).toBeLessThan(4.5); // why a toast never uses warn
});

it("both themes have the same tokens, each a #RRGGBB colour", () => {
  expect(Object.keys(palette.dark).sort()).toEqual(Object.keys(palette.light).sort());
  for (const theme of themes) {
    for (const [token, value] of Object.entries(palette[theme])) {
      expect(value, `${theme} ${token}`).toMatch(/^#[0-9A-F]{6}$/);
    }
  }
});

it("checks every token that is text or a control's mark on something", () => {
  const used = new Set<Token>([...textPairs, ...controlPairs].flat());
  // Rules, and the scrim under a modal: never text, never a control's only sign.
  const decorative: Token[] = ["line", "lineStrong", "scrim"];
  for (const token of Object.keys(palette.light) as Token[]) {
    if (decorative.includes(token)) continue;
    expect(used.has(token), token).toBe(true);
  }
});

const kebab = (token: string) => token.replace(/[A-Z]/g, (c) => `-${c.toLowerCase()}`);

/** The --gray-<name>: #hex declarations of the first block whose selector is exactly selector. */
function declaredIn(css: string, selector: RegExp): Record<string, string> {
  const match = selector.exec(css);
  if (!match) throw new Error(`index.css has no block ${selector}`);
  const body = css.slice(match.index + match[0].length, css.indexOf("}", match.index));
  return Object.fromEntries(
    [...body.matchAll(/--gray-([a-z-]+):\s*(#[0-9a-fA-F]{6})\s*;/g)].map(([, name, hex]) => [
      name,
      hex.toUpperCase(),
    ]),
  );
}

function expected(theme: ThemeName): Record<string, string> {
  return Object.fromEntries(
    Object.entries(palette[theme]).map(([token, hex]) => [kebab(token), hex.toUpperCase()]),
  );
}

it("index.css declares the palette", () => {
  const css = read("src/index.css");
  expect(declaredIn(css, /:root,\s*:root\[data-theme="light"\][^{]*\{/)).toEqual(expected("light"));
  expect(declaredIn(css, /\n:root\[data-theme="dark"\],[^{]*\{/)).toEqual(expected("dark"));
  expect(
    declaredIn(
      css,
      /@media \(prefers-color-scheme: dark\)\s*\{\s*:root:not\(\[data-theme\]\)[^{]*\{/,
    ),
  ).toEqual(expected("dark"));
});

it("index.css draws the slab in the other theme, and what it opens in the page's", () => {
  // The slab's own selectors are in the other theme's block, so that its
  // pairs are the ones this file checks for that theme.
  const css = read("src/index.css");
  const selectorsOf = (open: RegExp) => {
    const match = open.exec(css);
    if (!match) throw new Error(`index.css has no block ${open}`);
    return match[0].replace(/\s+/g, " ");
  };
  const light = selectorsOf(/:root,\s*:root\[data-theme="light"\][^{]*\{/);
  expect(light).toContain(':root[data-theme="dark"] [data-slab],');
  expect(light).toContain(':root:not([data-theme="dark"]) [data-slab] [data-unslab]');
  const dark = selectorsOf(/\n:root\[data-theme="dark"\],[^{]*\{/);
  expect(dark).toContain(':root:not([data-theme="dark"]) [data-slab],');
  expect(dark).toContain(':root[data-theme="dark"] [data-slab] [data-unslab]');
  const system = selectorsOf(
    /@media \(prefers-color-scheme: dark\)\s*\{\s*:root:not\(\[data-theme\]\)[^{]*\{/,
  );
  expect(system).toContain(":root:not([data-theme]) [data-slab] [data-unslab]");
  expect(declaredIn(css, /\n {2}:root:not\(\[data-theme\]\) \[data-slab\] \{/)).toEqual(
    expected("light"),
  );
});

it("index.css gives Tailwind every token, and no other colour", () => {
  const css = read("src/index.css");
  const theme = /@theme inline\s*\{([\s\S]*?)\n\}/.exec(css);
  expect(theme, "an @theme inline block").not.toBeNull();
  const colours = Object.fromEntries(
    [...theme![1].matchAll(/--color-([a-z-]+):\s*var\(--gray-([a-z-]+)\);/g)].map(([, a, b]) => [
      a,
      b,
    ]),
  );
  const names = Object.keys(palette.light).map(kebab);
  expect(colours).toEqual(Object.fromEntries(names.map((n) => [n, n])));
  expect(theme![1]).toMatch(/--color-\*:\s*initial;/);
});

it("theme.js uses the provider's storage key", () => {
  expect(read("public/theme.js")).toContain(`"${THEME_KEY}"`);
});

it("index.html's theme-color is the light background, as before theme.js runs", () => {
  const html = read("index.html");
  const meta = /<meta name="theme-color" content="(#[0-9A-Fa-f]{6})"/.exec(html);
  expect(meta?.[1].toUpperCase()).toBe(palette.light.bg);
});
