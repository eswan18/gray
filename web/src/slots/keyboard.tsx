/**
 * MOUNTING POINT for the keyboard (plan Task 16), features/keyboard.
 *
 * The shell renders ShellShortcuts once, inside the session gate, within
 * ScreenKeysProvider: the bindings (n, /, j, k, x, Enter, Escape, ?;
 * desktop only) and the "Keyboard shortcuts" dialog.
 *
 * A screen with rows calls useScreenSelection with their ids in reading
 * order and a way to find each one's task, and passes selectedId to its
 * rows, which show it with the chip background: the home (useHomeSelection:
 * the "Just added" strip, then the sections, a Coming up day's rows only
 * while it is open) and the search's results.
 */
export {
  ScreenKeysProvider,
  ShellShortcuts,
  useScreenSelection,
  useScreenSelection as useHomeSelection,
} from "@/features/keyboard/keyboard";
