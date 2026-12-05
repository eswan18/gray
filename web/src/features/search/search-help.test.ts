import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { CLAUSE_COLUMNS, EXAMPLE_CLAUSES } from "@/features/search/search-help";

// The search screen's examples are the CLI's (gray ls --help), so the two
// never teach different things, and each is one the CLI's end-to-end tests
// run against the real server.

const taskList = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "../../../../api/internal/cli/task_list.go",
);

describe("the search help", () => {
  const source = readFileSync(taskList, "utf8");

  it("shows only clauses that the CLI's help lists as gray ls --where examples", () => {
    const block = /func listExamples\(\) \[\]\[\]string \{([\s\S]*?)\n\}/.exec(source);
    expect(block, "listExamples in task_list.go").not.toBeNull();
    const cli = [...block![1].matchAll(/\{"ls", "--where", "((?:[^"\\]|\\.)*)"\}/g)].map((m) =>
      JSON.parse(`"${m[1]}"`),
    );
    expect(cli.length).toBeGreaterThan(0);
    for (const clause of EXAMPLE_CLAUSES) expect(cli).toContain(clause);
  });

  it("names the columns the CLI's help names", () => {
    const help = source.replace(/\s+/g, " ");
    expect(help).toContain(`columns are ${CLAUSE_COLUMNS}.`);
  });
});
