import { createContext, useCallback, useContext, type ReactNode } from "react";
import { useLocation, type Location } from "react-router";

/** What the app reads of its router: where the address is. */
type RouterNow = { readonly state: { readonly location: Location } };

const RouterNowContext = createContext<RouterNow | null>(null);

/** The app's router, for useAddressNow, around the RouterProvider that renders it (app.tsx). */
export function AddressNowProvider({
  router,
  children,
}: {
  router: RouterNow;
  children: ReactNode;
}) {
  return <RouterNowContext.Provider value={router}>{children}</RouterNowContext.Provider>;
}

/**
 * The address as it is when called: the router's own, which moves as soon
 * as a navigation lands. useLocation's is the address React has rendered,
 * and a navigation renders in a transition, which a busy machine finishes
 * after the next key: read there, a second g t found the app still on the
 * Overview and went to Today again, an entry more for Back. Read this when
 * the address decides what a navigation does (replace or push); render
 * from useLocation. Outside the app (a component's own test, under a
 * MemoryRouter), the rendered address.
 */
export function useAddressNow(): () => Location {
  const router = useContext(RouterNowContext);
  const rendered = useLocation();
  return useCallback(() => router?.state.location ?? rendered, [router, rendered]);
}
