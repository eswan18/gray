import { setupServer } from "msw/node";

/**
 * The mock server every test's requests reach. It has no default handlers:
 * each test states the requests it expects (renderWithProviders' handlers,
 * or server.use), and setup.ts fails a test that makes any other.
 */
export const server = setupServer();
