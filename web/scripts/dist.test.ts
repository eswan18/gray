import { existsSync, readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { beforeAll, describe, expect, it } from "vitest";

import { palette } from "../src/theme/tokens";

// The production build, web/dist, against the page's content security
// policy (appPolicy in api/internal/api/webapp.go): scripts, styles, fonts
// and images from this origin only, no inline script, no data: URL, no eval.
// A build that breaks one of these renders a blank or unstyled page in
// production and nowhere else, since Vite's dev server sends no policy. Run
// it after npm run build: npm run test:dist (make web-check does both).

const web = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.join(web, "dist");
const webappGo = path.join(web, "..", "api", "internal", "api", "webapp.go");

/** Every file under dir, as a path relative to it with forward slashes. */
function walk(dir: string, prefix = ""): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const rel = prefix ? `${prefix}/${entry.name}` : entry.name;
    return entry.isDirectory() ? walk(path.join(dir, entry.name), rel) : [rel];
  });
}

/** The extensions the server serves (webapp.go's fileTypes); it 404s any other file. */
function servedExtensions(): Set<string> {
  const source = readFileSync(webappGo, "utf8");
  const block = /var fileTypes = map\[string\]string\{([\s\S]*?)\n\}/.exec(source);
  if (!block) throw new Error(`no fileTypes map in ${webappGo}`);
  return new Set([...block[1].matchAll(/"(\.[a-z0-9]+)":/g)].map((m) => m[1]));
}

/** A URL of this origin: a path from the root or relative, never another scheme or host. */
function isOwnOrigin(url: string): boolean {
  return !/^[a-z][a-z0-9+.-]*:/i.test(url) && !url.startsWith("//") && !url.startsWith("\\");
}

