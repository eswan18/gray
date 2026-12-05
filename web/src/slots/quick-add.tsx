import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useLocation } from "react-router";

import { useMe } from "@/api/hooks";
import type { User } from "@/api/types.gen";
import { JustAdded, useHomeShown, useJustAdded } from "@/features/quick-add/just-added";
import { QuickAdd } from "@/features/quick-add/quick-add";
import type { Layout } from "@/lib/use-layout";

/**
 * Where the app mounts quick add. The home screen renders this
 * first in its column, above the sections. On desktop: the inline field,
 * and under it the tasks just added while an undo window holds the lists
 * back (just-added.tsx). On a phone the field is the add button's sheet
 * (Task 17, slots/phone.tsx), which feeds the same strip, shown here.
 */
export function QuickAddSlot({
  layout,
  selectedId = null,
}: {
  layout: Layout;
  /** The keyboard's selection (Task 16), which may be a row of the strip. */
  selectedId?: string | null;
}) {
  const me = useMe();
  if (!me.data) return null;
  return <InlineQuickAdd me={me.data} layout={layout} selectedId={selectedId} />;
}

function InlineQuickAdd({
  me,
  layout,
  selectedId,
}: {
  me: User;
  layout: Layout;
  selectedId: string | null;
}) {
  const { ids, onAdded } = useJustAdded();
  // The home's today, which is the account's, as the sections' rows show it.
  const today = useHomeShown(useQueryClient(), (h) => h.data?.today ?? me.today, me.today);
  // The n key, from a screen without quick add, comes here to it.
  const location = useLocation();
  const [focusOnArrival] = useState(
    () => (location.state as { focusQuickAdd?: boolean } | null)?.focusQuickAdd === true,
  );
  return (
    <>
      {layout === "desktop" ? (
        <QuickAdd
          me={me}
          today={today}
          layout={layout}
          onAdded={onAdded}
          // eslint-disable-next-line jsx-a11y/no-autofocus -- the person pressed n to type here
          autoFocus={focusOnArrival}
        />
      ) : null}
      <JustAdded ids={ids} today={today} layout={layout} selectedId={selectedId} />
    </>
  );
}
