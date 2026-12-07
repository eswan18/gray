import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// The two faces, bundled: Vite emits their woff2 files beside the app, so
// no font is fetched from another origin (the page's policy allows none).
import "@fontsource-variable/inter";
import "@fontsource-variable/jetbrains-mono";
import "./index.css";

import { openApp, createApiClients } from "./api/query-client";
import { App } from "./app";
import { createAppRouter } from "./routes";
import { ThemeProvider } from "./theme/theme";

import { installErrorReports } from "./lib/error-reports";
import { recoverFromStaleBundles } from "./lib/stale-bundle";

// A tab left open across a deploy reloads itself, once, when a chunk it
// needs is gone (web design 7).
recoverFromStaleBundles(window);

const root = document.getElementById("root");
if (!root) throw new Error("index.html has no #root");

// The browser's router: the address bar is the app's state (design 9).
const router = createAppRouter();

// The page's server state, made before the first render: the Overview's
// snapshot painted when it may be, and what the page needs asked for at
// once (instant-open design).
const clients = createApiClients();
openApp(clients.queryClient, window.location.pathname);

// What reaches the window uncaught is told to Gray's server, when it
// passes reports on (feedback and errors design 7.2).
installErrorReports(window, clients.queryClient);

createRoot(root).render(
  <StrictMode>
    <ThemeProvider>
      <App router={router} clients={clients} />
    </ThemeProvider>
  </StrictMode>,
);
