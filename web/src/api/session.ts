/**
 * What the client tells the rest of the app about the session and the
 * server, outside any one request: that the session has ended (a 401), so
 * the sign-in screen shows (Task 15), and whether the server answers, for
 * the offline banner. The session itself is the server's HttpOnly cookie,
 * which no code here can read.
 */

type SignedOutListener = () => void;
type ReachabilityListener = (reachable: boolean) => void;

const signedOutListeners = new Set<SignedOutListener>();

/** Calls listener whenever a request finds the session ended; returns what stops it. */
export function onSignedOut(listener: SignedOutListener): () => void {
  signedOutListeners.add(listener);
  return () => {
    signedOutListeners.delete(listener);
  };
}

/** Tells every listener the session has ended. */
export function signalSignedOut(): void {
  for (const listener of [...signedOutListeners]) listener();
}

let reachable = true;
const reachabilityListeners = new Set<ReachabilityListener>();

/** Whether the server answered the last request that got anywhere; listeners hear each change. */
export const reachability = {
  get reachable(): boolean {
    return reachable;
  },
  report(ok: boolean): void {
    if (ok === reachable) return;
    reachable = ok;
    for (const listener of [...reachabilityListeners]) listener(ok);
  },
  subscribe(listener: ReachabilityListener): () => void {
    reachabilityListeners.add(listener);
    return () => {
      reachabilityListeners.delete(listener);
    };
  },
};
