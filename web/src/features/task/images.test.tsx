import { fireEvent, screen } from "@testing-library/react";

import { readDraft } from "@/lib/drafts";
import * as images from "@/lib/images";
import { task, user } from "@/test/fixtures";
import { deferred, gray, ok } from "@/test/http";
import { fakeClockForScreens, held, settle, settleSteps } from "@/test/task-panel";
import { openPanel } from "@/test/task-pieces";

fakeClockForScreens();
afterEach(() => {
  vi.restoreAllMocks();
});

const t = task({ description: null });
const me = user();
const id = "11111111-2222-4333-8444-555555555555";
const src = `/api/internal/images/${id}`;
const line = `![screen.png](${src})`;
const comment = () => screen.getByRole("textbox", { name: "Add a comment" });
const description = () => screen.getByRole("textbox", { name: "Description" });
const button = (name: string) => screen.getByRole("button", { name });
function paste(field: HTMLElement, name = "screen.png", type = "image/png") {
  fireEvent.paste(field, { clipboardData: { files: [new File(["bytes"], name, { type })] } });
}

it("keeps remote, inline and malformed Markdown as text, including other API paths", () => {
  const words = [
    "![a](https://example.org/image.jpg)",
    "![b](/api/me)",
    "see " + line,
    `![c](${src}?token)`,
    `![d](${src}/../file)`,
    "",
  ].join("\n");
  const pictures = [{ alt: "screen.png", src }];
  expect(images.splitImages(images.withImages(words, pictures))).toEqual({
    text: words,
    images: pictures,
  });
  expect(images.withImages("", pictures)).toBe(line);
});

it("queues screenshots and preserves typing while prohibiting a partial send", async () => {
  const { user, srv } = await openPanel(t, { me });
  vi.spyOn(images, "prepareImage").mockResolvedValue("encoded");
  const uploads = held("post", "/api/internal/images");
  paste(comment());
  await settle(() => uploads.length === 1);
  paste(comment(), "another.png");
  await user.type(comment(), "Draft{Enter}");
  expect(button("Add comment")).toBeDisabled();
  expect(srv.writes()).toEqual([]);
  expect(JSON.parse(uploads[0].seen.body)).toEqual({ data: "encoded" });
  uploads[0].answer(ok({ id }));
  await settle(() => uploads.length === 2);
  uploads[1].answer(ok({ id: "aaaaaaaa-2222-4333-8444-555555555555" }));
  await settle(() => screen.queryByText("Uploading image…") === null);
  expect(comment()).toHaveValue("Draft");
  await user.click(button("Remove another.png"));
  expect(readDraft(`comment:${t.id}`)).toBe("Draft\n" + line);
  await user.click(button("Add comment"));
  await settle(() => srv.comments.length === 1 && comment().matches(":placeholder-shown"));
  expect(srv.comments[0].body).toBe("Draft\n" + line);
  expect(readDraft(`comment:${t.id}`)).toBe("");
});

it("rejects unsupported files and keeps the comment when storage is full", async () => {
  const { user } = await openPanel(t, { me });
  const prepare = vi.spyOn(images, "prepareImage").mockResolvedValue("encoded");
  const uploads = held("post", "/api/internal/images");
  await user.type(comment(), "My notes");
  paste(comment(), "file.pdf", "application/pdf");
  expect(screen.getByRole("alert")).toHaveTextContent("Choose a PNG");
  expect(prepare).not.toHaveBeenCalled();
  paste(comment());
  await settle(() => uploads.length === 1);
  uploads[0].answer(gray(400, "VALIDATION_ERROR", "Storage full"));
  await settle(() => screen.queryByText("Storage full") !== null);
  expect(comment()).toHaveValue("My notes");
  expect(button("Add comment")).toBeEnabled();
});

it("opens the phone file picker and saves the chosen image without a caption", async () => {
  const { user, srv } = await openPanel(t, { me, layout: "phone" });
  const picker = button("Attach image to comment");
  const input = picker.previousElementSibling as HTMLInputElement;
  expect(input).toHaveAttribute("type", "file");
  expect(input.multiple).toBe(true);
  const clicked = vi.spyOn(input, "click");
  const prepare = vi.spyOn(images, "prepareImage").mockResolvedValue("encoded");
  const uploads = held("post", "/api/internal/images");
  await user.click(picker);
  expect(clicked).toHaveBeenCalledOnce();
  const photo = new File(["bytes"], "view[1].webp", { type: "image/webp" });
  fireEvent.change(input, { target: { files: [photo] } });
  await settle(() => uploads.length === 1);
  expect(prepare).toHaveBeenCalledWith(photo);
  uploads[0].answer(ok({ id }));
  await settle(() => screen.queryByText("Uploading image…") === null);
  expect(button("Remove view 1 .webp")).toBeVisible();
  await user.click(button("Add comment"));
  await settle(() => srv.comments.length === 1);
  expect(srv.comments[0].body).toBe(`![view 1 .webp](${src})`);
});

