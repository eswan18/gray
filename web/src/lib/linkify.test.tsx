import { render } from "@testing-library/react";

import { Linkified } from "@/lib/linkify";

// A comment is the user's plain text, as is a description until its
// markdown's code arrives (slots/markdown.tsx): its line breaks kept, its
// http and https URLs links, and nothing in it able to become markup or a
// link of another scheme.

function shown(text: string) {
  const { container } = render(<Linkified text={text} />);
  const links = [...container.querySelectorAll("a")];
  return { container, links, hrefs: links.map((a) => a.getAttribute("href")) };
}

it("links a URL and keeps the full stop after it as text", () => {
  const { container, hrefs, links } = shown("see https://example.com/x.");
  expect(hrefs).toEqual(["https://example.com/x"]);
  expect(links[0]).toHaveTextContent(/^https:\/\/example\.com\/x$/);
  expect(container).toHaveTextContent(/^see https:\/\/example\.com\/x\.$/);
});

it("keeps the brackets around a URL as text", () => {
  const { container, hrefs } = shown("(http://a.test/b)");
  expect(hrefs).toEqual(["http://a.test/b"]);
  expect(container.textContent).toBe("(http://a.test/b)");
});

it("links two URLs on two lines and keeps the line break", () => {
  const { container, hrefs } = shown("one https://a.test/1\ntwo http://b.test/2");
  expect(hrefs).toEqual(["https://a.test/1", "http://b.test/2"]);
  expect(container.textContent).toBe("one https://a.test/1\ntwo http://b.test/2");
  // The line break is shown as one: the text keeps its white space.
  expect(container.firstElementChild).toHaveClass("whitespace-pre-wrap");
});

it("links a URL however its scheme is written, and nothing that only looks like one", () => {
  expect(shown("HTTPS://A.TEST/x").hrefs).toEqual(["HTTPS://A.TEST/x"]);
  expect(shown("xhttps://a.test and https:// and https://.").hrefs).toEqual([]);
});

it.each([
  ["javascript:alert(1)"],
  ["JaVaScRiPt:alert(1)"],
  ["data:text/html,<script>alert(1)</script>"],
  ["vbscript:msgbox(1)"],
  ["file:///etc/passwd"],
  ["//evil.test/x"],
  ['<a href="javascript:alert(1)">click</a>'],
])("leaves %j as text, with no link", (text) => {
  const { container, links } = shown(text);
  expect(links).toEqual([]);
  expect(container.textContent).toBe(text);
});

it("renders markup as the characters typed, never as elements", () => {
  const text = '<b>bold</b> <img src=x onerror="alert(1)"> <script>alert(1)</script>';
  const { container } = shown(text);
  expect(container.querySelector("b, img, script")).toBeNull();
  expect(container.textContent).toBe(text);
});

it("links only the http part of a URL glued to a hostile one", () => {
  const { hrefs, container } = shown('javascript:alert(1)//https://a.test/"onclick="x');
  expect(hrefs).toEqual(["https://a.test/"]);
  expect(container.querySelector("[onclick]")).toBeNull();
  expect(container.textContent).toBe('javascript:alert(1)//https://a.test/"onclick="x');
});

it("opens every link in a new tab that cannot reach back to this one", () => {
  const { links } = shown("https://a.test and http://b.test/c?d=e#f");
  expect(links).toHaveLength(2);
  for (const a of links) {
    expect(a).toHaveAttribute("target", "_blank");
    expect(a).toHaveAttribute("rel", "noopener noreferrer nofollow");
  }
});

it("shows empty text as nothing", () => {
  const { container, links } = shown("");
  expect(links).toEqual([]);
  expect(container.textContent).toBe("");
});
