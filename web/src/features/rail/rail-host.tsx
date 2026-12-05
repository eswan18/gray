import { createContext, useContext, useState, type ReactNode } from "react";

/** A group of the rail the g keys send focus to. */
export type RailGroup = "projects" | "filters";

/** What the rail on screen gives the keyboard (phase 2 design 9). */
export interface RailControl {
  /**
   * g p, g f: opens the rail and puts focus on the group's current line,
   * else its first, noting where focus was so that Escape puts it back;
   * false, doing nothing, when the group has no line (no saved filters, or
   * its list not here yet).
   */
  focusGroup(group: RailGroup): boolean;
}

/** The rail on screen's control: the one rail that gave it last and has not gone. */
export class RailHost {
  private control: RailControl | null = null;

  get current(): RailControl | null {
    return this.control;
  }

  /** control is the rail's now; returns what takes it back as the rail goes. */
  give(control: RailControl): () => void {
    this.control = control;
    return () => {
      if (this.control === control) this.control = null;
    };
  }
}

const RailContext = createContext<RailHost | null>(null);

/** Where the rail puts its control for the shell's keys: the shell's, around everything it renders. */
export function RailProvider({ children }: { children: ReactNode }) {
  const [host] = useState(() => new RailHost());
  return <RailContext.Provider value={host}>{children}</RailContext.Provider>;
}

/** The shell's rail host; null outside the shell. */
export function useRailHost(): RailHost | null {
  return useContext(RailContext);
}
