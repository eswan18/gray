import * as RadixToast from "@radix-ui/react-toast";
import { X } from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";

import { prefersReducedMotion } from "@/lib/motion";
import { useLayout, type Layout } from "@/lib/use-layout";
import { cn } from "@/ui/cn";
import {
  DEFAULT_DURATION_MS,
  setToastsPaused,
  subscribeToToasts,
  toast,
  useSaid,
  useToasts,
  type ShownToast,
} from "@/ui/toast-store";

/**
 * The toasts of ui/toast-store.ts, on Radix Toast: a region labelled
 * "Notifications (F8)" that F8 reaches, each toast announced to a screen
 * reader when it shows (and again when its words change) without taking
 * focus. Mounted once, in the shell. Toasts are `inverse` with `on-inverse`
 * text (never `warn`, which fails contrast there: the plan's tokens);
 * bottom left on desktop, at the top on a phone (TOASTS_AT), swiped away
 * to the right on desktop and upward on a phone.
 *
 * While the pointer is over the toasts or focus is in them, the
 * notifications are paused (toast-store.ts): a countdown stops, and so
 * does an undo window that follows it (WCAG 2.2.1). Radix pauses its own
 * durations then too.
 */
export function Toaster() {
  const toasts = useToasts();
  const layout = useLayout();
  const viewport = useRef<HTMLOListElement>(null);
  // When a change takes away the element that had focus (Undo, once
  // pressed, gives way to "Reopened"), focus stays in the notifications,
  // as Radix keeps it when a focused toast closes, rather than falling to
  // the page's start. Noted at the change, before React removes anything.
  const hadFocus = useRef(false);
  useEffect(
    () =>
      subscribeToToasts(() => {
        if (viewport.current?.contains(document.activeElement)) hadFocus.current = true;
      }),
    [],
  );
  useLayoutEffect(() => {
    if (!hadFocus.current) return;
    hadFocus.current = false;
    const v = viewport.current;
    if (v && !v.contains(document.activeElement)) v.focus();
  }, [toasts]);
  const forgetHover = usePause(viewport);
  // No toast is left to be over: a pointer still resting where one was
  // must not hold the next toast's window.
  const none = toasts.length === 0;
  useEffect(() => {
    if (none) forgetHover();
  }, [none, forgetHover]);
  useFollowTheTop(viewport, layout === "phone" && !none);

  return (
    <RadixToast.Provider
      duration={DEFAULT_DURATION_MS}
      swipeDirection={layout === "phone" ? "up" : "right"}
    >
      {toasts.map((t) => (
        // A new key when the words change, so Radix announces them again.
        <ToastItem key={`${t.id}:${t.version}`} toast={t} layout={layout} />
      ))}
      <RadixToast.Viewport
        ref={viewport}
        // Off: Radix announces each toast itself, by a status of its own.
        // Said all the same, so that a modal dialog or sheet (the task's,
        // on a phone) leaves the toasts in the accessibility tree: Radix
        // hides everything outside a modal (aria-hidden), but never an
        // element with aria-live, and Undo must stay reachable over the
        // task's sheet, where completing it offers one.
        aria-live="off"
        className={cn("fixed m-0 flex list-none flex-col gap-2 p-0", TOASTS_AT[layout])}
      />
      <SaidAlone />
    </RadixToast.Provider>
  );
}

/**
 * Where the toasts lie, by layout (web design 9, "Toasts"). On desktop at
 * the bottom left, 360 px wide. On a phone at the top, as wide as the
 * page's 16 px gutters leave, since the bottom right holds the add button
 * and a toast there had to lie above it, mid-screen: 8 px under the header's
 * foot, which useFollowTheTop follows as the page scrolls (--header-bottom),
 * or under the top of what shows, inside the safe area, once the header has
 * gone (--visual-top: the on-screen keyboard can scroll the visual
 * viewport, and the top is then the one place it leaves in sight). With a
 * phone's sheet open (data-phone-sheet: the add sheet, the task's, "Go
 * to", a row's actions, Due…, a menu's) 8 px under the highest a sheet's
 * header reaches, the task sheet's 44 px gap and 65 px header, so that no
 * sheet's header or Close is covered. A phone's toasts are drawn above
 * every sheet and its scrim (z-50, and the task sheet's 40), so that Undo
 * is in reach over them; desktop's stay where they always were. Their
 * place never transitions: for a reader who asks for less motion every
 * change of a property is a 0.01 ms transition (index.css), whose first
 * frame would show a toast where the place was before it was worked out,
 * and a tap aimed at its Undo would miss.
 */
