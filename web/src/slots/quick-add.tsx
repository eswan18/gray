import { useQueryClient } from "@tanstack/react-query";

import { useMe } from "@/api/hooks";
import type { User } from "@/api/types.gen";
import { JustAdded, useHomeShown, useJustAdded } from "@/features/quick-add/just-added";
import { QuickAdd } from "@/features/quick-add/quick-add";
import type { Layout } from "@/lib/use-layout";

/**
 * MOUNTING POINT for quick add (plan Task 9). The home screen renders this
 * first in its column, above the sections. On desktop: the inline field,
 * and under it the tasks just added while an undo window holds the lists
 * back (just-added.tsx). On a phone the field is the add button's sheet
 * (Task 17, slots/phone.tsx), which feeds the same strip, shown here.
 */
export function QuickAddSlot({ layout }: { layout: Layout }) {
  const me = useMe();
  if (!me.data) return null;
  return <InlineQuickAdd me={me.data} layout={layout} />;
}

function InlineQuickAdd({ me, layout }: { me: User; layout: Layout }) {
  const { ids, onAdded } = useJustAdded();
  // The home's today, which is the account's, as the sections' rows show it.
  const today = useHomeShown(useQueryClient(), (h) => h.data?.today ?? me.today, me.today);
  return (
    <>
      {layout === "desktop" ? <QuickAdd me={me} layout={layout} onAdded={onAdded} /> : null}
      <JustAdded ids={ids} today={today} layout={layout} />
    </>
  );
}
