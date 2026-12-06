import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";

/**
 * The mock server every test's requests reach. Each test states the
 * requests it expects (renderWithProviders' handlers, or server.use), and
 * setup.ts fails a test that makes any other, with two exceptions: the
 * projects and the saved filters, the lists the shell reads on every
 * screen to show where a person can go (the rail and the phone's "Go
 * to", phase 2 design 5.4), are answered with none unless a test states
 * its own, which comes first. server.resetHandlers, after each test,
 * keeps these two.
 */
export const server = setupServer(
  http.get("/api/v1/projects", () => HttpResponse.json([])),
  http.get("/api/v1/filters", () => HttpResponse.json([])),
);
