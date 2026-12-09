import { Square, SquareCheck } from "lucide-react";
import type { ReactNode } from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkBreaks from "remark-breaks";
import remarkGfm from "remark-gfm";

import { cn } from "@/ui/cn";
import { VisuallyHidden } from "@/ui/visually-hidden";

/** An http or https URL that names something after the "//", as lib/linkify.tsx takes one: the only links made. */
const WEB_URL = /^https?:\/\/[^/]/i;

/**
 * Every element the parse can make (CommonMark and GitHub's tables, task
 * lists, strikethrough, footnotes and bare links): anything else is
 * dropped, its text kept. Raw HTML is never among them: react-markdown
 * turns it into text, never markup.
 */
const ALLOWED = [
  "p",
  "br",
  "em",
  "strong",
  "del",
  "code",
  "pre",
  "blockquote",
  "ul",
  "ol",
  "li",
  "input",
  "h1",
  "h2",
  "h3",
  "h4",
  "h5",
  "h6",
  "a",
  "img",
  "hr",
  "table",
  "thead",
  "tbody",
  "tr",
  "th",
  "td",
  "sup",
  "section",
];

/** A heading's look by its depth in the text: the first two a step up from the body, the rest the body's size. */
const HEADING_LOOK = [
  "text-[15px] font-semibold",
  "text-[15px] font-semibold",
  "font-semibold",
  "font-semibold",
  "font-semibold",
  "font-semibold",
];

/** Whether className, as react-markdown passes it, names cls. */
const hasClass = (className: string | undefined, cls: string) =>
  className?.split(" ").includes(cls) ?? false;

/** URLs as the description keeps them: an http or https URL, else none (the element shows its text). */
const onlyWeb = (url: string) => (WEB_URL.test(url) ? url : "");

/**
 * Every element's look, each drawn from its children alone: no class, id
 * or attribute of the parse's reaches the page but an http or https link's
 * href and a task item's state.
 */
function components(headingLevel: 2 | 3): Components {
  const heading = (depth: number) =>
    function Heading({ children }: { children?: ReactNode }) {
      // An empty heading ("#" alone) names nothing: none.
      if (children === undefined || children === null || children === "") return null;
      const Tag = headingLevel === 2 ? "h2" : "h3";
      return <Tag className={cn("text-fg", HEADING_LOOK[depth - 1])}>{children}</Tag>;
    };
  return {
    p: ({ children }) => <p>{children}</p>,
    strong: ({ children }) => <strong className="font-semibold text-fg">{children}</strong>,
    em: ({ children }) => <em>{children}</em>,
    del: ({ children }) => <del>{children}</del>,
    code: ({ children }) => (
      <code className="rounded-sm bg-chip px-1 font-mono text-[0.92em]">{children}</code>
    ),
    // A block of code wraps rather than scrolls, so that nothing in the
    // panel scrolls sideways or needs a stop in Tab's order to.
    pre: ({ children }) => (
      <pre
        className={cn(
          "rounded-md bg-chip px-2.5 py-2 font-mono text-[0.92em] whitespace-pre-wrap [overflow-wrap:anywhere]",
          "[&_code]:bg-transparent [&_code]:p-0 [&_code]:text-[1em]",
        )}
      >
        {children}
      </pre>
    ),
    blockquote: ({ children }) => (
      <blockquote className="flex flex-col gap-2 border-l-2 border-line-strong pl-3 text-muted">
        {children}
      </blockquote>
    ),
    ul: ({ children }) => <ul className="flex list-disc flex-col gap-0.5 pl-5">{children}</ul>,
    ol: ({ children, start }) => (
      <ol start={start} className="flex list-decimal flex-col gap-0.5 pl-5">
        {children}
      </ol>
    ),
    // A task item's marker is the box, not the bullet; its nested lists
    // and paragraphs (a loose list's) keep their room.
    li: ({ children, className }) => (
      <li
        className={cn(
          "[&>ol]:mt-0.5 [&>p+p]:mt-2 [&>ul]:mt-0.5",
          hasClass(className, "task-list-item") && "relative list-none",
        )}
      >
        {children}
      </li>
    ),
    // A task item's box, read only: shown as a mark, and said as words,
    // since a checkbox here would be a control that does nothing.
    input: ({ type, checked }) =>
      type === "checkbox" ? (
        <span className="absolute top-[0.2em] -left-5 text-muted">
          {checked ? (
            <SquareCheck aria-hidden="true" size={14} />
          ) : (
            <Square aria-hidden="true" size={14} />
          )}
          <VisuallyHidden>{checked ? "Done: " : "To do: "}</VisuallyHidden>
        </span>
      ) : null,
    h1: heading(1),
    h2: heading(2),
    h3: heading(3),
    h4: heading(4),
    h5: heading(5),
    h6: heading(6),
    a: ({ href, children }) =>
      href && WEB_URL.test(href) ? (
        <a href={href} target="_blank" rel="noopener noreferrer nofollow" className="underline">
          {children}
        </a>
      ) : (
        <>{children}</>
      ),
    // An image is never loaded: its words, if it has any, stand for it.
    img: ({ alt }) => (alt ? <>{alt}</> : null),
    hr: () => <hr className="border-line" />,
    table: ({ children }) => (
      <table className="w-full table-fixed border-collapse text-left [overflow-wrap:anywhere]">
        {children}
      </table>
    ),
    th: ({ children, style }) => (
      <th style={style} className="border-b border-line-strong px-2 py-1 font-semibold text-fg">
        {children}
      </th>
    ),
    td: ({ children, style }) => (
      <td style={style} className="border-b border-line px-2 py-1">
        {children}
      </td>
    ),
    // A footnote's list: no landmark, and none of its ids.
    section: ({ children }) => <div className="flex flex-col gap-2">{children}</div>,
  };
}

/** The components for each heading level, made once, so that a render keeps every element it made before. */
const AT_LEVEL = { 2: components(2), 3: components(3) } as const;

/**
 * A task's description as markdown (CommonMark, with GitHub's tables, task
 * lists, strikethrough and bare links), each line break kept as one, built
 * as React elements, never HTML:
 *
 *   - Raw HTML in the text is shown as its text, never as markup.
 *   - A link is made only of an http or https URL, written as a link or
 *     bare, and opens in a new tab as Linkified's do; any other (a
 *     javascript: or data: URL, a relative one, an email address) is its
 *     text alone.
 *   - An image is never loaded, nor an <img> made: its words stand for it.
 *   - A heading is at headingLevel whatever its depth in the text (the
 *     level of the panel's sections, under the task's title), its depth
 *     shown by its size alone, so that the panel's outline holds.
 *   - A task list's boxes are marks with words ("Done: ", "To do: "),
 *     never controls.
 *
 * This file and the parser are a chunk of their own, loaded when a
 * description is first shown (slots/markdown.tsx).
 */
export function Markdown({ text, headingLevel }: { text: string; headingLevel: 2 | 3 }) {
  return (
    <div className="flex min-w-0 flex-col gap-2 [overflow-wrap:anywhere]">
      <ReactMarkdown
        remarkPlugins={[remarkGfm, remarkBreaks]}
        allowedElements={ALLOWED}
        unwrapDisallowed
        urlTransform={onlyWeb}
        components={AT_LEVEL[headingLevel]}
      >
        {text}
      </ReactMarkdown>
    </div>
  );
}
