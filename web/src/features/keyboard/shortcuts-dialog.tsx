import * as Dialog from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { useRef } from "react";

import { OTHER_KEYS, SHORTCUTS } from "@/features/keyboard/shortcuts";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { Kbd } from "@/ui/kbd";
import { dialog, dialogTitle, scrim } from "@/ui/surface";

/** How a key is written in the list: Escape as "Esc", the rest as they are. */
const KEY_NAMES: Readonly<Record<string, string>> = { Escape: "Esc", ContextMenu: "Menu" };

/**
 * "Keyboard shortcuts" (the ? key): every shortcut in SHORTCUTS, and F8
 * (OTHER_KEYS), each key in a Kbd beside what it does (a key's
 * alternatives joined by "or", a sequence's keys by "then"), a line on where they work, and one on the
 * right-click that opens a task's actions, and Shift that leaves the
 * browser's own menu in reach. A Radix
 * dialog, modal: focus moves into it and stays there, Escape and Close
 * close it, and focus goes back to where it was when it opened (a dialog
 * opened by a key has no trigger to go back to, so that place is noted as
 * it opens), else to main.
 */
export function ShortcutsDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange(open: boolean): void;
}) {
  const returnTo = useRef<HTMLElement | null>(null);
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className={scrim} />
        <Dialog.Content
          onOpenAutoFocus={() => {
            const active = document.activeElement;
            returnTo.current =
              active instanceof HTMLElement && active !== document.body ? active : null;
          }}
          onCloseAutoFocus={(e) => {
            e.preventDefault();
            const back = returnTo.current;
            returnTo.current = null;
            if (back?.isConnected) back.focus();
            else document.getElementById("main")?.focus();
          }}
          className={cn(dialog, "w-[min(440px,calc(100vw-32px))] gap-4")}
        >
          <div className="flex items-start justify-between gap-3">
            <Dialog.Title className={dialogTitle}>Keyboard shortcuts</Dialog.Title>
            <Dialog.Close asChild>
              <Button variant="icon" aria-label="Close" className="-mt-1 -mr-1">
                <X aria-hidden="true" className="size-4" />
              </Button>
            </Dialog.Close>
          </div>
          <Dialog.Description className="text-muted">
            They work anywhere on the page but in a field, a menu or a dialog.
          </Dialog.Description>
          <dl className="grid grid-cols-[max-content_minmax(0,1fr)] items-baseline gap-x-4 gap-y-2.5">
            {[...SHORTCUTS, ...OTHER_KEYS].map((s) => {
              // Alternatives are joined by "or"; a sequence's keys by "then".
              const [keys, joiner] = "keys" in s ? [s.keys, "or"] : [s.sequence, "then"];
              return (
                <div key={keys.join(" ")} className="contents">
                  <dt className="flex items-center gap-1 whitespace-nowrap">
                    {keys.map((k, i) => (
                      <span key={k} className="flex items-center gap-1">
                        {i > 0 ? <span className="text-small text-muted">{joiner}</span> : null}
                        <Kbd>{KEY_NAMES[k] ?? k}</Kbd>
                      </span>
                    ))}
                  </dt>
                  <dd>{s.does}</dd>
                </div>
              );
            })}
          </dl>
          <p className="text-muted">
            Right-click a task for the same actions; hold Shift as you right-click for the browser’s
            own menu.
          </p>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
