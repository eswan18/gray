import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, Link, Outlet, RouterProvider, type RouteObject } from "react-router";

import { ScreenHeading, useBehindTask } from "@/features/shell/screen-heading";

// Every screen's level-one heading (phase 2 design 6.10): the page's name,
// and where focus lands when a link brings a person to the screen, so that
// a screen reader says where they arrived. Back and Forward move no focus,
// and a screen shown behind an open task neither names the page nor takes
// focus: the task does both.

function BehindProbe() {
  return <p>{useBehindTask() ? "behind a task" : "in front"}</p>;
}

// Each screen a component of its own, as the app's are: React shows a new
// screen afresh, and its heading with it.
function TodayScreen() {
  return (
    <>
      <ScreenHeading title="Today">
        <span>5</span>
      </ScreenHeading>
      <BehindProbe />
    </>
  );
}

function UpcomingScreen() {
  return <ScreenHeading title="Upcoming" />;
}

function OverviewScreen() {
  return <ScreenHeading title="Overview" hidden />;
}

function QuickAddScreen() {
  return (
    <>
      <ScreenHeading title="Overview" hidden />
      {/* As quick add takes focus when the n key brings a person to it. */}
      {/* eslint-disable-next-line jsx-a11y/no-autofocus -- the case under test */}
      <input aria-label="Add a task" autoFocus />
    </>
  );
}

const routes: RouteObject[] = [
  {
    element: (
      <>
        {/* Outside main, as the rail is: its links stay on the page. */}
        <nav aria-label="Go to">
          <Link to="/today">Go to Today</Link>
        </nav>
        <main aria-label="Tasks">
          <Outlet />
        </main>
      </>
    ),
    children: [
      {
        index: true,
        element: (
          <>
            <Link to="/today">Today</Link>
            <Link to="/task/t1">A task over Today</Link>
            <Link to="/quick">Quick add</Link>
            <Link to="/overview">Overview</Link>
          </>
        ),
      },
      { path: "today", element: <TodayScreen /> },
      // The same screen at a task's address: the list behind the task,
      // which stays mounted as the task opens and closes over it.
      { path: "task/:id", element: <TodayScreen /> },
      { path: "upcoming", element: <UpcomingScreen /> },
      { path: "overview", element: <OverviewScreen /> },
      { path: "quick", element: <QuickAddScreen /> },
    ],
  },
];

function open(url: string) {
  const router = createMemoryRouter(routes, { initialEntries: [url] });
  render(<RouterProvider router={router} />);
  return router;
}

const heading = (name: string) => screen.getByRole("heading", { level: 1, name });

it("is the screen's level-one heading, which focus can be given but Tab never reaches", () => {
  open("/today");
  const h1 = heading("Today");
  expect(h1.tagName).toBe("H1");
  expect(h1).toHaveAttribute("tabindex", "-1");
  expect(screen.getAllByRole("heading")).toHaveLength(1);
});

it("shows what it is given beside the heading, outside its name", () => {
  open("/today");
  const h1 = heading("Today");
  const count = screen.getByText("5");
  expect(h1).not.toContainElement(count);
  expect(h1.parentElement).toContainElement(count);
});

it("names the page while the screen is shown, and stops when it goes", async () => {
  const router = open("/today");
  expect(document.title).toBe("Today · Gray");
  await act(() => router.navigate("/upcoming"));
  expect(document.title).toBe("Upcoming · Gray");
  await act(() => router.navigate("/"));
  expect(document.title).toBe("Gray");
});

it("can be visually hidden, still the heading and the page's name", () => {
  open("/overview");
  const h1 = heading("Overview");
  expect(h1.style.clip).toBe("rect(0px, 0px, 0px, 0px)");
  expect(h1).toHaveAttribute("tabindex", "-1");
  expect(document.title).toBe("Overview · Gray");
});

describe("focus", () => {
  it("goes to the heading when a link brings a person to the screen", async () => {
    const user = userEvent.setup();
    open("/");
    await user.click(screen.getByRole("link", { name: "Today" }));
    expect(heading("Today")).toHaveFocus();
  });

  it("goes to the hidden heading too", async () => {
    const user = userEvent.setup();
    open("/");
    await user.click(screen.getByRole("link", { name: "Overview" }));
    expect(heading("Overview")).toHaveFocus();
  });

  it("leaves the link it came from outside the screen, as from the rail", async () => {
    const user = userEvent.setup();
    open("/");
    const link = screen.getByRole("link", { name: "Go to Today" });
    await user.click(link);
    expect(link).not.toHaveFocus();
    expect(heading("Today")).toHaveFocus();
  });

  it("goes nowhere on a first load", () => {
    open("/today");
    expect(document.body).toHaveFocus();
  });

  it("goes nowhere on Back or Forward", async () => {
    const router = open("/");
    await act(() => router.navigate("/today"));
    expect(heading("Today")).toHaveFocus();
    await act(() => router.navigate("/upcoming"));
    expect(heading("Upcoming")).toHaveFocus();
    await act(() => router.navigate(-1));
    expect(heading("Today")).not.toHaveFocus();
    await act(() => router.navigate(1));
    expect(heading("Upcoming")).not.toHaveFocus();
  });

  it("stays where the screen put it as it arrived, as quick add takes it for the n key", async () => {
    const user = userEvent.setup();
    open("/");
    await user.click(screen.getByRole("link", { name: "Quick add" }));
    expect(screen.getByRole("textbox", { name: "Add a task" })).toHaveFocus();
  });
});

describe("behind an open task", () => {
  it("knows it is behind the task", async () => {
    const router = open("/today");
    expect(screen.getByText("in front")).toBeInTheDocument();
    await act(() => router.navigate("/task/t1"));
    expect(screen.getByText("behind a task")).toBeInTheDocument();
  });

  it("takes no focus when a link opens the task over the screen", async () => {
    const user = userEvent.setup();
    open("/");
    await user.click(screen.getByRole("link", { name: "A task over Today" }));
    expect(screen.getByText("behind a task")).toBeInTheDocument();
    expect(heading("Today")).not.toHaveFocus();
  });

  it("names no page while the task is open, and names it again once the task closes", async () => {
    const router = open("/today");
    expect(document.title).toBe("Today · Gray");
    await act(() => router.navigate("/task/t1"));
    // The task names the page; here nothing else does.
    expect(document.title).toBe("Gray");
    await act(() => router.navigate(-1));
    expect(screen.getByText("in front")).toBeInTheDocument();
    expect(document.title).toBe("Today · Gray");
    // Closing a task moves no focus here: focus goes back to its row.
    expect(heading("Today")).not.toHaveFocus();
  });
});
