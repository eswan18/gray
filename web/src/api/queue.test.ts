import { MAX_IN_FLIGHT, RequestQueue } from "@/api/queue";
import { deferred } from "@/test/http";

/** Lets every settled promise's callbacks run. */
const tick = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};

/** Six tasks on a queue of three, each finishing when the test says. */
function sixTasks(q: RequestQueue) {
  const started: number[] = [];
  let running = 0;
  let most = 0;
  const gates = Array.from({ length: 6 }, () => deferred<string>());
  const results = gates.map((gate, i) =>
    q.run(async () => {
      started.push(i);
      running++;
      most = Math.max(most, running);
      try {
        return await gate.promise;
      } finally {
        running--;
      }
    }),
  );
  return { started, gates, results, most: () => most };
}

it("keeps three in flight, one fewer than the server's four a user", () => {
  expect(MAX_IN_FLIGHT).toBe(3);
});

it("runs at most three at once, first come first served", async () => {
  const q = new RequestQueue(3);
  const t = sixTasks(q);
  await tick();
  expect(t.started).toEqual([0, 1, 2]);
  expect(q.queued).toBe(3);

  t.gates[1].resolve("one");
  await tick();
  expect(t.started).toEqual([0, 1, 2, 3]);
  t.gates[0].resolve("zero");
  await tick();
  expect(t.started).toEqual([0, 1, 2, 3, 4]);
  t.gates[3].resolve("three");
  await tick();
  expect(t.started).toEqual([0, 1, 2, 3, 4, 5]);

  for (const i of [2, 4, 5]) t.gates[i].resolve(String(i));
  await expect(Promise.all(t.results)).resolves.toEqual(["zero", "one", "2", "three", "4", "5"]);
  expect(t.most()).toBe(3);
  expect(q.running).toBe(0);
});

it("passes a finished task's slot straight to the next", async () => {
  const q = new RequestQueue(3);
  const t = sixTasks(q);
  await tick();
  for (const i of [0, 1, 2]) {
    t.gates[i].resolve("");
    // The slot is handed over as the task ends: at no point in between does
    // a fourth request find one free.
    for (let turn = 0; turn < 10; turn++) {
      expect(q.running).toBe(3);
      await Promise.resolve();
    }
    expect(t.started).toHaveLength(4 + i);
  }
  expect(q.queued).toBe(0);
  for (const i of [3, 4, 5]) t.gates[i].resolve("");
  await Promise.all(t.results);
  expect(q.running).toBe(0);
});

it("drops a waiter whose signal aborts, which never runs", async () => {
  const q = new RequestQueue(1);
  const first = deferred();
  const ran: string[] = [];
  const a = q.run(async () => {
    ran.push("first");
    await first.promise;
  });
  const controller = new AbortController();
  const dropped = q.run(async () => void ran.push("dropped"), controller.signal);
  const last = q.run(async () => void ran.push("last"));
  await tick();
  expect(q.queued).toBe(2);

  const reason = new DOMException("The user moved on", "AbortError");
  controller.abort(reason);
  await expect(dropped).rejects.toBe(reason);
  expect(q.queued).toBe(1);

  first.resolve();
  await Promise.all([a, last]);
  expect(ran).toEqual(["first", "last"]);
  expect(q.running).toBe(0);
});

it("never runs a task whose signal has already aborted, and takes no slot for it", async () => {
  const q = new RequestQueue(1);
  const reason = new DOMException("Gone", "AbortError");
  const fn = vi.fn(async () => "ran");
  await expect(q.run(fn, AbortSignal.abort(reason))).rejects.toBe(reason);
  expect(fn).not.toHaveBeenCalled();
  expect(q.running).toBe(0);
  await expect(q.run(async () => "next")).resolves.toBe("next");
});

it("frees the slot when a task rejects, throws at once, or is aborted while it runs", async () => {
  const q = new RequestQueue(1);
  await expect(q.run(() => Promise.reject(new Error("refused")))).rejects.toThrow("refused");
  expect(q.running).toBe(0);

  await expect(
    q.run(() => {
      throw new SyntaxError("Unexpected token < in JSON");
    }),
  ).rejects.toThrow(SyntaxError);
  expect(q.running).toBe(0);

  const controller = new AbortController();
  const stalled = q.run(
    () =>
      new Promise((_, reject) =>
        controller.signal.addEventListener("abort", () => reject(controller.signal.reason)),
      ),
    controller.signal,
  );
  const next = q.run(async () => "next");
  await tick();
  expect(q.queued).toBe(1);
  controller.abort();
  await expect(stalled).rejects.toMatchObject({ name: "AbortError" });
  await expect(next).resolves.toBe("next");
  expect(q.running).toBe(0);
});
