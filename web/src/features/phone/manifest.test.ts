import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { palette } from "@/theme/tokens";

// What lets the app install to a phone's home screen and open full screen
// (web design 9, "Phone"): the manifest, the icons it and index.html name,
// and the two hand-written SVGs the icons are drawn from (npm run icons,
// scripts/icons.mjs). The built files are checked again in dist.test.ts.

const web = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../../..");
const pub = path.join(web, "public");
const read = (file: string) => readFileSync(path.join(web, file));

type Icon = { src: string; sizes: string; type: string; purpose?: string };
type Manifest = {
  name: string;
  short_name: string;
  start_url: string;
  scope: string;
  display: string;
  background_color: string;
  theme_color: string;
  icons: Icon[];
};

const manifest = JSON.parse(read("public/manifest.webmanifest").toString("utf8")) as Manifest;
const html = new DOMParser().parseFromString(read("index.html").toString("utf8"), "text/html");

/** A PNG's width and height, from its IHDR chunk, which the signature is followed by. */
function pngSize(file: string): { width: number; height: number } {
  const png = readFileSync(file);
  expect(png.subarray(0, 8), `${file}: the PNG signature`).toEqual(
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
  );
  expect(png.subarray(12, 16).toString("latin1"), `${file}: IHDR first`).toBe("IHDR");
  return { width: png.readUInt32BE(16), height: png.readUInt32BE(20) };
}

/** The file in public/ that a URL of this origin names. */
const inPublic = (url: string) => {
  expect(url, "a path from this origin's root").toMatch(/^\/[a-z0-9/._-]+(\?v=[0-9a-f]{8})?$/);
  return path.join(pub, url.split("?")[0]);
};

/**
 * The icons' version: every link to an icon ends "?v=" and this, the first
 * eight hex digits of the SHA-256 of the two SVGs, so that a changed icon
 * has a changed address (a browser keeps a tab's icon by its address for
 * days). scripts/icons.mjs writes it; its --check, run below, refuses
 * another.
 */
const iconsVersion = createHash("sha256")
  .update(read("public/icons/icon.svg"))
  .update(read("public/icons/icon-maskable.svg"))
  .digest("hex")
  .slice(0, 8);
const versioned = (file: string) => `${file}?v=${iconsVersion}`;

describe("the manifest", () => {
  it("installs Gray as a full-screen app of this origin", () => {
    expect(manifest.name).toBe("Gray");
    expect(manifest.short_name).toBe("Gray");
    expect(manifest.display).toBe("standalone");
    expect(manifest.start_url).toBe("/");
    expect(manifest.scope).toBe("/");
  });

  it("colours the app's frame and splash with the light theme's background", () => {
    expect(manifest.theme_color).toBe(palette.light.bg);
    expect(manifest.background_color).toBe(palette.light.bg);
  });

  it("names PNG icons that exist, at the sizes they claim, a maskable one among them", () => {
    expect(manifest.icons.length).toBeGreaterThan(0);
    for (const icon of manifest.icons) {
      expect(icon.type, icon.src).toBe("image/png");
      const [w, h] = icon.sizes.split("x").map(Number);
      expect(pngSize(inPublic(icon.src)), icon.src).toEqual({ width: w, height: h });
    }
    const sizes = (purpose: string) =>
      manifest.icons.filter((i) => (i.purpose ?? "any") === purpose).map((i) => i.sizes);
    // Android asks for 192 and 512 (the splash screen); a maskable icon
    // fills the launcher's own shape.
    expect(sizes("any")).toEqual(expect.arrayContaining(["192x192", "512x512"]));
    expect(sizes("maskable")).toEqual(["512x512"]);
    for (const icon of manifest.icons) {
      expect(icon.src, "at the icons' version").toBe(versioned(icon.src.split("?")[0]));
    }
  });
});

describe("index.html", () => {
  const attr = (selector: string, name: string) =>
    html.head.querySelector(selector)?.getAttribute(name) ?? null;

  it("links the manifest, the icons and the Apple touch icon", () => {
    expect(attr('link[rel="manifest"]', "href")).toBe("/manifest.webmanifest");
    expect(attr('link[rel="icon"][type="image/svg+xml"]', "href")).toBe(
      versioned("/icons/icon.svg"),
    );
    expect(attr('link[rel="icon"][type="image/png"]', "href")).toBe(
      versioned("/icons/icon-32.png"),
    );
    expect(attr('link[rel="icon"][type="image/png"]', "sizes")).toBe("32x32");
    expect(attr('link[rel="apple-touch-icon"]', "href")).toBe(versioned("/icons/icon-180.png"));
    expect(pngSize(inPublic("/icons/icon-32.png"))).toEqual({ width: 32, height: 32 });
    expect(pngSize(inPublic("/icons/icon-180.png"))).toEqual({ width: 180, height: 180 });
  });

  it("names the app on a home screen", () => {
    expect(attr('meta[name="mobile-web-app-capable"]', "content")).toBe("yes");
    expect(attr('meta[name="apple-mobile-web-app-title"]', "content")).toBe("Gray");
  });

  it("starts the browser's frame at the system theme's background, light or dark", () => {
    const colours = [...html.head.querySelectorAll('meta[name="theme-color"]')].map((m) => [
      m.getAttribute("media"),
      m.getAttribute("content"),
    ]);
    expect(colours).toEqual([
      ["(prefers-color-scheme: light)", palette.light.bg],
      ["(prefers-color-scheme: dark)", palette.dark.bg],
    ]);
  });
});

