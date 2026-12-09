import type { ComponentProps } from "react";

import { cn } from "@/ui/cn";

type Common = Omit<ComponentProps<"button">, "aria-label"> & {
  /** A phone's 44 px target. Desktop when left out. */
  size?: "desktop" | "phone";
};

/** An icon button has no text, so it must be named. */
type IconButtonProps = Common & { variant: "icon"; "aria-label": string };

/**
 * Pills. primary is filled in the inverse colours, bold: the one action a
 * form or a dialog is for (Save, Add, Send, Delete in a question); plain
 * and danger are outlined; ghost is a borderless one, its chip ground
 * showing on hover. Each is 32 px tall on desktop, a one-line control's
 * height (ui/control.ts), and taller only when its words wrap, so that an
 * editor's Save and Cancel, or a form's Add and Cancel, are one height side
 * by side; on a phone each is a 44 px target.
 */
type TextButtonProps = Common & {
  variant: "primary" | "plain" | "danger" | "ghost";
  "aria-label"?: string;
};

export type ButtonProps = IconButtonProps | TextButtonProps;

const variants = {
  primary:
    "min-h-8 rounded-full border border-inverse bg-inverse px-4 py-1 font-bold text-on-inverse hover:opacity-85",
  plain:
    "min-h-8 rounded-full border border-line-strong bg-raised px-3.5 py-1 font-medium text-fg hover:bg-chip",
  danger:
    "min-h-8 rounded-full border border-line-strong bg-raised px-3.5 py-1 font-medium text-warn hover:bg-chip",
  ghost: "min-h-8 rounded-full px-3 py-1 font-medium text-fg hover:bg-chip",
  icon: "rounded-full text-muted hover:bg-chip hover:text-fg",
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
