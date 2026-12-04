import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";

import { palette, type ThemeName } from "@/theme/tokens";

/** Where the reader's choice is kept. public/theme.js reads the same key. */
export const THEME_KEY = "gray:theme";
export type ThemeChoice = "system" | "light" | "dark";

const DARK_QUERY = "(prefers-color-scheme: dark)";

/** The theme a choice gives, the system's when the choice is "system". */
export function resolveTheme(choice: ThemeChoice, systemDark: boolean): ThemeName {
  if (choice === "system") return systemDark ? "dark" : "light";
  return choice;
}

// Storage is read and written in try/catch: a private window or blocked
// site data throws, and the theme then follows the system for this visit.
function readChoice(): ThemeChoice {
  try {
    const stored = window.localStorage.getItem(THEME_KEY);
    if (stored === "system" || stored === "light" || stored === "dark") return stored;
  } catch {
    // No storage: the default.
  }
  return "system";
}

function writeChoice(choice: ThemeChoice) {
  try {
    window.localStorage.setItem(THEME_KEY, choice);
  } catch {
    // No storage: the choice lasts until the page is left.
  }
}

function darkQuery(): MediaQueryList | undefined {
  try {
    return window.matchMedia(DARK_QUERY);
  } catch {
    return undefined;
  }
}

// The system's preference, as an external store React reads and follows.
function subscribeToSystem(onChange: () => void): () => void {
  const query = darkQuery();
  if (!query) return () => {};
  query.addEventListener("change", onChange);
  return () => query.removeEventListener("change", onChange);
}

function systemIsDark(): boolean {
  return darkQuery()?.matches ?? false;
}

/** Puts the theme on <html>, as public/theme.js does before first paint, and on the browser's UI. */
function applyTheme(theme: ThemeName) {
  const root = document.documentElement;
  root.setAttribute("data-theme", theme);
  root.style.colorScheme = theme;
  // index.html has one for a light system and one for a dark; the browser
  // uses whichever matches, so both take the chosen theme's.
  for (const meta of document.head.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')) {
    meta.content = palette[theme].bg;
  }
}

type ThemeContextValue = {
  choice: ThemeChoice;
  theme: ThemeName;
  setChoice(choice: ThemeChoice): void;
};

const ThemeContext = createContext<ThemeContextValue | null>(null);

/**
 * Holds the reader's choice (system, light or dark, remembered on the
 * device), follows the system's (prefers-color-scheme) while the choice is
 * "system", and keeps <html>'s data-theme and color-scheme and
 * <meta name="theme-color"> (the theme's bg) in step.
 */
export function ThemeProvider({ children }: { children: ReactNode }) {
  const [choice, setChoiceState] = useState<ThemeChoice>(readChoice);
  const systemDark = useSyncExternalStore(subscribeToSystem, systemIsDark);

  const theme = resolveTheme(choice, systemDark);
  useLayoutEffect(() => applyTheme(theme), [theme]);

  const setChoice = useCallback((next: ThemeChoice) => {
    setChoiceState(next);
    writeChoice(next);
  }, []);

  const value = useMemo(() => ({ choice, theme, setChoice }), [choice, theme, setChoice]);
  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

/** The reader's choice, the theme it gives, and a way to change it. */
export function useTheme(): ThemeContextValue {
  const value = useContext(ThemeContext);
  if (!value) throw new Error("useTheme is used outside ThemeProvider");
  return value;
}
