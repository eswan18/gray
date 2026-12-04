import type { ReactNode } from "react";

/** An http or https URL: the scheme, then anything up to white space or a character that would end one in text. */
const URL_PATTERN = /\bhttps?:\/\/[^\s<>"'`]+/gi;
/** Punctuation that ends the sentence around a URL rather than the URL. */
const TRAILING = /[.,;:!?)\]}'"]+$/;
/** What is left of a URL once its trailing punctuation is taken off must still name something after the "//". */
const HAS_HOST = /^https?:\/\/[^/]/i;

/**
 * Plain text, its line breaks kept, with each http or https URL a link that
 * opens in a new tab. Everything else is text: the text reaches the page
 * only as React text children and as hrefs that start with http:// or
 * https://, so nothing here can become HTML or a link of another scheme
 * (web design 9).
 */
export function Linkified({ text }: { text: string }) {
  const parts: ReactNode[] = [];
  let last = 0;
  for (const m of text.matchAll(URL_PATTERN)) {
    const url = m[0].replace(TRAILING, "");
    if (!HAS_HOST.test(url)) continue;
    const start = m.index;
    if (start > last) parts.push(text.slice(last, start));
    parts.push(
      <a
        key={start}
        href={url}
        target="_blank"
        rel="noopener noreferrer nofollow"
        className="underline"
      >
        {url}
      </a>,
    );
    last = start + url.length;
  }
  if (last < text.length) parts.push(text.slice(last));
  return <span className="whitespace-pre-wrap break-words">{parts}</span>;
}
