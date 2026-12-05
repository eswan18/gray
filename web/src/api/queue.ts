/** The most requests the app has in flight at once: one fewer than the server's 4 a user, leaving room for another tab or the CLI (web design 9). */
export const MAX_IN_FLIGHT = 3;

type Waiter = { start: () => void };

/**
 * A first-come, first-served queue of at most max running tasks. A task
 * holds its slot only while it runs; a retry's wait is outside it. A
 * waiter whose signal aborts leaves the queue without ever running, and a
 * task that ends in any way, an error or an abort included, frees its slot.
 */
export class RequestQueue {
  private active = 0;
  private readonly waiting: Waiter[] = [];

  constructor(private readonly max: number) {}

  /** How many tasks hold a slot. */
  get running(): number {
    return this.active;
  }

  /** How many tasks wait for one. */
  get queued(): number {
    return this.waiting.length;
  }

  async run<T>(fn: () => Promise<T>, signal?: AbortSignal): Promise<T> {
    signal?.throwIfAborted();
    if (this.active < this.max) this.active++;
    else await this.slot(signal);
    try {
      return await fn();
    } finally {
      const next = this.waiting.shift();
      if (next)
        next.start(); // the slot passes on: active is unchanged
      else this.active--;
    }
  }

  /** Waits for a running task to hand over its slot, or for signal to abort. */
  private slot(signal: AbortSignal | undefined): Promise<void> {
    return new Promise<void>((resolve, reject) => {
      const onAbort = () => {
        const i = this.waiting.indexOf(waiter);
        if (i >= 0) this.waiting.splice(i, 1);
        reject(signal?.reason);
      };
      const waiter: Waiter = {
        start: () => {
          signal?.removeEventListener("abort", onAbort);
          resolve();
        },
      };
      this.waiting.push(waiter);
      signal?.addEventListener("abort", onAbort, { once: true });
    });
  }
}
