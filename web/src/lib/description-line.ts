import { WHITE_SPACE } from "@/features/quick-add/title";

/** The most of a description a row puts on the page, in code points. */
export const DESCRIPTION_LINE_MAX = 200;
/**
 * The most of a description read for it, in code points: ten times what
 * is kept, room for the marks dropped, and a bound on the work, since a
 * description may be 20,000 code points of one line, and a link's pattern
 * reads ahead from every "[".
 */
export const DESCRIPTION_LINE_READ = 2_000;

// A fence's line (``` or ~~~): dropped, and the lines between kept as text.
const FENCE = /^ {0,3}(?:`{3,}|~{3,})/;
// A rule, a setext heading's underline or a table's line under its head: dropped.
const RULE =
  /^ {0,3}(?:(?:[-*_][ \t]*){3,}|=+[ \t]*|\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)+\|?[ \t]*)$/;
// One of a line's leading marks: a quote's, a list item's, a task box, a heading's hashes.
const LEAD =
  /^[ \t]*(?:>|[-*+](?=[ \t]|$)|[0-9]{1,9}[.)](?=[ \t]|$)|\[[ xX]\](?=[ \t])|#{1,6}(?=[ \t]|$))/;
// A heading's closing hashes.
const CLOSING = /[ \t]+#+[ \t]*$/;
// An image or a link: its words stand for it.
const LINK = /!?\[([^\]]*)\]\([^)]*\)/g;
// An autolink: its address without the angle brackets.
const AUTOLINK = /<((?:https?|mailto):[^<> ]*)>/gi;
const PUNCTUATION = /[!-/:-@[-`{-~]/;
const WORD = /[\p{L}\p{N}]/u;

/**
 * A description as one line of plain text, for a row to show after the
 * task's title: what a reader sees of its markdown, roughly, without its
 * marks. A heuristic, not a second parser (the panel's, lib/markdown.tsx,
 * is the one that reads markdown): it drops the marks of headings,
 * quotes, lists, task boxes, emphasis and code, a fence's lines, rules,
 * and a link's or an image's address, keeping its words; joins the lines
 * with a space; and squeezes white space (WHITE_SPACE, as typed text's)
 * to single spaces. Anything else, raw HTML too, is kept as written: the
 * row shows it as a React text child, never as markup. Only the start is
 * kept, DESCRIPTION_LINE_MAX code points, cut between code points, from
 * the first DESCRIPTION_LINE_READ, so a long description costs a row no
 * more than a short one.
 */
export function descriptionLine(description: string): string {
  const parts: string[] = [];
  let size = 0;
  let fenced = false;
  const head = Array.from(description).slice(0, DESCRIPTION_LINE_READ).join("");
  for (const raw of head.split(/\r\n|\r|\n/)) {
    if (size >= DESCRIPTION_LINE_MAX) break;
    if (FENCE.test(raw)) {
      fenced = !fenced;
      continue;
    }
    const line = squeeze(fenced ? raw : plain(raw));
    if (line === "") continue;
    parts.push(line);
    size += Array.from(line).length + 1;
  }
  const kept = Array.from(parts.join(" ")).slice(0, DESCRIPTION_LINE_MAX);
  while (kept.length > 0 && kept[kept.length - 1] === " ") kept.pop();
  return kept.join("");
}

/** One line outside a fence without its marks, or "" for a rule. */
function plain(line: string): string {
  if (RULE.test(line)) return "";
  let rest = line;
  let heading = false;
  for (let lead = LEAD.exec(rest); lead !== null; lead = LEAD.exec(rest)) {
    heading ||= lead[0].endsWith("#");
    rest = rest.slice(lead[0].length);
  }
  if (heading) rest = rest.replace(CLOSING, "");
  return inline(rest.replace(LINK, "$1").replace(AUTOLINK, "$1"));
}

/** text without emphasis's and code's marks, a backslash's escape taken as the character it escapes. */
function inline(text: string): string {
  const chars = Array.from(text);
  let out = "";
  for (let i = 0; i < chars.length; i++) {
    const c = chars[i];
    if (c === "\\" && i + 1 < chars.length && PUNCTUATION.test(chars[i + 1])) {
      out += chars[++i];
    } else if (c === "*" || c === "~" || c === "`") {
      continue;
    } else if (c === "_" && !(WORD.test(chars[i - 1] ?? "") && WORD.test(chars[i + 1] ?? ""))) {
      continue;
    } else {
      out += c;
    }
  }
  return out;
}

/** text with each run of white space one space, and none at either end. */
function squeeze(text: string): string {
  let out = "";
  let space = false;
  for (const c of text) {
    if (WHITE_SPACE.has(c.codePointAt(0) ?? 0)) {
      space = out !== "";
    } else {
      if (space) out += " ";
      space = false;
      out += c;
    }
  }
  return out;
}
