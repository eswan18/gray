import path from "node:path";
import { fileURLToPath } from "node:url";

import { ESLint, type Linter } from "eslint";

// The lint rules that hold the web design's security constraints (section
// 9): text from the server is never HTML, the app never touches cookies,
// every request goes through src/api/client.ts, and nothing is written to
// the console. Each snippet below must be
// refused by the rule that names it, so a rule that stops firing (a renamed
// option, a selector that no longer matches) fails here, not in review.

const cwd = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const eslint = new ESLint({ cwd });

const NO_HTML = "Text from the server is rendered as text, never as HTML";
const NO_COOKIE = "the app never reads or writes cookies";
const ONE_CLIENT = "Every request goes through src/api/client.ts";

type Refusal = { code: string; rule: string; message?: string };

const htmlSinks: Refusal[] = [
  {
    code: `export const A = (p: { s: string }) => <div dangerouslySetInnerHTML={{ __html: p.s }} />;`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export const A = (p: { s: string }) => <iframe title="x" srcDoc={p.s} />;`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export function f(el: HTMLElement, s: string) { el.innerHTML = s; }`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export function f(el: HTMLElement, s: string) { el.innerHTML += s; }`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export function f(el: HTMLElement, s: string) { el["innerHTML"] = s; }`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export function f(el: HTMLElement, s: string) { el.outerHTML = s; }`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export function f(el: HTMLIFrameElement, s: string) { el.srcdoc = s; }`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export function f(el: HTMLElement, s: string) { el.insertAdjacentHTML("beforeend", s); }`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export function f(el: HTMLElement, s: string) { el.setHTMLUnsafe(s); }`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export function f(r: Range, s: string) { return r.createContextualFragment(s); }`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export function f(s: string) { document.write(s); }`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  {
    code: `export function f(s: string) { document.writeln(s); }`,
    rule: "no-restricted-syntax",
    message: NO_HTML,
  },
  { code: `export const e = eval("1");`, rule: "no-eval" },
  { code: `export const g = new Function("return 1");`, rule: "no-new-func" },
  { code: `setTimeout("alert(1)", 0);`, rule: "no-implied-eval" },
];

const cookies: Refusal[] = [
  { code: `export const c = document.cookie;`, rule: "no-restricted-syntax", message: NO_COOKIE },
  { code: `document.cookie = "a=b";`, rule: "no-restricted-syntax", message: NO_COOKIE },
  {
    code: `export const c = window.document.cookie;`,
    rule: "no-restricted-syntax",
    message: NO_COOKIE,
  },
  {
    code: `export const c = cookieStore.get("session");`,
    rule: "no-restricted-globals",
    message: NO_COOKIE,
  },
];

const requests: Refusal[] = [
  {
    code: `export const r = fetch("/api/v1/me");`,
    rule: "no-restricted-globals",
    message: ONE_CLIENT,
  },
  {
    code: `export const r = window.fetch("/api/v1/me");`,
    rule: "no-restricted-properties",
    message: ONE_CLIENT,
  },
  {
    code: `export const r = globalThis.fetch("/api/v1/me");`,
    rule: "no-restricted-properties",
    message: ONE_CLIENT,
  },
  {
    code: `export const x = new XMLHttpRequest();`,
    rule: "no-restricted-globals",
    message: ONE_CLIENT,
  },
  {
    code: `export const w = new WebSocket("wss://example.com");`,
    rule: "no-restricted-globals",
    message: ONE_CLIENT,
  },
  {
    code: `export const s = new EventSource("/api/v1/events");`,
    rule: "no-restricted-globals",
    message: ONE_CLIENT,
  },
  {
    code: `navigator.sendBeacon("/api/v1/log", "x");`,
    rule: "no-restricted-properties",
    message: ONE_CLIENT,
  },
];

async function lint(code: string, filePath: string): Promise<Linter.LintMessage[]> {
  const [result] = await eslint.lintText(code, { filePath });
  return result.messages;
}

function describeMessages(messages: Linter.LintMessage[]): string {
  return messages.map((m) => `${m.ruleId ?? "fatal"}: ${m.message}`).join("\n") || "(none)";
}

const consoles: Refusal[] = [
  { code: `export function f(text: string) { console.info(text); }`, rule: "no-console" },
  { code: `export function f(text: string) { console.log(text); }`, rule: "no-console" },
  { code: `export function f(e: unknown) { console.error(e); }`, rule: "no-console" },
];

describe.each([
  ["an HTML sink", htmlSinks],
  ["a cookie", cookies],
  ["a request outside the client", requests],
  ["a console call", consoles],
])("lint refuses %s", (_, cases) => {
  it.each(cases)("$code", async ({ code, rule, message }) => {
    const messages = await lint(code, "src/features/x.tsx");
    const hit = messages.find(
      (m) => m.ruleId === rule && m.severity === 2 && (!message || m.message.includes(message)),
    );
    expect(hit, describeMessages(messages)).toBeDefined();
  });
});

it("lets src/api/client.ts make requests, and nothing else there", async () => {
  for (const { code } of requests) {
    const messages = await lint(code, "src/api/client.ts");
    const refusals = messages.filter(
      (m) => m.ruleId === "no-restricted-globals" || m.ruleId === "no-restricted-properties",
    );
    expect(refusals, `${code}\n${describeMessages(messages)}`).toEqual([]);
  }
  // The HTML and cookie rules still hold in the client (a .ts file, so the
  // JSX cases are left out).
  for (const { code, rule } of [...htmlSinks, ...cookies].filter((c) => !c.code.includes("<"))) {
    const messages = await lint(code, "src/api/client.ts");
    expect(
      messages.some((m) => m.ruleId === rule && m.severity === 2),
      `${code}\n${describeMessages(messages)}`,
    ).toBe(true);
  }
});

it("lets tests stub fetch", async () => {
  const messages = await lint(`globalThis.fetch = fetch;`, "src/features/x.test.ts");
  expect(messages, describeMessages(messages)).toEqual([]);
});

it("accepts ordinary code, so the refusals above are the rules' and not a parse error", async () => {
  const code = `export function Title(p: { title: string }) {\n  return <h2>{p.title}</h2>;\n}\n`;
  const messages = await lint(code, "src/features/x.tsx");
  expect(messages, describeMessages(messages)).toEqual([]);
});

it("runs jsx-a11y's rules, which declare ESLint 9 at most as their peer", async () => {
  const cases = [
    [`export const I = () => <img src="/x.png" />;`, "jsx-a11y/alt-text"],
    [
      `export const D = (p: { f(): void }) => <div onClick={p.f} />;`,
      "jsx-a11y/click-events-have-key-events",
    ],
  ] as const;
  for (const [code, rule] of cases) {
    const messages = await lint(code, "src/features/x.tsx");
    expect(
      messages.some((m) => m.ruleId === rule && m.severity === 2),
      `${code}\n${describeMessages(messages)}`,
    ).toBe(true);
  }
});

it("leaves the generated types file alone", async () => {
  expect(await eslint.isPathIgnored("src/api/types.gen.ts")).toBe(true);
});
