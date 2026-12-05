import { api } from "@/api/routes";
import { project, savedFilter } from "@/test/fixtures";
import { answers, ok } from "@/test/http";

// The mock server answers two requests unless a test states its own: the
// projects and the saved filters, the lists the shell reads on every
// screen to show where a person can go. Each is empty.

it("answers the projects and the saved filters with none", async () => {
  expect(await api.projects()).toEqual([]);
  expect(await api.filters()).toEqual([]);
});

it("lets a test's own answer come first", async () => {
  const projects = [project({ name: "Work" })];
  const filters = [savedFilter()];
  const seen = answers("get", "/api/v1/projects", ok(projects));
  answers("get", "/api/v1/filters", ok(filters));
  expect(await api.projects()).toEqual(projects);
  expect(await api.filters()).toEqual(filters);
  expect(seen).toHaveLength(1);
});

it("is back to its defaults in the next test", async () => {
  expect(await api.projects()).toEqual([]);
  expect(await api.filters()).toEqual([]);
});