export const TOASTS_AT: Readonly<Record<Layout, string>> = {
  desktop: "bottom-6 left-6 z-50 w-[360px]",
  phone: [
    "inset-x-4 z-[60] transition-none",
    "top-[max(calc(var(--visual-top,0px)+env(safe-area-inset-top)+8px),calc(var(--header-bottom,0px)+8px))]",
    "[body:has([data-phone-sheet])_&]:top-[calc(var(--visual-top,0px)+env(safe-area-inset-top)+117px)]",
  ].join(" "),
};

/**
 * On a phone, while a toast shows (active), where the page's header ends
 * (data-page-header: its foot as the page scrolls, 0 once it has gone) and
 * where what shows begins (the visual viewport's offset, which the
 * on-screen keyboard can move), written on the notifications as
 * --header-bottom and --visual-top for TOASTS_AT.phone to read. Followed on
 * every scroll and resize while a toast shows, and nothing listened to
 * otherwise; written to the element's style, so that a scroll renders
 * nothing.
 */
function useFollowTheTop(viewport: RefObject<HTMLOListElement | null>, active: boolean) {
  useLayoutEffect(() => {
    const el = viewport.current;
    if (!el || !active) return;
    const visual = window.visualViewport;
    const follow = () => {
      const header = document.querySelector("[data-page-header]");
      const foot = header ? Math.max(0, Math.round(header.getBoundingClientRect().bottom)) : 0;
      el.style.setProperty("--header-bottom", `${foot}px`);
      el.style.setProperty("--visual-top", `${Math.max(0, Math.round(visual?.offsetTop ?? 0))}px`);
    };
    follow();
    window.addEventListener("scroll", follow, { passive: true });
    window.addEventListener("resize", follow);
    visual?.addEventListener("scroll", follow);
    visual?.addEventListener("resize", follow);
    return () => {
      window.removeEventListener("scroll", follow);
      window.removeEventListener("resize", follow);
      visual?.removeEventListener("scroll", follow);
      visual?.removeEventListener("resize", follow);
    };
  }, [viewport, active]);
}

/** How long words said alone stay in the live region: as long as Radix keeps its own announcement. */
const SAID_MS = 1_000;

/**
 * The words a toast gained under a title already announced (toast-store's
 * update: a completion's "Next due …", which comes with the server's
 * answer), said alone and politely, after whatever is being said: Radix
 * would announce the whole toast again, its title a second time. A live
 * region of its own, there before the words come, which a modal leaves in
 * the accessibility tree (it never hides an element with aria-live); the
 * words go after SAID_MS, as Radix's own announcement does, so that they
 * are not read twice when the toast is browsed.
 */
function SaidAlone() {
  const said = useSaid();
  const [gone, setGone] = useState(0);
  useEffect(() => {
    if (said === null) return;
    const timer = setTimeout(() => setGone(said.serial), SAID_MS);
    return () => clearTimeout(timer);
  }, [said]);
  return (
    // A live region by aria-live alone: no role, so that it is never taken
    // for the page's status (the offline banner's, a screen's).
    <div aria-live="polite" className="sr-only">
      {said !== null && said.serial !== gone ? <span key={said.serial}>{said.text}</span> : null}
    </div>
  );
}

/**
 * Pauses the notifications while the pointer is over the list of toasts
 * or focus is in it, and lets them go on when both have left; returns what
 * forgets the pointer. They go on when the Toaster goes, so that nothing
 * waits on a pause no one can end.
 */
function usePause(viewport: RefObject<HTMLOListElement | null>): () => void {
  const state = useRef({ hovered: false, focused: false });
  const forget = useRef(() => {});
  useEffect(() => {
    const el = viewport.current;
    if (!el) return;
    const s = state.current;
    const update = () => setToastsPaused(s.hovered || s.focused);
    const enter = () => {
      s.hovered = true;
      update();
    };
    const leave = () => {
      s.hovered = false;
      update();
    };
    const focusIn = () => {
      s.focused = true;
      update();
    };
    const focusOut = (e: FocusEvent) => {
      if (e.relatedTarget instanceof Node && el.contains(e.relatedTarget)) return;
      s.focused = false;
      update();
    };
    forget.current = leave;
    el.addEventListener("pointerenter", enter);
    el.addEventListener("pointerleave", leave);
    el.addEventListener("focusin", focusIn);
    el.addEventListener("focusout", focusOut);
    return () => {
      el.removeEventListener("pointerenter", enter);
      el.removeEventListener("pointerleave", leave);
      el.removeEventListener("focusin", focusIn);
      el.removeEventListener("focusout", focusOut);
      forget.current = () => {};
      s.hovered = false;
      s.focused = false;
      setToastsPaused(false);
    };
  }, [viewport]);
  return useCallback(() => forget.current(), []);
}