/** The numeric attributes of the first element named tag in an SVG. */
function svgNumbers(svg: string, tag: string): Record<string, number> {
  const el = new RegExp(`<${tag}\\b([^>]*)/?>`).exec(svg);
  expect(el, `a <${tag}>`).not.toBeNull();
  return Object.fromEntries(
    [...el![1].matchAll(/([a-z-]+)="(-?[0-9.]+)"/g)].map(([, k, v]) => [k, Number(v)]),
  );
}

describe("the icons' sources", () => {
  // Gray's mark: three bands, touching, across a black square, rising to
  // the right: a thin near-white one, a wide dark gray one under it, and a
  // mid gray one under that, between the two in width. Drawn without text,
  // so no font is needed, and with nothing fetched: the one reference is
  // the clip to the square's own shape.
  const BLACK = "#0B0B0A";
  const BANDS = ["#EDEDEA", "#4B4B48", "#8E8E8A"];

  /** The bands of an icon's source, top to bottom: each one's fill, top and height. */
  function bands(svg: string): { fill: string; y: number; height: number }[] {
    return [
      ...svg.matchAll(
        /<rect x="[^"]+" y="([0-9.]+)" width="[^"]+" height="([0-9.]+)" fill="([^"]+)"\/>/g,
      ),
    ].map(([, y, height, fill]) => ({ fill, y: Number(y), height: Number(height) }));
  }

  it.each(["icons/icon.svg", "icons/icon-maskable.svg"])(
    "%s is the three bands on the black square",
    (file) => {
      const svg = read(`public/${file}`).toString("utf8");
      expect(svg).not.toMatch(/<text|<image|<script|<foreignObject|href=|url\((?!#tile\))/);
      const viewBox = /viewBox="0 0 ([0-9.]+) ([0-9.]+)"/.exec(svg);
      expect(viewBox).not.toBeNull();
      const size = Number(viewBox![1]);
      expect(Number(viewBox![2])).toBe(size);
      expect(svg).toContain(`<rect width="${size}" height="${size}"`);
      expect(svg).toMatch(new RegExp(`fill="${BLACK}"`));
      expect(svg).toContain(`rotate(-45 ${size / 2} ${size / 2})`);

      const drawn = bands(svg);
      expect(drawn.map((b) => b.fill)).toEqual(BANDS);
      // Touching: each begins where the one above ends, or a hair inside
      // it, so that no line of black shows between them.
      for (let i = 1; i < drawn.length; i++) {
        const above = drawn[i - 1];
        expect(drawn[i].y).toBeLessThanOrEqual(above.y + above.height);
        expect(drawn[i].y).toBeGreaterThan(above.y + above.height - 1);
      }
      // Thin, wide, and between the two.
      const [light, dark, mid] = drawn.map((b) => b.height);
      expect(light).toBeLessThan(mid);
      expect(mid).toBeLessThan(dark);
    },
  );

  /** The check of an icon's source: its points, in the bands' own turned space, its stroke and its width. */
  function check(svg: string): { points: [number, number][]; stroke: string; width: number } {
    const el =
      /<polyline points="([^"]+)" fill="none" stroke="([^"]+)" stroke-width="([0-9.]+)"\/>/.exec(
        svg,
      );
    expect(el, "a <polyline>").not.toBeNull();
    const points = el![1].split(" ").map((p) => p.split(",").map(Number) as [number, number]);
    return { points, stroke: el![2], width: Number(el![3]) };
  }

  it.each(["icons/icon.svg", "icons/icon-maskable.svg"])(
    "%s has a small check under the bands, in the wide band's gray, its long stroke parallel to them",
    (file) => {
      const svg = read(`public/${file}`).toString("utf8");
      const { points, stroke } = check(svg);
      expect(stroke).toBe(BANDS[1]);
      // Drawn inside the bands' turn: down its short stroke, then along
      // its long one, which lies as the bands do.
      const [[x0, y0], [x1, y1], [x2, y2]] = points;
      expect(x1).toBe(x0);
      expect(y2).toBe(y1);
      expect(x2 - x1).toBeGreaterThan(y1 - y0);
      expect(y1 - y0).toBeGreaterThan(0);
      // Under the last band, clear of it.
      const last = bands(svg).at(-1)!;
      expect(y0).toBeGreaterThan(last.y + last.height);
    },
  );

  it("are what the committed PNGs were drawn from (npm run icons)", () => {
    // The script draws every PNG again in memory and fails, naming each,
    // where the file differs. resvg draws the same bytes on macOS and on
    // Linux, arm64 and x86-64.
    execFileSync(process.execPath, [path.join(web, "scripts", "icons.mjs"), "--check"], {
      stdio: "pipe",
    });
  });

  it("keeps the maskable icon's square full bleed and its bands across the safe zone", () => {
    const svg = read("public/icons/icon-maskable.svg").toString("utf8");
    const size = svgNumbers(svg, "rect").width;
    // A launcher may cut the icon to any shape that holds the central
    // circle of 80% of its width: the square must reach every edge,
    // unrounded, and every band must cross that circle, so that all three
    // show whatever the shape.
    expect(svg).not.toMatch(/\brx="/);
    for (const band of bands(svg)) {
      const nearest = Math.min(
        Math.abs(band.y - size / 2),
        Math.abs(band.y + band.height - size / 2),
      );
      expect(nearest, band.fill).toBeLessThan(0.4 * size);
    }
    // The check, to its stroke's outer edge, lies wholly inside it.
    const { points, width } = check(svg);
    const xs = points.map(([x]) => x);
    const ys = points.map(([, y]) => y);
    for (const x of [Math.min(...xs) - width / 2, Math.max(...xs)]) {
      for (const y of [Math.min(...ys), Math.max(...ys) + width / 2]) {
        expect(Math.hypot(x - size / 2, y - size / 2), `${x},${y}`).toBeLessThan(0.4 * size);
      }
    }
  });
});
