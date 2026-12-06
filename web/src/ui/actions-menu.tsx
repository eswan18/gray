import * as Dialog from "@radix-ui/react-dialog";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { EllipsisVertical, X } from "lucide-react";
import {
  useRef,
  useState,
  type ComponentProps,
  type CSSProperties,
  type ReactElement,
} from "react";

import { useVisibleArea } from "@/features/phone/viewport";
import type { Layout } from "@/lib/use-layout";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { popover, scrim } from "@/ui/surface";

/** One of a menu's actions: its words ("Rename…"), what it does, and whether it takes something away (drawn in the warning colour). */
export type MenuAction = { label: string; onSelect(): void; danger?: boolean };

export type ActionsMenuProps = {
  /** Names the menu, and on a phone its sheet: "Actions for the project “Work”". */
  name: string;
  /** The sheet's heading on a phone: the thing's own name. */
  title: string;
  actions: readonly MenuAction[];
  layout: Layout;
  /** The button that opens it (MoreButton, a label's chip), which says what it opens and gets focus back when it closes. */
  children: ReactElement;
};

/** The menu's box: a popover (ui/surface.ts), as the account menu's and a row's. */
const menuClass = cn(popover, "z-50 min-w-[180px] max-w-[min(320px,calc(100vw-16px))] p-1");

/** An item: 32 px tall at least, past the 24 px a target needs (WCAG 2.5.8). */
const itemClass = cn(
  "flex min-h-8 cursor-default items-center gap-2 rounded-md px-3 py-1.5 outline-none select-none",
  "data-[highlighted]:bg-chip",
);

/** One of the sheet's actions: a whole line, 44 px tall at least, as a row's sheet's. */
const lineClass = cn(
  "flex min-h-11 w-full items-center gap-3 px-4 py-2 text-left",
  "hover:bg-chip active:bg-chip",
);

/** The least room the sheet leaves above itself, so the page behind still shows (the add sheet's). */
const SHEET_TOP_GAP = 24;

/**
 * The menu of a thing's few actions (phase 2 design 6.8, "Menus"): on a
 * project's or a filter's row on the Manage screen, the ⋮ (MoreButton);
 * on a label's chip, the chip. On desktop Radix's dropdown on the popover
 * surface, not modal, as the account menu's and a row's are: arrow keys,
 * Home, End, Enter and Escape are Radix's, and a key that opens it starts
 * it on its first item. On a phone a sheet over the page, as a row's
 * menu's is: a modal dialog of the menu's name, its heading the thing's
 * name, a line of 44 px for each action and Close, focus starting on the
 * first line.
 *
 * An action chosen runs once the menu or sheet has closed, instead of
 * focus going back to the button that opened it: what the action opens (a
 * rename's field, a question) then takes focus from there, and nothing of
 * the menu's is left to take it back. Closed without a choice (Escape,
 * Close, a press elsewhere), focus goes back to the button.
 */
export function ActionsMenu(props: ActionsMenuProps) {
  return props.layout === "phone" ? <PhoneActions {...props} /> : <DesktopActions {...props} />;
}

/** Calls the action chosen as the menu's focus would go back, instead of it: a choice, then the close. */
function useChosen() {
  const next = useRef<(() => void) | null>(null);
  return {
    choose(action: MenuAction) {
      next.current = action.onSelect;
    },
    onCloseAutoFocus(e: Event) {
      const run = next.current;
      if (run === null) return;
      next.current = null;
      e.preventDefault();
      run();
    },
  };
}

function DesktopActions({ name, actions, children }: ActionsMenuProps) {
  const chosen = useChosen();
  return (
    <DropdownMenu.Root modal={false}>
      <DropdownMenu.Trigger asChild>{children}</DropdownMenu.Trigger>
      {/* Not portalled: the menu stays in the page's landmark (axe's region
          rule), and Radix places it with position: fixed. */}
      <DropdownMenu.Content
        aria-label={name}
        aria-labelledby={undefined}
        align="end"
        sideOffset={4}
        collisionPadding={8}
        onCloseAutoFocus={chosen.onCloseAutoFocus}
        className={menuClass}
      >
        {actions.map((a) => (
          <DropdownMenu.Item
            key={a.label}
            className={cn(itemClass, a.danger && "text-warn")}
            onSelect={() => chosen.choose(a)}
          >
            {a.label}
          </DropdownMenu.Item>
        ))}
      </DropdownMenu.Content>
    </DropdownMenu.Root>
  );
}

function PhoneActions({ name, title, actions, children }: ActionsMenuProps) {
  const [open, setOpen] = useState(false);
  const chosen = useChosen();
  const first = useRef<HTMLButtonElement>(null);
  const visible = useVisibleArea();
  const style: CSSProperties | undefined = visible
    ? { bottom: visible.bottom, maxHeight: Math.max(0, visible.height - SHEET_TOP_GAP) }
    : undefined;
  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      <Dialog.Trigger asChild>{children}</Dialog.Trigger>
      <Dialog.Portal>
        <Dialog.Overlay
          className={cn(
            scrim,
            "motion-safe:transition-opacity motion-safe:duration-200 motion-safe:starting:opacity-0",
          )}
        />
        <Dialog.Content
          // A phone's sheet: the toasts lie under its header (ui/toast.tsx).
          data-phone-sheet=""
          aria-label={name}
          aria-labelledby={undefined}
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => {
            e.preventDefault();
            first.current?.focus();
          }}
          onCloseAutoFocus={chosen.onCloseAutoFocus}
          style={style}
          className={cn(
            "fixed inset-x-0 bottom-0 z-50 flex max-h-[calc(100dvh-24px)] flex-col",
            "rounded-t-lg border-t border-line bg-raised text-fg shadow-[0_-4px_14px_rgba(0,0,0,0.12)]",
            "motion-safe:transition-transform motion-safe:duration-200 motion-safe:ease-out",
            "motion-safe:starting:translate-y-full",
          )}
        >
          <div className="flex shrink-0 items-center gap-2 border-b border-line pr-1 pl-4">
            <Dialog.Title dir="auto" className="min-w-0 flex-1 truncate font-semibold">
              {title}
            </Dialog.Title>
            <Dialog.Close asChild>
              <Button variant="icon" size="phone" aria-label="Close">
                <X aria-hidden="true" size={20} />
              </Button>
            </Dialog.Close>
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain py-1 pb-[calc(8px+env(safe-area-inset-bottom))]">
            {actions.map((a, i) => (
              <button
                key={a.label}
                ref={i === 0 ? first : undefined}
                type="button"
                onClick={() => {
                  chosen.choose(a);
                  setOpen(false);
                }}
                className={cn(lineClass, a.danger && "text-warn")}
              >
                {a.label}
              </button>
            ))}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

/**
 * A row's ⋮ on the Manage screen: named by the menu it opens ("Actions for
 * the project “Work”"), drawn always (it is the row's one way to its
 * actions, not a hidden extra), a 32 px target on desktop and 44 px on a
 * phone. Given as ActionsMenu's child, which says what it opens.
 */
export function MoreButton({
  name,
  layout,
  className,
  ...props
}: { name: string; layout: Layout } & Omit<ComponentProps<"button">, "aria-label" | "children">) {
  return (
    <button
      type="button"
      {...props}
      aria-label={name}
      className={cn(
        "inline-flex shrink-0 items-center justify-center rounded-md text-muted",
        "hover:bg-chip hover:text-fg aria-expanded:bg-chip aria-expanded:text-fg",
        layout === "phone" ? "size-11" : "size-8",
        className,
      )}
    >
      <EllipsisVertical aria-hidden="true" size={16} />
    </button>
  );
}
