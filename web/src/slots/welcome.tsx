import { lazy, Suspense } from "react";

import type { DateString } from "@/api/types.gen";
import type { Layout } from "@/lib/use-layout";
import { VisuallyHidden } from "@/ui/visually-hidden";

/**
 * Where the app mounts the introduction (features/welcome; web design 5,
 * "A first visit"): the Overview renders WelcomeSlot when it shows it
 * (welcome-state.ts, showsWelcome). Its code is a chunk of its own, loaded
 * only then, so that it weighs nothing on the first load of an account
 * that is not new. While the chunk arrives the slot holds the place, busy,
 * showing nothing: never the empty line the introduction replaces.
 */
const importWelcome = () => import("@/features/welcome/welcome");

let loaded: Awaited<ReturnType<typeof importWelcome>> | undefined;

/** The introduction's code, once it has arrived; for a test file that shows it, so that its tests wait on the screen, not on the import. */
export const loadWelcome = async () => (loaded ??= await importWelcome()).Welcome;

const LazyWelcome = lazy(async () => ({ default: await loadWelcome() }));

export function WelcomeSlot(props: { today: DateString; layout: Layout }) {
  return (
    <Suspense
      fallback={
        <div aria-busy="true">
          <VisuallyHidden>Loading…</VisuallyHidden>
        </div>
      }
    >
      <LazyWelcome {...props} />
    </Suspense>
  );
}
