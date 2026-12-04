import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

// The two faces, bundled: Vite emits their woff2 files beside the app, so
// no font is fetched from another origin (the page's policy allows none).
import "@fontsource-variable/inter";
import "@fontsource-variable/jetbrains-mono";
import "./index.css";

import { App } from "./app";
import { ThemeProvider } from "./theme/theme";

import { recoverFromStaleBundles } from "./lib/stale-bundle";

// A tab left open across a deploy reloads itself, once, when a chunk it
// needs is gone (web design 7).
recoverFromStaleBundles(window);

const root = document.getElementById("root");
if (!root) throw new Error("index.html has no #root");

createRoot(root).render(
  <StrictMode>
    <ThemeProvider>
      <App />
    </ThemeProvider>
  </StrictMode>,
);
