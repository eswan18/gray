import { useQueryClient, type QueryKey } from "@tanstack/react-query";
import { useState } from "react";
import { useLocation } from "react-router";

import { useMe } from "@/api/hooks";
import { keys } from "@/api/keys";
import type { User } from "@/api/types.gen";
import { JustAdded, useHomeShown, useJustAdded } from "@/features/quick-add/just-added";
import { QuickAdd, type QuickAddScreen } from "@/features/quick-add/quick-add";
import type { Layout } from "@/lib/use-layout";

export type { QuickAddScreen };

export interface QuickAddSlotProps {
  layout: Layout;
  /** The keyboard's selection (Task 16), which may be a row of the strip. */
  selectedId?: string | null;
  /** The screen it is on, whose defaults quick add takes (phase 2 design 8): the Overview's when left out. */
  screen?: QuickAddScreen;
  /**
   * The screen's own list (keys.home, a project's home, a filter's tasks):
   * a task added while an undo window holds the lists back shows in the
   * strip until that list is read again. The Overview's when left out; it
   * must keep its identity from one render to the next.
   */
  listKey?: QueryKey;
}

/**
 * Where the app mounts quick add. Each screen with tasks (the Overview,
 * Today, Upcoming, a project's, a saved filter's) renders this first in
 * its column, above its list, naming itself. On desktop: the inline field,
 * and under it the tasks just added while an undo window holds the lists
 * back (just-added.tsx). On a phone the field is the add button's sheet
 * (features/phone/add-button.tsx), which feeds the same strip, shown here.
 */
export function QuickAddSlot({
  layout,
  selectedId = null,
  screen,
  listKey = keys.home,
}: QuickAddSlotProps) {
  const me = useMe();
  if (!me.data) return null;
  return (
    <InlineQuickAdd
      me={me.data}
      layout={layout}
      selectedId={selectedId}
      screen={screen}
      listKey={listKey}
    />
  );
}

function InlineQuickAdd({
  me,
  layout,
  selectedId,
  screen,
  listKey,
}: {
  me: User;
  layout: Layout;
  selectedId: string | null;
  screen: QuickAddScreen | undefined;
  listKey: QueryKey;
}) {
  const { ids, onAdded } = useJustAdded(listKey);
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
          screen={screen}
          onAdded={onAdded}
          // eslint-disable-next-line jsx-a11y/no-autofocus -- the person pressed n to type here
          autoFocus={focusOnArrival}
        />
      ) : null}
      <JustAdded ids={ids} today={today} layout={layout} selectedId={selectedId} />
    </>
  );
}