it("ignores an image still encoding when the description was cancelled", async () => {
  const { user, srv } = await openPanel(t, { me });
  const encoded = deferred<string>();
  vi.spyOn(images, "prepareImage").mockReturnValue(encoded.promise);
  const uploads = held("post", "/api/internal/images");
  await user.click(button("Add a description"));
  paste(description());
  expect(button("Save")).toBeDisabled();
  await user.keyboard("{Escape}");
  encoded.resolve("encoded");
  await settleSteps();
  expect(uploads).toHaveLength(0);
  expect(srv.writes()).toEqual([]);
  expect(readDraft(`description:${t.id}`)).toBe("");
  expect(button("Add a description")).toBeVisible();
});

it("restores a description rejected on save so an expired image can be removed", async () => {
  const { user, srv } = await openPanel(t, { me });
  srv.refuseNext(
    "PATCH",
    gray(400, "VALIDATION_ERROR", "Invalid", {
      fields: { description: ["An image is unavailable."] },
    }),
  );
  await user.click(button("Add a description"));
  fireEvent.change(description(), { target: { value: "Notes\n" + line } });
  await user.click(button("Save"));
  await settle(() => screen.queryByText("An image is unavailable.") !== null);
  expect(description()).toHaveValue("Notes");
  await user.click(button("Remove screen.png"));
  await user.click(button("Save"));
  await settle(() => srv.task?.description === "Notes");
});

it.each(["desktop", "phone"] as const)(
  "views a draft without committing or cancelling it on %s",
  async (layout) => {
    const { user, srv } = await openPanel(t, { me, layout });
    await user.click(button("Add a description"));
    fireEvent.change(description(), { target: { value: "Notes\n" + line } });
    await user.click(button("View screen.png"));
    expect(screen.getByRole("dialog", { name: "screen.png" })).toBeVisible();
    expect(button("Close image")).toHaveFocus();
    await user.keyboard("{Escape}");
    await settle(() => screen.queryByRole("dialog", { name: "screen.png" }) === null);
    await settle(() => button("View screen.png") === document.activeElement);
    expect(description()).toHaveValue("Notes");
    expect(button("Remove screen.png")).toBeVisible();
    expect(readDraft(`description:${t.id}`)).toBe("Notes\n" + line);
    expect(srv.writes()).toEqual([]);
  },
);

it("shows both destinations before aiming and ignores text drags and misses", async () => {
  const { user, srv } = await openPanel(t, { me });
  await user.type(comment(), "Keep this");
  const file = new File(["bytes"], "screen.png", { type: "image/png" });
  const drag = { dataTransfer: { types: ["Files"], files: [file] } };
  const labels = () => screen.queryAllByText(/^Add image to/);
  expect(fireEvent.dragOver(comment(), { dataTransfer: { types: ["text/plain"] } })).toBe(true);
  expect(labels()).toHaveLength(0);
  fireEvent.dragEnter(document.body, drag);
  expect(screen.getByText("Add image to description")).toBeVisible();
  expect(screen.getByText("Add image to comment")).toBeVisible();
  fireEvent.dragLeave(document.body, drag);
  expect(labels()).toHaveLength(0);
  fireEvent.dragEnter(document.body, drag);
  expect(fireEvent.drop(document.body, drag)).toBe(false);
  expect(labels()).toHaveLength(0);
  // Cancelling in the source application can end a drag silently.
  fireEvent.dragOver(document.body, drag);
  expect(labels()).toHaveLength(2);
  await settle(() => labels().length === 0);
  expect(comment()).toHaveValue("Keep this");
  expect(srv.writes()).toEqual([]);
});

it("does not attach images dropped on Schedule or Organize", async () => {
  const { srv } = await openPanel(t, { me });
  const prepare = vi.spyOn(images, "prepareImage").mockResolvedValue("encoded");
  const file = new File(["bytes"], "screen.png", { type: "image/png" });
  for (const name of ["Schedule", "Organize"]) {
    const target = screen.getByRole("group", { name });
    const dataTransfer = { types: ["Files"], files: [file], dropEffect: "copy" };
    fireEvent.dragOver(target, { dataTransfer });
    expect(dataTransfer.dropEffect).toBe("none");
    expect(fireEvent.drop(target, { dataTransfer })).toBe(false);
  }
  expect(prepare).not.toHaveBeenCalled();
  expect(button("Add a description")).toBeVisible();
  expect(srv.writes()).toEqual([]);
});

it.each(["description", "comment"])(
  "drops into the %s section without aiming at a textbox",
  async (field) => {
    const { srv } = await openPanel(t, { me });
    vi.spyOn(images, "prepareImage").mockResolvedValue("encoded");
    const uploads = held("post", "/api/internal/images");
    const target =
      field === "description"
        ? button("Add a description")
        : screen.getByRole("heading", { name: "Comments" });
    const file = new File(["bytes"], "screen.png", { type: "image/png" });
    const dataTransfer = { types: ["Files"], files: [file], dropEffect: "none" };
    fireEvent.dragOver(target, { dataTransfer });
    expect(dataTransfer.dropEffect).toBe("copy");
    fireEvent.drop(target, { dataTransfer });
    expect(screen.queryByText(/^Add image to/)).toBeNull();
    await settle(() => uploads.length === 1);
    uploads[0].answer(ok({ id }));
    await settle(() => screen.queryByText("Uploading image…") === null);
    expect(button("Remove screen.png")).toBeVisible();
    expect(readDraft(`${field}:${t.id}`)).toBe(line);
    expect(srv.writes()).toEqual([]);
  },
);
