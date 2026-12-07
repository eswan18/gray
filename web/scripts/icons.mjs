// Draws the app's PNG icons from the two hand-written SVGs in public/icons/
// (web plan, Task 17), with @resvg/resvg-js:
//
//   npm run icons            write the PNGs and the icon links' version;
//                            commit them with the SVGs
//   npm run icons -- --check fail, naming each, when a PNG is not what the
//                            SVGs draw now, or a link carries another
//                            version
//
// The SVGs have no text, so no font is loaded and nothing on this machine
// changes what is drawn.
import { createHash } from "node:crypto";
import { readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { Resvg } from "@resvg/resvg-js";

const icons = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "public", "icons");

// Each PNG, by name, with its width and height and the SVG it is drawn
// from. The manifest names 192, 512 and the maskable 512; index.html names
// 32, the browser tab's, and 180, the Apple touch icon. iOS rounds the
// touch icon's corners itself and shows anything transparent as black, so
// it is drawn from the full-bleed maskable square, whose bands are the same.
const renders = [
  { png: "icon-32.png", size: 32, svg: "icon.svg" },
  { png: "icon-180.png", size: 180, svg: "icon-maskable.svg" },
  { png: "icon-192.png", size: 192, svg: "icon.svg" },
  { png: "icon-512.png", size: 512, svg: "icon.svg" },
  { png: "icon-maskable-512.png", size: 512, svg: "icon-maskable.svg" },
];

const check = process.argv.includes("--check");
const stale = [];

// Every link to an icon carries the icons' version, "?v=" and the first
// eight hex digits of the SHA-256 of the two SVGs: a browser keeps a tab's
// icon by its address for days, whatever the server says of caching, and
// an edge in front may keep it for hours, so a changed icon needs a changed
// address to be seen. The links are index.html's and the manifest's; this
// script writes the version into both, and --check fails when either
// carries another.
const version = createHash("sha256")
  .update(readFileSync(path.join(icons, "icon.svg")))
  .update(readFileSync(path.join(icons, "icon-maskable.svg")))
  .digest("hex")
  .slice(0, 8);
const web = path.resolve(icons, "..", "..");
const linking = [path.join(web, "index.html"), path.join(web, "public", "manifest.webmanifest")];
const link = /(\/icons\/[a-z0-9.-]+\.(?:svg|png))(?:\?v=[0-9a-f]+)?/g;
for (const file of linking) {
  const have = readFileSync(file, "utf8");
  const want = have.replace(link, `$1?v=${version}`);
  if (have === want) continue;
  if (check) stale.push(`${path.basename(file)} (the icons' version, ${version})`);
  else {
    writeFileSync(file, want);
    console.log(`${path.relative(web, file)}: icon links at ?v=${version}`);
  }
}
for (const { png, size, svg } of renders) {
  const source = readFileSync(path.join(icons, svg));
  const drawn = new Resvg(source, {
    fitTo: { mode: "width", value: size },
    font: { loadSystemFonts: false },
    logLevel: "error",
  })
    .render()
    .asPng();
  const file = path.join(icons, png);
  if (check) {
    let have = null;
    try {
      have = readFileSync(file);
    } catch {
      // Missing: stale.
    }
    if (!have || !have.equals(drawn)) stale.push(png);
  } else {
    writeFileSync(file, drawn);
    console.log(`public/icons/${png}: ${size}x${size} from ${svg}`);
  }
}
if (stale.length > 0) {
  console.error(
    `${stale.join(", ")}: not what public/icons/*.svg draw now. Run npm run icons and commit what it writes.`,
  );
  process.exit(1);
}
