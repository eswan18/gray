import type { ReactNode } from "react";

import type { Layout } from "@/lib/use-layout";

/**
 * MOUNTING POINT for the keyboard's page-wide shortcuts (plan Task 16).
 * The shell renders this once, inside the session gate. Task 16 replaces
 * this export with its bindings (n, /, j, k, x, Enter, Escape, ?; desktop
 * only) and the "Keyboard shortcuts" dialog. Until then: nothing.
 */
export const ShellShortcuts: (props: { layout: Layout }) => ReactNode = () => null;

/**
 * MOUNTING POINT for the keyboard's selection over the home's rows (plan
 * Task 16). The home screen calls this with the ids of the rows on screen,
 * in the order they are read (the sections in turn; a Coming up day's only
 * while it is open), and passes selectedId to the rows, which show it with
 * the chip background. Task 16 replaces this export's body with
 * useSelection(ids) and shares next, prev and select with its bindings.
 * Until then nothing is selected.
 */
export const useHomeSelection: (ids: readonly string[]) => { selectedId: string | null } = () => ({
  selectedId: null,
});
