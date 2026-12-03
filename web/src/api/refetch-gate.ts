import type { QueryClient } from "@tanstack/react-query";
import { createContext, createElement, useContext, type ReactElement, type ReactNode } from "react";

import { keys } from "@/api/keys";

/**
 * Holds back refetches of the task lists while an undo window is open
 * (web design 6): a refetch runs the server's roll-forward, after which
 * the server may refuse the undo. Reading one task runs it too
 * (GET /api/v1/tasks/{ref}, ops.GetTask), so a task's own key waits as
 * well. Every invalidation of a task list goes through invalidateLists or
 * taskChanged; one asked for while held runs when the last hold is
 * released, once.
 */
export class RefetchGate {
  private holds = 0;
  private listsPending = false;
  private readonly tasksPending = new Set<string>();

  constructor(private readonly qc: QueryClient) {}

  get held(): boolean {
    return this.holds > 0;
  }

  /** Holds the gate; the returned release, called once (later calls do nothing), lets it go and runs what waited. */
  hold(): () => void {
    this.holds++;
    let released = false;
    return () => {
      if (released) return;
      released = true;
      this.holds--;
      if (this.holds === 0) this.flush();
    };
  }

  /** Refetches every task list now, or when the gate is released. */
  invalidateLists(): void {
    this.listsPending = true;
    if (!this.held) this.flush();
  }

  /**
   * A change to one task: refetches the task itself and every list it could
   * appear in, now or when the gate is released. Nothing else: not the
   * user, the projects, the labels, the comments, nor any other task.
   */
  taskChanged(taskId: string): void {
    this.listsPending = true;
    this.tasksPending.add(taskId);
    if (!this.held) this.flush();
  }

  private flush(): void {
    const tasks = [...this.tasksPending];
    this.tasksPending.clear();
    if (this.listsPending) {
      this.listsPending = false;
      void this.qc.invalidateQueries({ queryKey: keys.taskLists });
    }
    for (const taskId of tasks) void this.qc.invalidateQueries({ queryKey: keys.task(taskId) });
  }
}

const GateContext = createContext<RefetchGate | null>(null);

export function RefetchGateProvider(props: {
  gate: RefetchGate;
  children: ReactNode;
}): ReactElement {
  return createElement(GateContext.Provider, { value: props.gate }, props.children);
}

export function useRefetchGate(): RefetchGate {
  const gate = useContext(GateContext);
  if (!gate) throw new Error("useRefetchGate needs a RefetchGateProvider above it");
  return gate;
}