// Controls on `inverse` take an `on-inverse` focus ring: the page's focus
// colour is `inverse` itself.
const onInverseFocus = "focus-visible:outline-2 focus-visible:outline-on-inverse";

/** The notifications region, as Radix labels it: inside it, a toast's own keys. */
const NOTIFICATIONS = "[role='region'][aria-label^='Notifications']";

/**
 * Radix gives a toast touch-action: none, for its swipe to dismiss, so no
 * touch on a toast ever scrolls. Yet a finger lifted from one still moving
 * leaves Chrome a fling, which scrolls nothing and swallows the next tap
 * as the one that stops it (Chrome on Android, ChromeOS and Linux; see
 * features/complete/swipe.ts): a tap at once after a toast was flicked
 * away was lost. So every move of a touch on a toast has its default
 * prevented, by a listener of the toast's own that is not passive (React's
 * touch listeners are), from the toast's mount: a touch on it was already
 * sent blocking, for its touch-action, so this costs nothing more. A move
 * the browser has made uncancellable is left alone.
 */
function useNoFling(toast: RefObject<HTMLLIElement | null>) {
  useEffect(() => {
    const el = toast.current;
    if (!el) return;
    const stop = (e: TouchEvent) => {
      if (e.cancelable) e.preventDefault();
    };
    el.addEventListener("touchmove", stop, { passive: false });
    return () => el.removeEventListener("touchmove", stop);
  }, [toast]);
}

