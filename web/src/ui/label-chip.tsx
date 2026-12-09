import { cn } from "@/ui/cn";

/** A label's name in a chip. The name is the user's text, rendered as text. */
export function LabelChip({
  name,
  size,
  className,
}: {
  name: string;
  size: "desktop" | "phone";
  className?: string;
}) {
  return (
    <span
      className={cn(
        "inline-block max-w-full truncate rounded-full bg-chip px-2 py-px align-middle font-medium text-fg",
        size === "phone" ? "text-[13px]" : "text-meta",
        className,
      )}
    >
      {name}
    </span>
  );
}
