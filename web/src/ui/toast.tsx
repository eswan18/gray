import * as RadixToast from "@radix-ui/react-toast";
import { X } from "lucide-react";
import { useEffect, useLayoutEffect, useRef } from "react";

import { cn } from "@/ui/cn";
import {
  DEFAULT_DURATION_MS,
  subscribeToToasts,
  toast,
  useToasts,
  type ShownToast,
} from "@/ui/toast-store";

/**
 * The toasts of ui/toast-store.ts, on Radix Toast: a region labelled
 * "Notifications (F8)" that F8 reaches, each toast announced to a screen
 * reader when it shows (and again when its words change) without taking
 * focus. Mounted once, in the shell. Toasts are `inverse` with `on-inverse`
 * text (never `warn`, which fails contrast there: the plan's tokens);
 * bottom left on desktop, above the phone's add button on a phone.
 */
export function Toaster() {
  const toasts = useToasts();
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

  return (
    <RadixToast.Provider duration={DEFAULT_DURATION_MS} swipeDirection="right">
      {toasts.map((t) => (
        // A new key when the words change, so Radix announces them again.
        <ToastItem key={`${t.id}:${t.version}`} toast={t} />
      ))}
      <RadixToast.Viewport
        ref={viewport}
        className={cn(
          "fixed bottom-6 left-6 z-50 m-0 flex w-[360px] list-none flex-col gap-2 p-0",
          "max-md:inset-x-4 max-md:bottom-[calc(96px+env(safe-area-inset-bottom))] max-md:w-auto",
        )}
      />
    </RadixToast.Provider>
  );
}

// Controls on `inverse` take an `on-inverse` focus ring: the page's focus
// colour is `inverse` itself.
const onInverseFocus = "focus-visible:outline-2 focus-visible:outline-on-inverse";

function ToastItem({ toast: t }: { toast: ShownToast }) {
  const action = t.action;
  return (
    <RadixToast.Root
      type={t.polite ? "background" : "foreground"}
      duration={t.duration ?? DEFAULT_DURATION_MS}
      onOpenChange={(open) => {
        if (!open) toast.dismiss(t.id);
      }}
      className={cn(
        "relative flex items-start gap-3 overflow-hidden rounded-lg bg-inverse py-3 pr-2 pl-4 text-on-inverse",
        "shadow-[0_4px_14px_rgba(0,0,0,0.22)]",
        "data-[swipe=move]:translate-x-[var(--radix-toast-swipe-move-x)] data-[swipe=cancel]:translate-x-0",
        "data-[swipe=end]:translate-x-[var(--radix-toast-swipe-end-x)]",
      )}
    >
      <div className="min-w-0 flex-1 py-0.5">
        <RadixToast.Title className="font-medium [overflow-wrap:anywhere]">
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
      {t.countdownEndsAt !== undefined && t.countdown ? (
        <Countdown endsAt={t.countdownEndsAt} total={t.countdown} />
      ) : null}
    </RadixToast.Root>
  );
}

function reducedMotion(): boolean {
  try {
    return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  } catch {
    return false;
  }
}

/** A bar along the toast's foot that drains until endsAt: decoration, hidden from assistive technology. */
function Countdown({ endsAt, total }: { endsAt: number; total: number }) {
  const bar = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = bar.current;
    if (!el || typeof el.animate !== "function" || reducedMotion()) return;
    const left = Math.max(0, Math.min(endsAt - Date.now(), total));
    const animation = el.animate(
      [{ transform: `scaleX(${total > 0 ? left / total : 0})` }, { transform: "scaleX(0)" }],
      { duration: left, easing: "linear", fill: "forwards" },
    );
    return () => animation.cancel();
  }, [endsAt, total]);
  return (
    <div
      ref={bar}
      aria-hidden="true"
      className="absolute inset-x-0 bottom-0 h-0.5 origin-left scale-x-0 bg-on-inverse"
    />
  );
}
