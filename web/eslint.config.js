import js from "@eslint/js";
import { defineConfig } from "eslint/config";
import jsxA11y from "eslint-plugin-jsx-a11y";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";
import tseslint from "typescript-eslint";

// ESLint's and typescript-eslint's recommended sets and the React hooks
// rules, as Haruspex's web app has; jsx-a11y's recommended set; and the
// rules that hold the web design's security constraints (section 9).
// src/lint-rules.test.ts proves those fire, and that jsx-a11y's do:
// eslint-plugin-jsx-a11y 6.10.2, its newest release, declares ESLint 9 at
// most as its peer, so package.json's overrides lets it take ESLint 10.

const noHtml = "Text from the server is rendered as text, never as HTML (web design 9).";
const noCookie =
  "The session is the server's HttpOnly cookie: the app never reads or writes cookies.";
const oneClient =
  "Every request goes through src/api/client.ts: it holds the request cap, the retry rules and the cross-site Content-Type.";

// Globals that touch cookies, refused everywhere, the client and tests too.
const cookieGlobals = [{ name: "cookieStore", message: noCookie }];

// Ways to make a request, refused everywhere but the client and tests.
const requestGlobals = ["fetch", "XMLHttpRequest", "WebSocket", "EventSource"].map((name) => ({
  name,
  message: oneClient,
}));
const requestProperties = [
  ...["window", "globalThis", "self"].flatMap((object) =>
    ["fetch", "XMLHttpRequest", "WebSocket", "EventSource"].map((property) => ({
      object,
      property,
      message: oneClient,
    })),
  ),
  { object: "navigator", property: "sendBeacon", message: oneClient },
];

export default defineConfig(
  {
    ignores: [
      "dist/**",
      "coverage/**",
      "node_modules/**",
      "src/api/types.gen.ts",
      "src/lib/typed/fold.gen.ts",
    ],
  },
  js.configs.recommended,
  tseslint.configs.recommended,
  reactHooks.configs.flat.recommended,
  jsxA11y.flatConfigs.recommended,
  {
    languageOptions: {
      globals: { ...globals.browser },
    },
  },
  {
    files: ["*.config.{js,ts}", "scripts/**"],
    languageOptions: { globals: { ...globals.node } },
  },
  {
    files: ["src/**/*.{ts,tsx}"],
    rules: {
      "no-eval": "error",
      "no-implied-eval": "error",
      "no-new-func": "error",
      // What a person types and what the server sends are theirs: nothing
      // of it is written to the console, where it outlives the page in a
      // developer's tools and in any log that collects them.
      "no-console": "error",
      "no-restricted-syntax": [
        "error",
        {
          selector: "JSXAttribute[name.name=/^(dangerouslySetInnerHTML|srcDoc)$/]",
          message: noHtml,
        },
        {
          selector: "AssignmentExpression[left.property.name=/^(innerHTML|outerHTML|srcdoc)$/]",
          message: noHtml,
        },
        {
          selector: "AssignmentExpression[left.property.value=/^(innerHTML|outerHTML|srcdoc)$/]",
          message: noHtml,
        },
        {
          selector:
            "CallExpression[callee.property.name=/^(insertAdjacentHTML|setHTMLUnsafe|parseHTMLUnsafe|createContextualFragment)$/]",
          message: noHtml,
        },
        {
          selector:
            "CallExpression[callee.object.name='document'][callee.property.name=/^(write|writeln)$/]",
          message: noHtml,
        },
        {
          selector: "MemberExpression[property.name='cookie'][object.name='document']",
          message: noCookie,
        },
        {
          selector: "MemberExpression[property.name='cookie'][object.property.name='document']",
          message: noCookie,
        },
      ],
      "no-restricted-globals": ["error", ...cookieGlobals, ...requestGlobals],
      "no-restricted-properties": ["error", ...requestProperties],
    },
  },
  {
    // The one place requests are made.
    files: ["src/api/client.ts"],
    rules: {
      "no-restricted-globals": ["error", ...cookieGlobals],
      "no-restricted-properties": "off",
    },
  },
  {
    // Tests stub and spy on fetch.
    files: ["src/**/*.test.{ts,tsx}", "src/test/**"],
    rules: {
      "no-restricted-globals": ["error", ...cookieGlobals],
      "no-restricted-properties": "off",
      "@typescript-eslint/no-explicit-any": "off",
    },
  },
);