function ToastItem({ toast: t, layout }: { toast: ShownToast; layout: Layout }) {
  const action = t.action;
  const root = useRef<HTMLLIElement>(null);
  useNoFling(root);
  // Radix makes each toast a dismissable layer, and the newest closes on
  // any Escape, wherever focus is, leaving the key unhandled so that the
  // page acts on it too: x then Escape (to clear the selection, or close
  // the panel) would throw away the Undo just offered. An Escape from
  // outside the notifications is the page's: noted here, before Radix asks
  // to close, and that request is ignored. Its default is not prevented,
  // so the page's own Escape still runs. Inside the notifications (focus
  // on a toast, its Undo or Dismiss), Escape closes the toast, as Radix
  // does.
  const pageEscape = useRef(false);
  return (
    <RadixToast.Root
      ref={root}
      type={t.polite ? "background" : "foreground"}
      duration={t.duration ?? DEFAULT_DURATION_MS}
      // Shown for as long as the store holds it: the store decides.
      open
      onEscapeKeyDown={(event) => {
        const target = event.target instanceof Element ? event.target : null;
        pageEscape.current = target?.closest(NOTIFICATIONS) == null;
      }}
      onOpenChange={(open) => {
        if (open) return;
        if (pageEscape.current) {
          pageEscape.current = false;
          return;
        }
        toast.dismiss(t.id);
      }}
      className={cn(
        "relative flex items-start gap-3 overflow-hidden rounded-lg bg-inverse py-3 pr-2 pl-4 text-on-inverse",
        // Radix makes a toast shown before a modal opened (the Undo of a row
        // completed just before a task's sheet) let presses through to the
        // modal beneath it, though it is drawn above it: a tap on its Undo
        // pressed whatever of the sheet lay there. A toast takes its own
        // presses; Radix counts the notifications a part of every modal (a
        // branch of its layers), so a press there closes none.
        "pointer-events-auto!",
        "shadow-[0_4px_14px_rgba(0,0,0,0.22)]",
        // Swiped: to the right on desktop, upward on a phone (the other
        // axis's distance is 0).
        "data-[swipe=move]:translate-x-[var(--radix-toast-swipe-move-x)] data-[swipe=cancel]:translate-x-0",
        "data-[swipe=end]:translate-x-[var(--radix-toast-swipe-end-x)]",
        "data-[swipe=move]:translate-y-[var(--radix-toast-swipe-move-y)] data-[swipe=cancel]:translate-y-0",
        "data-[swipe=end]:translate-y-[var(--radix-toast-swipe-end-y)]",
        // On a phone it comes down from the top, unless the reader asks for
        // less motion; a finger's drag moves it at once.
        layout === "phone" && [
          "motion-safe:transition-[translate,opacity] motion-safe:duration-200 motion-safe:ease-out",
          "motion-safe:starting:-translate-y-3 motion-safe:starting:opacity-0",
          "data-[swipe=move]:transition-none",
        ],
      )}
    >
      {/* On a phone the controls beside it are 44 px targets: a title of
          one line is centred against them, not left at their top. */}
      <div className="min-w-0 flex-1 py-0.5 max-md:flex max-md:min-h-11 max-md:flex-col max-md:justify-center">
        {/* At most three lines, or one over a description that must not be
            the part cut, by style alone: the text, and so what a screen
            reader is told, is whole. */}
        <RadixToast.Title
          className={cn(
            t.titleLines === 1 ? "line-clamp-1" : "line-clamp-3",
            "font-medium [overflow-wrap:anywhere]",
          )}
        >
          {t.title}
        </RadixToast.Title>
        {t.description ? (
          <RadixToast.Description className="mt-0.5 text-meta [overflow-wrap:anywhere]">
            {t.description}
          </RadixToast.Description>
        ) : null}
      </div>
      {action ? (
        <RadixToast.Action
          altText={action.altText}
          onClick={(event) => {
            // Radix closes a toast when its action is pressed; this one
            // stays for its caller to update or dismiss.
            event.preventDefault();
            action.onClick();
          }}
          className={cn(
            "shrink-0 rounded-md px-2 py-0.5 font-medium underline underline-offset-2",
            "max-md:min-h-11 max-md:min-w-11",
            onInverseFocus,
          )}
        >
          {action.label}
        </RadixToast.Action>
      ) : null}
      <RadixToast.Close
        aria-label="Dismiss"
        className={cn(
          "inline-flex size-7 shrink-0 items-center justify-center rounded-md max-md:size-11",
          onInverseFocus,
        )}
      >
        <X aria-hidden="true" size={16} />
      </RadixToast.Close>
      {t.countdown ? (
        <Countdown endsAt={t.countdownEndsAt} left={t.countdownLeft} total={t.countdown} />
      ) : null}
    </RadixToast.Root>
  );
}

/**
 * A bar along the toast's foot that drains until endsAt: decoration,
 * hidden from assistive technology. While paused (endsAt undefined) it
 * stands still at what is left. For a reader who asks for less motion it
 * steps down once a second instead of sliding, so the time left still
 * shows.
 */
function Countdown({
  endsAt,
  left,
  total,
}: {
  endsAt: number | undefined;
  left: number | undefined;
  total: number;
}) {
  const bar = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = bar.current;
    if (!el) return;
    const scale = (ms: number) =>
      `scaleX(${total > 0 ? Math.min(Math.max(ms, 0), total) / total : 0})`;
    if (endsAt === undefined) {
      el.style.transform = scale(left ?? 0);
      return;
    }
    const remaining = Math.max(0, Math.min(endsAt - Date.now(), total));
    // Where the bar stands without the animation: a browser without it
    // shows what was left when the toast was drawn.
    el.style.transform = scale(remaining);
    if (typeof el.animate !== "function") return;
    const animation = el.animate([{ transform: scale(remaining) }, { transform: "scaleX(0)" }], {
      duration: remaining,
      easing: prefersReducedMotion()
        ? `steps(${Math.max(1, Math.ceil(remaining / 1_000))}, end)`
        : "linear",
      fill: "forwards",
    });
    return () => animation.cancel();
  }, [endsAt, left, total]);
  // Inside the toast's padding, on a faint track: at the very edge, the
  // bar ran into a light page and read as a chipped corner.
  return (
    <div
      aria-hidden="true"
      className="absolute inset-x-4 bottom-1.5 h-0.5 overflow-hidden rounded-full bg-on-inverse/25"
    >
      <div
        ref={bar}
        // Scaled by its transform alone: Tailwind's scale-x utilities set the
        // separate scale property, which would multiply with it.
        className="h-full origin-left rounded-full bg-on-inverse"
      />
    </div>
  );
}
