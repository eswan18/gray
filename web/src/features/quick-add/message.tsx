import type { ReactNode } from "react";

import { cn } from "@/ui/cn";

/** A message beside the field it is about, announced when it appears. */
export function Message({
  id,
  inline,
  children,
}: {
  id?: string;
  inline?: boolean;
  children: ReactNode;
}) {
  return (
    <p
      id={id}
      role="alert"
      className={cn("text-meta text-warn [overflow-wrap:anywhere]", inline && "px-3 pb-2.5")}
    >
      {children}
    </p>
  );
}
