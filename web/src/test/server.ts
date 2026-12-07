import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";

import type { PublicConfig } from "@/api/types.gen";

/** The server's public configuration, with reports on or off. */
export function publicConfig(feedback: boolean): PublicConfig {
  return {
    environment: "test",
    idp_public_url: "https://identity.example.test",
    cli_client_id: null,
    api_resource_url: null,
    feedback,
  };
}

/**
 * The mock server every test's requests reach. Each test states the
 * requests it expects (renderWithProviders' handlers, or server.use), and
 * setup.ts fails a test that makes any other, with three exceptions: the
 * projects and the saved filters, the lists the shell reads on every
 * screen to show where a person can go (the rail and the phone's "Go
 * to", phase 2 design 5.4), are answered with none, and the server's
 * public configuration, which the account menu reads once a page, says
 * reports are off, unless a test states its own, which comes first.
 * server.resetHandlers, after each test, keeps these three.
 */
export const server = setupServer(
  http.get("/api/v1/projects", () => HttpResponse.json([])),
  http.get("/api/v1/filters", () => HttpResponse.json([])),
  http.get("/api/v1/config", () => HttpResponse.json(publicConfig(false))),
);
