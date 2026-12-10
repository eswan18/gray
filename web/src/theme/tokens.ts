export type ThemeName = "light" | "dark";
export type Token = keyof (typeof palette)["light"];

/**
 * The palette. index.css declares the
 * same values; tokens.test.ts holds them equal and computes every pair's
 * contrast. line and lineStrong are decorative rules, never the only sign of
 * a control, so they are in no pair; nor is scrim, which lies at 40% over
 * the page under a modal (ui/surface.ts) and dims it in either theme, as
 * inverse, light in the dark theme, would not.
 *
 * The grays step from the page (bg) to the sheets the rows lie on
 * (raised), then chip and chipStrong (a row's highlight, a count's or P3's
 * pill), mid (P2's pill, the date tile's strip, the slab's quieter words)
 * and inverse, the slab and the strongest pills (P1, a time). In the dark
 * theme the same steps run the other way round, the slab and P1 light on
 * the dark page. warnTint is the overdue pill's ground, under warn's words.
 */
export const palette = {
  light: {
    bg: "#F3F3F1",
    raised: "#FFFFFF",
    fg: "#141413",
    muted: "#5A5A54",
    body: "#3C3C38",
    line: "#EBEBE7",
    lineStrong: "#D9D9D3",
    control: "#85857E",
    chip: "#EDEDE9",
    chipStrong: "#DEDED9",
    mid: "#B9B9B4",
    warn: "#A8421C",
    warnTint: "#F7E5DD",
    inverse: "#141413",
    onInverse: "#FFFFFF",
    focus: "#141413",
    scrim: "#141413",
  },
  dark: {
    bg: "#0F0F0E",
    raised: "#1B1B19",
    fg: "#EDEDEA",
    muted: "#A3A39C",
    body: "#C9C9C3",
    line: "#2A2A27",
    lineStrong: "#3A3A36",
    control: "#77776F",
    chip: "#282826",
    chipStrong: "#33332F",
    mid: "#5C5C56",
    warn: "#F0946A",
    warnTint: "#3B241A",
    inverse: "#EDEDEA",
    onInverse: "#141413",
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
  ["onInverse", "inverse"], // the slab's words, a time's pill, P1's
  ["mid", "inverse"], // the slab's count line
  ["raised", "warn"], // an overdue date's tile: its month on the warning's strip
  ["fg", "chipStrong"], // a section's count, in its pill
  ["fg", "mid"], // P2's pill; the date tile's month on its strip
  ["warn", "warnTint"], // the overdue pill: "2 days late"
];

/** Non-text that identifies a control or its state, on what it sits on: 3:1 or more (WCAG 1.4.11). */
export const controlPairs: ReadonlyArray<readonly [Token, Token]> = [
  ["control", "bg"],
  ["control", "raised"],
  ["control", "chip"],
  ["focus", "bg"],
  ["focus", "raised"],
  ["focus", "chip"],
  ["muted", "bg"], // a quiet control's icon (a query's info, a row's ⋮)
  ["muted", "raised"],
  ["muted", "chip"],
  ["onInverse", "fg"], // a checked checkbox's check, on its fg fill
  ["fg", "raised"], // the checkbox's square, on a sheet
  ["fg", "bg"],
  ["fg", "chip"], // on a selected row
  ["onInverse", "inverse"], // the focus ring on the slab, which takes on-inverse as its focus colour
];
