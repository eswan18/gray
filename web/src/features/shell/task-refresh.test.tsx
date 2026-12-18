import { useQuery } from "@tanstack/react-query";
import { act, fireEvent, screen } from "@testing-library/react";
import { useRef } from "react";

import { keys } from "@/api/keys";
import { renderWithProviders } from "@/test/render";
import { TaskRefresh } from "./task-refresh";

function setup(phone = true) {
  const list = vi.fn(async () => []);
  const task = vi.fn(async () => ({}));
  const projects = vi.fn(async () => []);
  function Page() {
    const main = useRef<HTMLElement>(null);
    useQuery({ queryKey: keys.home, queryFn: list });
    useQuery({ queryKey: keys.task("1"), queryFn: task });
    useQuery({ queryKey: keys.projects, queryFn: projects });
    return (
      <main ref={main}>
        <TaskRefresh main={main} phone={phone} />
      </main>
    );
  }
  return { ...renderWithProviders(<Page />), list, task, projects };
}

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

it("polls active task data every minute only when visible and outside Undo", async () => {
  vi.useFakeTimers();
  const { list, task, projects, gate, unmount } = setup(false);
  const tick = () =>
    act(async () => {
      await vi.advanceTimersByTimeAsync(60000);
    });
  const visibility = vi.spyOn(document, "visibilityState", "get");
  visibility.mockReturnValue("hidden");
  await tick();
  expect(list).toHaveBeenCalledTimes(1);
  visibility.mockReturnValue("visible");
  const release = gate.hold();
  await tick();
  expect(task).toHaveBeenCalledTimes(1);
  release();
  await tick();
  expect(list).toHaveBeenCalledTimes(2);
  expect(task).toHaveBeenCalledTimes(2);
  expect(projects).toHaveBeenCalledTimes(1);
  unmount();
  await tick();
  expect(list).toHaveBeenCalledTimes(2);
});

const finger = (clientX: number, clientY: number) => ({ touches: [{ clientX, clientY }] });
it("waits for release and Undo before refreshing the list", async () => {
  const { list, gate } = setup();
  await act(async () => {});
  const main = screen.getByRole("main");
  const release = gate.hold();
  fireEvent.touchStart(main, finger(100, 100));
  fireEvent.touchMove(main, finger(100, 125));
  expect(screen.getByText("Pull to refresh")).toBeVisible();
  fireEvent.touchMove(main, finger(100, 190));
  expect(screen.getByText("Release to refresh")).toBeVisible();
  fireEvent.touchEnd(main);
  expect(screen.getByText("Refreshing…")).toBeVisible();
  expect(list).toHaveBeenCalledTimes(1);
  await act(async () => {
    release();
  });
  expect(list).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole("status")).toBeNull();
});

it("leaves scrolling, horizontal swipes, cancelled and short pulls alone", async () => {
  const { list } = setup();
  const main = screen.getByRole("main");
  for (const [x, y] of [
    [100, 0],
    [200, 110],
    [100, 130],
  ]) {
    fireEvent.touchStart(main, finger(100, 100));
    fireEvent.touchMove(main, finger(x, y));
    fireEvent.touchEnd(main);
  }
  fireEvent.touchStart(main, finger(100, 100));
  fireEvent.touchMove(main, finger(100, 210));
  fireEvent.touchCancel(main);
  expect(screen.queryByRole("status")).toBeNull();
  expect(list).toHaveBeenCalledTimes(1);
});
