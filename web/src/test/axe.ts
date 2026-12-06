import { act } from "@testing-library/react";
import axe from "axe-core";

/**
 * axe.run, inside act, for a test on the real clock. axe takes its time,
 * yielding between its rules, and what the page has on its way meanwhile
 * (an answer from MSW, TanStack telling its observers of a change) lands
 * while it reads: inside act, React applies it once axe is done, so axe
 * reads one page and nothing updates outside act. Under the fake clock,
 * settled(axe.run(…)) (test/task-panel.tsx) does the same.
 *
 *   expect((await runAxe(document.body, options)).violations).toEqual([]);
 */
export async function runAxe(
  context: axe.ElementContext,
  options: axe.RunOptions = {},
): Promise<axe.AxeResults> {
  let results: axe.AxeResults | undefined;
  await act(async () => {
    results = await axe.run(context, options);
  });
  return results!;
}
