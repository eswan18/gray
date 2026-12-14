import { ImagePlus, MessageSquarePlus } from "lucide-react";
import { useEffect, useEffectEvent, useState, type RefObject } from "react";

import { cn } from "@/ui/cn";

const labels = {
  description: "Add image to description",
  comment: "Add image to comment",
  details: "Add image to new task",
};

// Show every destination as soon as a file enters the window. A missed
// drop mustn't navigate away from the draft. Leave text drags alone.
export function ImageDrop({
  field,
  receive,
  zone,
}: {
  field: keyof typeof labels;
  receive: ((files: File[]) => void) | null;
  zone: RefObject<HTMLElement | null>;
}) {
  const [state, setState] = useState<"idle" | "ready" | "over">("idle");
  const handle = useEffectEvent((e: DragEvent, data: DataTransfer) => {
    const target = zone.current;
    const enabled = receive && target && !target.closest("[inert], [aria-hidden=true]");
    const inside = enabled && e.target instanceof Node && target.contains(e.target);
    if (e.type === "drop") {
      if (inside) receive(Array.from(data.files));
      return;
    }
    if (inside) data.dropEffect = "copy";
    setState(inside ? "over" : enabled ? "ready" : "idle");
  });
  useEffect(() => {
    let timer: number | undefined;
    function clear() {
      window.clearTimeout(timer);
      setState("idle");
    }
    function drag(e: DragEvent) {
      const data = e.dataTransfer;
      if (e.type === "drop") {
        clear();
        if (!data?.files.length) return;
      } else {
        if (!data?.types.includes("Files")) return;
        // The browser can stop an external drag without a final leave
        // or end event. While the drag continues, dragover keeps firing.
        window.clearTimeout(timer);
        timer = window.setTimeout(clear, 1500);
        // Only the zone under the pointer can change the cursor to copy.
        if (!e.defaultPrevented) data.dropEffect = "none";
      }
      e.preventDefault();
      handle(e, data);
    }
    function leave(e: DragEvent) {
      if (!e.relatedTarget) clear();
    }
    window.addEventListener("dragenter", drag);
    window.addEventListener("dragover", drag);
    window.addEventListener("dragleave", leave);
    window.addEventListener("drop", drag);
    window.addEventListener("dragend", clear);
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener("dragenter", drag);
      window.removeEventListener("dragover", drag);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("drop", drag);
      window.removeEventListener("dragend", clear);
    };
  }, []);

  if (state === "idle" || !receive) return null;
  const over = state === "over";
  const Icon = field === "comment" ? MessageSquarePlus : ImagePlus;
  const compact = field === "details";
  return (
    <div
      data-image-drop=""
      className={cn(
        "pointer-events-none absolute inset-0 z-40 flex flex-col items-center rounded-xl border-2 shadow-sm",
        compact && "rounded-2xl",
        over ? "border-fg bg-raised/95" : "border-dashed border-control bg-raised/85",
      )}
    >
      <div
        className={cn(
          "sticky top-1 bottom-1 my-auto flex items-center gap-2 rounded-full px-4 text-small font-semibold shadow-sm",
          compact ? "py-1" : "py-2 text-body",
          over ? "bg-inverse text-on-inverse" : "bg-raised text-fg ring-1 ring-line",
        )}
      >
        <Icon aria-hidden="true" size={18} />
        {labels[field]}
      </div>
    </div>
  );
}
