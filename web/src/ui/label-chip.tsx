import { cn } from "@/ui/cn";

/**
 * A label's name in a chip. The name is the user's text, rendered as text.
 * The chip is an inline flex box, its name cut inside it, so that the
 * name's baseline is the chip's and sits on its line's, as the words
 * beside it do (an inline block that cuts its own text sits on its bottom
 * edge instead).
 */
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
        "inline-flex max-w-full rounded-full bg-chip px-2 py-px align-baseline font-medium text-fg",
        size === "phone" ? "text-[13px]" : "text-meta",
        className,
      )}
    >
      <span className="truncate">{name}</span>
    </span>
  );
}
