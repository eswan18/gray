/**
 * The header's frame, shared with the session gate's own screens
 * (features/session/screen-frame.tsx), so the header keeps its height when
 * the app appears after sign-in: 14 px 24 px on desktop, 10 px 8 px 10 px
 * 16 px on a phone, and a minimum of 65 px, which is a phone's 44 px
 * buttons and desktop's search field with their padding. It has no rule:
 * on desktop it lies on the page's ground, and on a phone it is the top of
 * the slab.
 */
export const headerFrame =
  "flex min-h-[65px] items-center px-6 py-[14px] max-md:gap-2 max-md:py-2.5 max-md:pr-2 max-md:pl-4";
