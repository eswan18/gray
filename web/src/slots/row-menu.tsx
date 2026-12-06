/**
 * Where the app mounts a task row's menu of quick actions (web design 6,
 * "Quick actions"; features/row-menu).
 *
 * The shell renders RowMenuProvider once, around everything it renders:
 * the one menu open at a time, outside every row. Every TaskRow calls
 * useRowMenu, which gives it, on desktop, its ⋮ (MoreButton, at the row's
 * end) and its right-click, and on a phone its long press; and whether its
 * menu is open, which the row shows as current. The keyboard's ".",
 * Shift+F10 and menu key open the focused or selected row's
 * (useOpenRowMenuFromKeys). NoRowMenus wraps rows that are pictures (the
 * introduction's example), which have none.
 */
export {
  MoreButton,
  NoRowMenus,
  RowMenuProvider,
  useOpenRowMenuFromKeys,
  useRowMenu,
} from "@/features/row-menu/row-menu";
