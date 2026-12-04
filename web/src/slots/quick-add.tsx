import type { ReactNode } from "react";

import type { Layout } from "@/lib/use-layout";

/**
 * MOUNTING POINT for quick add (plan Task 9). The home screen renders this
 * first in its column, above the sections. Task 9 replaces this export's
 * body with its field: on desktop `<QuickAdd variant="inline" />`; on a
 * phone nothing here, since the phone's add button (Task 17) opens the
 * field in a sheet. Until then it renders nothing.
 */
export const QuickAddSlot: (props: { layout: Layout }) => ReactNode = () => null;
