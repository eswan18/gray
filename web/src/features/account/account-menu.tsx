import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";
import { useId, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";

import { useConfig } from "@/api/hooks";
import type { User } from "@/api/types.gen";
import { TimezoneDialog } from "@/features/account/timezone-dialog";
import { FeedbackDialog } from "@/features/feedback/feedback-dialog";
import { useSignOut } from "@/features/session/sign-out";
import { welcomeOf } from "@/features/welcome/welcome-state";
import { useSnapshotSetting } from "@/lib/snapshot";
import { useTheme, type ThemeChoice } from "@/theme/theme";
import { cn } from "@/ui/cn";
import { popover } from "@/ui/surface";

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
 * The header's account button and its menu: who is
 * signed in, the time zone (opening TimezoneDialog), the theme (system,
 * light or dark, kept on this device), "Keep my tasks on this device for
 * faster opening" (the Overview's snapshot, lib/snapshot.ts: on by
 * default, this device's, and turning it off removes what is kept at
 * once), "Show the introduction", "Report a problem…" (FeedbackDialog;
 * only while the server's config says it passes reports on), "Access"
 * (the owners' page at /access, who may use Gray; only for an owner, as
 * /me says, and the server refuses anyone else) and Sign out.
 * The username may be an email address: it is shown only inside the
 * open menu, never in the button, a label or a title.
 *
 * "Show the introduction" shows the
 * introduction on the Overview, for anyone, going there first from any
 * other screen; once the menu has closed, focus goes to the
 * introduction's heading, not back to this button.
 *
 * Sign out is POST /api/v1/logout (JSON, no body; the server clears the
 * session's cookies), then every draft and every cached query is
 * forgotten and the page goes to "/", which shows the sign-in screen. If
 * Gray does not confirm it, nothing is forgotten and a toast says so.
 */
export function AccountMenu({ me, layout }: { me: User; layout: Layout }) {
  const { choice, setChoice } = useTheme();
  const [keeping, setKeeping] = useSnapshotSetting();
  const button = useRef<HTMLButtonElement>(null);
  const [zoneOpen, setZoneOpen] = useState(false);
  // The dialog opens once the menu has closed and given focus back, so the
  // two never hold focus at once.
  const zoneNext = useRef(false);
  // Likewise the introduction, once the menu has closed.
  const introNext = useRef(false);
  // And the report of a problem.
  const [reportOpen, setReportOpen] = useState(false);
  const reportNext = useRef(false);
  const reports = useConfig().data?.feedback === true;
  const qc = useQueryClient();
  const navigate = useNavigate();
  const location = useLocation();
  const themeLabel = useId();
  const phone = layout === "phone";

  const name = me.display_name?.trim() || me.username.trim();
  const alsoUsername = me.display_name?.trim() && me.username.trim() !== name ? me.username : "";

  const signOut = useSignOut();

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
              className="flex size-8 items-center justify-center rounded-full bg-chip-strong text-[13px] font-bold text-fg"
            >
              {initialOf(me)}
            </span>
          </button>
        </DropdownMenu.Trigger>
        {/* Not portalled: the menu stays inside the header's landmark (axe's
            region rule), and Radix places it with position: fixed. */}
        {/* data-unslab: on a phone the header is the slab's, and the menu the page's. */}
        <DropdownMenu.Content
          data-unslab=""
          align="end"
          sideOffset={6}
          collisionPadding={8}
          onCloseAutoFocus={(event) => {
            if (introNext.current) {
              introNext.current = false;
              event.preventDefault();
              welcomeOf(qc).ask();
              if (location.pathname !== "/") void navigate("/");
              return;
            }
            if (reportNext.current) {
              reportNext.current = false;
              event.preventDefault();
              setReportOpen(true);
              return;
            }
            if (!zoneNext.current) return;
            zoneNext.current = false;
            event.preventDefault();
            setZoneOpen(true);
          }}
          className={cn(popover, "z-50 w-[260px] max-w-[calc(100vw-16px)] p-1")}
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
          <DropdownMenu.CheckboxItem
            className={cn(item, "items-start")}
            checked={keeping}
            onCheckedChange={(on) => setKeeping(on)}
            // The menu stays open, so that the switch's new state is seen.
            onSelect={(e) => e.preventDefault()}
          >
            <span className="mt-px inline-flex size-4 shrink-0 items-center justify-center">
              <DropdownMenu.ItemIndicator>
                <Check aria-hidden="true" size={14} />
              </DropdownMenu.ItemIndicator>
            </span>
            Keep my tasks on this device for faster opening
          </DropdownMenu.CheckboxItem>
          <DropdownMenu.Separator className="my-1 h-px bg-line" />
          <DropdownMenu.Item className={item} onSelect={() => (introNext.current = true)}>
            Show the introduction
          </DropdownMenu.Item>
          <DropdownMenu.Separator className="my-1 h-px bg-line" />
          {reports ? (
            <>
              <DropdownMenu.Item className={item} onSelect={() => (reportNext.current = true)}>
                Report a problem…
              </DropdownMenu.Item>
              <DropdownMenu.Separator className="my-1 h-px bg-line" />
            </>
          ) : null}
          {me.owner ? (
            <>
              <DropdownMenu.Item className={item} onSelect={() => void navigate("/access")}>
                Access
              </DropdownMenu.Item>
              <DropdownMenu.Separator className="my-1 h-px bg-line" />
            </>
          ) : null}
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
      <FeedbackDialog
        open={reportOpen}
        onOpenChange={setReportOpen}
        layout={layout}
        returnFocusTo={button}
      />
    </>
  );
}
