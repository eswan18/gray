export type ThemeName = "light" | "dark";
export type Token = keyof (typeof palette)["light"];

/**
 * The palette. index.css declares the
 * same values; tokens.test.ts holds them equal and computes every pair's
 * contrast. line and lineStrong are decorative rules, never the only sign of
 * a control, so they are in no pair; nor is scrim, which lies at 40% over
 * the page under a modal (ui/surface.ts) and dims it in either theme, as
 * inverse, light in the dark theme, would not.
 */
export const palette = {
  light: {
    bg: "#FAFAF8",
    raised: "#FFFFFF",
    fg: "#1C1C1A",
    muted: "#62625C",
    body: "#4A4A45",
    line: "#E4E4DF",
    lineStrong: "#D5D5CF",
    control: "#85857E",
    chip: "#F0F0EC",
    warn: "#A8421C",
    inverse: "#1C1C1A",
    onInverse: "#FAFAF8",
    focus: "#1C1C1A",
    scrim: "#1C1C1A",
  },
  dark: {
    bg: "#161615",
    raised: "#1E1E1C",
    fg: "#EDEDEA",
    muted: "#A3A39C",
    body: "#C9C9C3",
    line: "#2E2E2B",
    lineStrong: "#3A3A36",
    control: "#74746E",
    chip: "#242422",
    warn: "#F0946A",
    inverse: "#EDEDEA",
    onInverse: "#161615",
    focus: "#EDEDEA",
    scrim: "#000000",
  },
} as const;

/** Every text colour on every background it is used on: 4.5:1 or more in both themes. */
export const textPairs: ReadonlyArray<readonly [Token, Token]> = [
  ["fg", "bg"],
  ["fg", "raised"],
  ["fg", "chip"],
  ["muted", "bg"],
  ["muted", "raised"],
  ["muted", "chip"],
  ["body", "bg"],
  ["body", "raised"],
  ["warn", "bg"],
  ["warn", "raised"],
  ["warn", "chip"],
  ["onInverse", "inverse"],
  ["raised", "warn"], // an overdue date's tile: its month on the warning's strip
];

/** Non-text that identifies a control or its state, on what it sits on: 3:1 or more (WCAG 1.4.11). */
export const controlPairs: ReadonlyArray<readonly [Token, Token]> = [
  ["control", "bg"],
  ["control", "raised"],
  ["control", "chip"],
  ["focus", "bg"],
  ["focus", "raised"],
  ["focus", "chip"],
  ["muted", "bg"], // the checkbox's ring
  ["muted", "raised"],
  ["muted", "chip"],
  ["onInverse", "fg"], // a checked checkbox's check, on its fg fill
];
