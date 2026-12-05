import { pointIn, takesContextMenu } from "@/features/row-menu/context-menu";

// Which contextmenu events a row takes for its own menu, and which it
// leaves to the browser's (web design 6, "Quick actions").

/** A row (a checkbox, a link and a field in an li) and a paragraph outside it, on an empty page. */
function row() {
  document.body.replaceChildren();
  const ul = document.createElement("ul");
  const li = document.createElement("li");
  li.id = "row-1";
  const check = document.createElement("span");
  check.setAttribute("role", "checkbox");
  const link = document.createElement("a");
  link.href = "/task/1";
  link.textContent = "Pay rent";
  const field = document.createElement("input");
  field.setAttribute("aria-label", "A field");
  li.append(check, link, field);
  ul.append(li);
  const outside = document.createElement("p");
  outside.id = "outside";
  outside.textContent = "Elsewhere";
  document.body.append(ul, outside);
  return li;
}

/** A contextmenu event on target, with Shift held or not. */
function on(target: Element, shiftKey = false) {
  const e = new MouseEvent("contextmenu", { bubbles: true, cancelable: true, shiftKey });
  Object.defineProperty(e, "target", { value: target });
  return e;
}

afterEach(() => window.getSelection()?.removeAllRanges());

it("takes a right-click anywhere on the row", () => {
  const li = row();
  expect(takesContextMenu(on(li.querySelector("a")!), li, window.getSelection())).toBe(true);
  expect(takesContextMenu(on(li.querySelector("[role=checkbox]")!), li, null)).toBe(true);
  expect(takesContextMenu(on(li), li, null)).toBe(true);
});

it("leaves the browser's own with Shift held", () => {
  const li = row();
  expect(takesContextMenu(on(li.querySelector("a")!, true), li, null)).toBe(false);
});

it("leaves the browser's own in a field", () => {
  const li = row();
  expect(takesContextMenu(on(li.querySelector("input")!), li, null)).toBe(false);
});

it("leaves the browser's own over text selected in the row, and only there", () => {
  const li = row();
  const link = li.querySelector("a")!;
  const range = document.createRange();
  range.selectNodeContents(link);
  window.getSelection()!.removeAllRanges();
  window.getSelection()!.addRange(range);
  expect(takesContextMenu(on(link), li, window.getSelection())).toBe(false);
  const elsewhere = document.createRange();
  elsewhere.selectNodeContents(document.getElementById("outside")!);
  window.getSelection()!.removeAllRanges();
  window.getSelection()!.addRange(elsewhere);
  expect(takesContextMenu(on(link), li, window.getSelection())).toBe(true);
});

it("takes nothing from outside the row, as an event through a portal is", () => {
  const li = row();
  expect(takesContextMenu(on(document.getElementById("outside")!), li, null)).toBe(false);
});

it("tells a pointer's place on the row from a key's, which has none there", () => {
  const li = row();
  vi.spyOn(li, "getBoundingClientRect").mockReturnValue(new DOMRect(10, 100, 700, 38));
  expect(pointIn(li, 40, 120)).toBe(true);
  expect(pointIn(li, 0, 0)).toBe(false);
  expect(pointIn(li, 40, 140)).toBe(false);
});
