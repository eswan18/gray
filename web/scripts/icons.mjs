// Draws the app's PNG icons from the two hand-written SVGs in public/icons/
// (web plan, Task 17), with @resvg/resvg-js:
//
//   npm run icons            write the PNGs; commit them with the SVGs
//   npm run icons -- --check fail, naming each, when a PNG is not what the
//                            SVGs draw now
//
// The SVGs have no text, so no font is loaded and nothing on this machine
// changes what is drawn.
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
    `${stale.join(", ")}: not what public/icons/*.svg draw now. Run npm run icons and commit the PNGs.`,
  );
  process.exit(1);
}
