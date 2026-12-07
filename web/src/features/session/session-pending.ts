import { createContext, useContext } from "react";

/**
 * Whether the app is drawn before GET /me has answered: the page carries
 * an account tag, so the server has said, without the database, that this
 * browser holds a session, and there is no snapshot to paint (instant-open
 * design, "Skeletons"). The shell is drawn then, its controls that need no
 * data working, and skeletons where data will come; no screen is mounted
 * (each reads its drafts, which are claimed only once /me has answered).
 */
export const SessionPendingContext = createContext(false);

/** Whether the session gate is drawing the app before GET /me has answered. */
export function useSessionPending(): boolean {
  return useContext(SessionPendingContext);
}
