import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";

import { HOME_NAME } from "@/features/home/home-screen";
import { home, homeSection, task, user as makeUser } from "@/test/fixtures";
import { answers, ok } from "@/test/http";
import { renderApp } from "@/test/render";
import { server } from "@/test/server";

// Each screen names the page, as a browser's tab and its history show it,
// and as a screen reader says it on arrival: the screen, then "Gray".

const rent = task({ title: "Pay rent" });

function serve() {
  answers("get", "/api/v1/me", ok(makeUser()));
  answers("get", "/api/internal/home", ok(home([homeSection({ key: "today", tasks: [rent] })])));
  server.use(
    http.get(`/api/v1/tasks/${rent.id}`, () => HttpResponse.json(rent)),
    http.get(`/api/v1/tasks/${rent.id}/comments`, () => HttpResponse.json([])),
    http.get(`/api/v1/tasks/${rent.id}/events`, () => HttpResponse.json([])),
    http.get("/api/v1/projects", () => HttpResponse.json([])),
    http.get("/api/v1/projects/:id/labels", () => HttpResponse.json([])),
    http.get("/api/v1/tasks", () => HttpResponse.json([rent])),
  );
}

it("names the page by its screen: the home, a task, the search, then Gray", async () => {
  serve();
  const user = userEvent.setup();
  const view = renderApp("/");
  await screen.findByRole("link", { name: "Pay rent" });
  await waitFor(() => expect(document.title).toBe(`${HOME_NAME} · Gray`));

  await user.click(within(screen.getByRole("main")).getByRole("link", { name: "Pay rent" }));
  await screen.findByRole("complementary", { name: "Pay rent" });
  await waitFor(() => expect(document.title).toBe("Pay rent · Gray"));

  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("complementary")).toBeNull());
  await waitFor(() => expect(document.title).toBe(`${HOME_NAME} · Gray`));

  await act(() => view.router.navigate("/search?q=rent"));
  await screen.findByRole("heading", { name: "Search" });
  await waitFor(() => expect(document.title).toBe("Search · Gray"));
});
