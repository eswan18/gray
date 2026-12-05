import type { ComponentProps } from "react";

import { cn } from "@/ui/cn";

type Common = Omit<ComponentProps<"button">, "aria-label"> & {
  /** A phone's 44 px target. Desktop when left out. */
  size?: "desktop" | "phone";
};

/** An icon button has no text, so it must be named. */
type IconButtonProps = Common & { variant: "icon"; "aria-label": string };

/**
 * plain and danger are bordered; ghost is a borderless one. Each is 32 px
 * tall on desktop, a one-line control's height (ui/control.ts), and taller
 * only when its words wrap, so that an editor's Save and Cancel, or a
 * form's Add and Cancel, are one height side by side (ghost's box shows on
 * hover and focus); on a phone each is a 44 px target.
 */
type TextButtonProps = Common & {
  variant: "plain" | "danger" | "ghost";
  "aria-label"?: string;
};

export type ButtonProps = IconButtonProps | TextButtonProps;

const variants = {
  plain: "min-h-8 rounded-md border border-line-strong bg-raised px-3 py-1 text-fg hover:bg-chip",
  danger:
    "min-h-8 rounded-md border border-line-strong bg-raised px-3 py-1 text-warn hover:bg-chip",
  ghost: "min-h-8 rounded-md px-2 py-1 text-fg hover:bg-chip",
  icon: "rounded-md text-muted hover:bg-chip hover:text-fg",
} as const;

/** A button of the app's few kinds. It does not submit a form unless given type="submit". */
export function Button({ variant, size = "desktop", className, type, ...props }: ButtonProps) {
  const phone = size === "phone";
  return (
    <button
      type={type ?? "button"}
      className={cn(
        "inline-flex shrink-0 items-center justify-center gap-1.5 whitespace-nowrap",
        "disabled:cursor-not-allowed disabled:opacity-60",
        variants[variant],
        variant === "icon" ? (phone ? "size-11" : "size-7") : phone && "min-h-11",
        className,
      )}
      {...props}
    />
  );
}