/** The file in dist that a URL in fromFile names, relative to dist ("../x" when it leaves it). */
function resolveInDist(url: string, fromFile: string): string {
  const clean = url.split(/[?#]/)[0];
  const abs = clean.startsWith("/")
    ? path.join(dist, clean)
    : path.join(dist, path.dirname(fromFile), clean);
  return path.relative(dist, abs).split(path.sep).join("/");
}

let files: string[];
let doc: Document;

beforeAll(() => {
  if (!existsSync(path.join(dist, "index.html"))) {
    throw new Error("web/dist/index.html is missing: run npm run build first");
  }
  files = walk(dist);
  doc = new DOMParser().parseFromString(
    readFileSync(path.join(dist, "index.html"), "utf8"),
    "text/html",
  );
});

describe("the built files", () => {
  it("are all of a type the server serves, and none is a source map", () => {
    const served = servedExtensions();
    expect(served.has(".js") && served.has(".css") && served.has(".woff2")).toBe(true);
    const unserved = files.filter((f) => f !== "index.html" && !served.has(path.extname(f)));
    expect(unserved, `files the server would answer with 404`).toEqual([]);
    expect(files.filter((f) => f.endsWith(".map"))).toEqual([]);
  });

  it("include the app's script, its styles, the theme script and both fonts", () => {
    expect(files.some((f) => /^assets\/.+\.js$/.test(f))).toBe(true);
    expect(files.some((f) => /^assets\/.+\.css$/.test(f))).toBe(true);
    expect(files).toContain("theme.js");
    expect(files.some((f) => /^assets\/inter-latin-.+\.woff2$/.test(f))).toBe(true);
    expect(files.some((f) => /^assets\/jetbrains-mono-latin-.+\.woff2$/.test(f))).toBe(true);
  });

  it("keep the packages in chunks of their own, which the page asks for, and no chunk over 500 kB", () => {
    // A deploy that changes only the app's code changes only its chunk; a
    // returning browser keeps the packages' from its cache.
    const vendor = files.filter((f) => /^assets\/vendor-.+\.js$/.test(f));
    expect(vendor).toHaveLength(1);
    const preloads = [...doc.querySelectorAll('link[rel="modulepreload"]')].map((l) =>
      l.getAttribute("href"),
    );
    expect(preloads).toContain("/" + vendor[0]);
    // Radix's primitives beside them, in a chunk of their own (vite.config.ts).
    const radix = files.filter((f) => /^assets\/radix-.+\.js$/.test(f));
    expect(radix).toHaveLength(1);
    expect(preloads).toContain("/" + radix[0]);
    for (const f of files.filter((f) => /^assets\/.+\.js$/.test(f))) {
      expect(readFileSync(path.join(dist, f)).length, f).toBeLessThan(500_000);
    }
  });

  it("keep the introduction in a chunk of its own, which the page does not load at first", () => {
    // Only an account that is welcomed, or that asks for it, loads it
    // (slots/welcome.tsx; web design 5, "A first visit"). The chunk of the
    // app's code it shares with the page is named by Rolldown after one of
    // its modules, the introduction's small state among them: that one the
    // page loads, as it loads the rest of the app's code.
    const scripts = files.filter((f) => /^assets\/.+\.js$/.test(f));
    const holding = (text: string) =>
      scripts.filter((f) => readFileSync(path.join(dist, f), "utf8").includes(text));
    expect(holding("Welcome to Gray Tasks!")).toHaveLength(1);
    expect(holding("Watch Friday Night Lights")).toEqual(holding("Welcome to Gray Tasks!"));
    const loadedFirst = [
      ...[...doc.querySelectorAll("script[src]")].map((s) => s.getAttribute("src")),
      ...[...doc.querySelectorAll('link[rel="modulepreload"]')].map((l) => l.getAttribute("href")),
    ];
    expect(loadedFirst).not.toContain("/" + holding("Welcome to Gray Tasks!")[0]);
  });
});

describe("the theme's first paint", () => {
  it("runs theme.js first, as a classic script that blocks the page until it has run", () => {
    const first = doc.head.querySelector("script");
    expect(first?.getAttribute("src")).toBe("/theme.js");
    expect(first?.hasAttribute("type")).toBe(false);
    expect(first?.hasAttribute("async")).toBe(false);
    expect(first?.hasAttribute("defer")).toBe(false);
    // Before every stylesheet, so no paint can come before it.
    const stylesheets = [...doc.querySelectorAll('link[rel="stylesheet"]')];
    expect(stylesheets.length).toBeGreaterThan(0);
    for (const sheet of stylesheets) {
      expect(first!.compareDocumentPosition(sheet) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
  });

  it("starts the browser's theme colour at the system theme's background, light first", () => {
    const metas = [...doc.head.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')];
    expect(metas.map((m) => [m.getAttribute("media"), m.content.toUpperCase()])).toEqual([
      ["(prefers-color-scheme: light)", palette.light.bg],
      ["(prefers-color-scheme: dark)", palette.dark.bg],
    ]);
  });
});

describe("installing to a home screen", () => {
  it("has the manifest index.html links, and every icon it names, as a PNG", () => {
    const href = doc.head.querySelector('link[rel="manifest"]')?.getAttribute("href");
    expect(href).toBe("/manifest.webmanifest");
    expect(files).toContain("manifest.webmanifest");
    const manifest = JSON.parse(readFileSync(path.join(dist, "manifest.webmanifest"), "utf8")) as {
      start_url: string;
      icons: { src: string; type: string }[];
    };
    expect(manifest.start_url).toBe("/");
    expect(manifest.icons.length).toBeGreaterThan(0);
    for (const icon of manifest.icons) {
      expect(isOwnOrigin(icon.src), icon.src).toBe(true);
      expect(files, icon.src).toContain(resolveInDist(icon.src, "manifest.webmanifest"));
      expect(icon.type, icon.src).toBe("image/png");
      // After the name, the icons' version (scripts/icons.mjs).
      expect(path.extname(icon.src.split("?")[0]), icon.src).toBe(".png");
    }
    // The tab's icons and the Apple touch icon are links of index.html, so
    // "links only files the build wrote" below holds them to the build.
    expect(doc.head.querySelector('link[rel="apple-touch-icon"]')).not.toBeNull();
    expect(doc.head.querySelectorAll('link[rel="icon"]').length).toBeGreaterThan(0);
  });
});

describe("index.html", () => {
  it("has no inline script: every script is a file of this origin that the build wrote", () => {
    const scripts = [...doc.querySelectorAll("script")];
    expect(scripts.length).toBeGreaterThan(0);
    for (const script of scripts) {
      const src = script.getAttribute("src");
      expect(src, script.outerHTML).toBeTruthy();
      expect(script.textContent?.trim(), script.outerHTML).toBe("");
      expect(isOwnOrigin(src!), src!).toBe(true);
      expect(files, src!).toContain(resolveInDist(src!, "index.html"));
    }
  });

  it("has no inline event handler", () => {
    const handlers = [...doc.querySelectorAll("*")].flatMap((el) =>
      el
        .getAttributeNames()
        .filter((name) => /^on/i.test(name))
        .map((name) => `<${el.localName} ${name}>`),
    );
    expect(handlers).toEqual([]);
  });

  it("names no other origin and no javascript: or data: URL", () => {
    const bad = [...doc.querySelectorAll("*")].flatMap((el) =>
      el
        .getAttributeNames()
        .filter((name) =>
          ["src", "href", "srcset", "action", "formaction", "poster"].includes(name),
        )
        .map((name) => [el.localName, name, el.getAttribute(name) ?? ""] as const)
        .filter(([, , value]) => !isOwnOrigin(value.trim())),
    );
    expect(bad).toEqual([]);
    expect(doc.querySelector("base"), "a <base> (the policy has base-uri 'none')").toBeNull();
  });

  it("links only files the build wrote", () => {
    for (const link of doc.querySelectorAll("link[href]")) {
      const href = link.getAttribute("href")!;
      expect(files, href).toContain(resolveInDist(href, "index.html"));
    }
  });
});

/** CSS from file (a stylesheet, or index.html's own styles) loads only the build's files. */
function expectOwnResources(text: string, file: string) {
  expect(text, file).not.toMatch(/@import/);
  expect(text, file).not.toMatch(/data:/i);
  for (const [, raw] of text.matchAll(/url\(\s*([^)]*?)\s*\)/g)) {
    const url = raw.replace(/^["']|["']$/g, "");
    expect(isOwnOrigin(url), `${file}: url(${url})`).toBe(true);
    expect(files, `${file}: url(${url})`).toContain(resolveInDist(url, file));
  }
}

describe("the stylesheets", () => {
  it("load fonts and images only from files the build wrote, never data: or another origin", () => {
    for (const css of files.filter((f) => f.endsWith(".css"))) {
      expectOwnResources(readFileSync(path.join(dist, css), "utf8"), css);
    }
    for (const style of doc.querySelectorAll("style")) {
      expectOwnResources(style.textContent ?? "", "index.html");
    }
    for (const el of doc.querySelectorAll("[style]")) {
      expectOwnResources(el.getAttribute("style") ?? "", "index.html");
    }
  });
});

describe("the scripts", () => {
  it("inline no data: resource and point at no source map", () => {
    for (const js of files.filter((f) => f.endsWith(".js"))) {
      const text = readFileSync(path.join(dist, js), "utf8");
      expect(text, js).not.toMatch(/["'`(]data:[a-z]+\/[a-z0-9.+-]+[;,]/i);
      expect(text, js).not.toMatch(/sourceMappingURL/);
    }
  });

  it("never eval, which the policy refuses (no 'unsafe-eval')", () => {
    for (const js of files.filter((f) => f.endsWith(".js"))) {
      const text = readFileSync(path.join(dist, js), "utf8");
      expect(text, js).not.toMatch(/\beval\(|\bnew Function\(|\bFunction\(["'`]/);
    }
  });

  it("import nothing from another origin", () => {
    for (const js of files.filter((f) => f.endsWith(".js"))) {
      const text = readFileSync(path.join(dist, js), "utf8");
      expect(text, js).not.toMatch(/\bimport\s*\(\s*["'`](?:[a-z][a-z0-9+.-]*:|\/\/)/i);
      expect(text, js).not.toMatch(/\bfrom\s*["'`](?:[a-z][a-z0-9+.-]*:|\/\/)/i);
      expect(text, js).not.toMatch(/\bimport\s*["'`](?:[a-z][a-z0-9+.-]*:|\/\/)/i);
    }
  });
});
