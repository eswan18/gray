import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";
import { useId, useRef, useState } from "react";

import { isApiError } from "@/api/errors";
import { api } from "@/api/routes";
import type { User } from "@/api/types.gen";
import { TimezoneDialog } from "@/features/account/timezone-dialog";
import { browser } from "@/lib/browser";
import { clearAllDrafts } from "@/lib/drafts";
import { describeFailure } from "@/lib/report";
import { useTheme, type ThemeChoice } from "@/theme/theme";
import { cn } from "@/ui/cn";
import { toast } from "@/ui/toast-store";

type Layout = "desktop" | "phone";

/** The account button's letter: the first character of the display name, else the username's, else "?". */
export function initialOf(who: Pick<User, "display_name" | "username">): string {
  const name = who.display_name?.trim() || who.username.trim();
  const first = Array.from(name)[0];
  return first ? first.toLocaleUpperCase() : "?";
}

const themes: ReadonlyArray<{ value: ThemeChoice; label: string }> = [
  { value: "system", label: "System" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

function isThemeChoice(v: string): v is ThemeChoice {
  return themes.some((t) => t.value === v);
}

/**
 * The header's account button and its menu (web design 6 and 9): who is
 * signed in, the time zone (opening TimezoneDialog), the theme (system,
 * light or dark, kept on this device) and Sign out. The username may be an
 * email address: it is shown only inside the open menu, never in the
 * button, a label or a title.
 *
 * Sign out is POST /api/v1/logout (JSON, no body; the server clears the
 * session's cookies), then every draft and every cached query is
 * forgotten and the page goes to "/", which shows the sign-in screen. If
 * Gray does not confirm it, nothing is forgotten and a toast says so.
 */
export function AccountMenu({ me, layout }: { me: User; layout: Layout }) {
  const { choice, setChoice } = useTheme();
  const qc = useQueryClient();
  const button = useRef<HTMLButtonElement>(null);
  const [zoneOpen, setZoneOpen] = useState(false);
  // The dialog opens once the menu has closed and given focus back, so the
  // two never hold focus at once.
  const zoneNext = useRef(false);
  const themeLabel = useId();
  const phone = layout === "phone";

  const name = me.display_name?.trim() || me.username.trim();
  const alsoUsername = me.display_name?.trim() && me.username.trim() !== name ? me.username : "";

  async function signOut() {
    try {
      await api.logout();
    } catch (err) {
      // Already signed out is what was asked for; anything else is not.
      if (!(isApiError(err) && err.kind === "signed-out")) {
        const t = describeFailure(err, "signed out", "you");
        if (t) toast.show(t);
        return;
      }
    }
    clearAllDrafts();
    qc.clear();
    browser.assign("/");
  }

  const item = cn(
    "flex cursor-default items-center gap-2 rounded-md px-3 py-1.5 outline-none select-none",
    "data-[highlighted]:bg-chip",
    phone && "min-h-11",
  );

  return (
    <>
      <DropdownMenu.Root modal={false}>
        <DropdownMenu.Trigger asChild>
          <button
            ref={button}
            type="button"
            aria-label="Account"
            className={cn(
              "inline-flex shrink-0 items-center justify-center rounded-full",
              phone && "size-11 rounded-md",
            )}
          >
            <span
              aria-hidden="true"
              className="flex size-7 items-center justify-center rounded-full border border-line bg-chip text-small font-semibold text-muted"
            >
              {initialOf(me)}
            </span>
          </button>
        </DropdownMenu.Trigger>
        {/* Not portalled: the menu stays inside the header's landmark (axe's
            region rule), and Radix places it with position: fixed. */}
        <DropdownMenu.Content
          align="end"
          sideOffset={6}
          collisionPadding={8}
          onCloseAutoFocus={(event) => {
            if (!zoneNext.current) return;
            zoneNext.current = false;
            event.preventDefault();
            setZoneOpen(true);
          }}
          className="z-50 w-[260px] max-w-[calc(100vw-16px)] rounded-lg border border-line bg-raised p-1 text-fg shadow-[0_4px_14px_rgba(0,0,0,0.12)]"
        >
          <DropdownMenu.Label className="px-3 pt-2 pb-1.5">
            <span className="block text-small text-muted">Signed in as</span>
            <span className="block font-medium [overflow-wrap:anywhere]">
              {name || "an account with no name"}
            </span>
            {alsoUsername ? (
              <span className="block text-meta text-muted [overflow-wrap:anywhere]">
                {alsoUsername}
              </span>
            ) : null}
          </DropdownMenu.Label>
          <DropdownMenu.Separator className="my-1 h-px bg-line" />
          <DropdownMenu.Item className={item} onSelect={() => (zoneNext.current = true)}>
            Time zone: {me.timezone}…
          </DropdownMenu.Item>
          <DropdownMenu.Separator className="my-1 h-px bg-line" />
          <DropdownMenu.Label id={themeLabel} className="px-3 pt-1 pb-0.5 text-small text-muted">
            Theme
          </DropdownMenu.Label>
          <DropdownMenu.RadioGroup
            aria-labelledby={themeLabel}
            value={choice}
            onValueChange={(v) => {
              if (isThemeChoice(v)) setChoice(v);
            }}
          >
            {themes.map((t) => (
              <DropdownMenu.RadioItem key={t.value} value={t.value} className={item}>
                <span className="inline-flex size-4 shrink-0 items-center justify-center">
                  <DropdownMenu.ItemIndicator>
                    <Check aria-hidden="true" size={14} />
                  </DropdownMenu.ItemIndicator>
                </span>
                {t.label}
              </DropdownMenu.RadioItem>
            ))}
          </DropdownMenu.RadioGroup>
          <DropdownMenu.Separator className="my-1 h-px bg-line" />
          <DropdownMenu.Item className={item} onSelect={() => void signOut()}>
            Sign out
          </DropdownMenu.Item>
        </DropdownMenu.Content>
      </DropdownMenu.Root>
      <TimezoneDialog
        me={me}
        open={zoneOpen}
        onOpenChange={setZoneOpen}
        layout={layout}
        returnFocusTo={button}
      />
    </>
  );
}
