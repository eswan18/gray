import { useQuery } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { useLocation } from "react-router";

import { keys } from "@/api/keys";
import type { User } from "@/api/types.gen";
import { AccountMenu, initialOf } from "@/features/account/account-menu";
import { welcomeOf } from "@/features/welcome/welcome-state";
import { browser } from "@/lib/browser";
import { writeDraft } from "@/lib/drafts";
import { SNAPSHOT_KEY, SNAPSHOT_OFF_KEY, snapshotsOn } from "@/lib/snapshot";
import { runAxe } from "@/test/axe";
import { user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, noAnswer, noContent } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";
import { publicConfig, server } from "@/test/server";
import { THEME_KEY } from "@/theme/theme";
import { Toaster } from "@/ui/toast";

const EMAIL = "owner@example.com";

/** A cached query, to see that signing out forgets it. */
function Cached() {
  useQuery({ queryKey: keys.projects, queryFn: async () => [], staleTime: Infinity });
  return null;
}

/** Where the router is. */
function Where() {
  return <span data-testid="where">{useLocation().pathname}</span>;
}

function setup(
  me: User = makeUser({ username: EMAIL, display_name: "Ethan" }),
  layout: Layout = "desktop",
  url = "/",
) {
  const user = userEvent.setup();
  const assign = vi.spyOn(browser, "assign").mockImplementation(() => {});
  const view = renderWithProviders(
    <>
      {/* Where the shell puts it. */}
      <header>
        <AccountMenu me={me} layout={layout} />
      </header>
      <main>
        <Cached />
        <Where />
      </main>
      <Toaster />
    </>,
    { layout, url },
  );
  return { user, assign, ...view };
}

const account = () => screen.getByRole("button", { name: "Account" });
const menu = () => screen.getByRole("menu");
const item = (name: string | RegExp) => within(menu()).getByRole("menuitem", { name });
const radio = (name: string) => within(menu()).getByRole("menuitemradio", { name });

describe("the button", () => {
  it("is named Account and shows the initial of the name", () => {
    setup();
    expect(account()).toHaveAccessibleName("Account");
    expect(account()).toHaveTextContent(/^E$/);
    expect(account()).toHaveAttribute("aria-haspopup", "menu");
  });

  it.each([
    [{ display_name: "ethan", username: "x@example.com" }, "E"],
    [{ display_name: null, username: "owner@example.com" }, "O"],
    [{ display_name: "  ", username: "zed" }, "Z"],
    [{ display_name: null, username: "" }, "?"],
    [{ display_name: "émile", username: "" }, "É"],
    [{ display_name: "😀 smile", username: "" }, "😀"],
  ])("the initial of %j is %s", (who, want) => {
    expect(initialOf(who)).toBe(want);
  });

  it("puts the username nowhere while the menu is closed", () => {
    setup();
    expect(document.body.innerHTML).not.toContain(EMAIL);
  });
});

describe("the menu", () => {
  it("says who is signed in, the time zone, the theme, the introduction and Sign out", async () => {
    const { user } = setup(
      makeUser({ username: EMAIL, display_name: "Ethan", timezone: "Europe/London" }),
    );
    await user.click(account());
    expect(menu()).toHaveTextContent("Signed in as");
    expect(within(menu()).getByText("Ethan")).toBeVisible();
    expect(within(menu()).getByText(EMAIL)).toBeVisible();
    expect(item("Time zone: Europe/London…")).toBeVisible();
    const theme = within(menu()).getByRole("group", { name: "Theme" });
    expect(
      within(theme)
        .getAllByRole("menuitemradio")
        .map((r) => r.textContent),
    ).toEqual(["System", "Light", "Dark"]);
    expect(radio("System")).toHaveAttribute("aria-checked", "true");
    expect(item("Show the introduction")).toBeVisible();
    expect(item("Sign out")).toBeVisible();
  });

  it("names the account by its username when it has no display name", async () => {
    const { user } = setup(makeUser({ username: "owner", display_name: null }));
    await user.click(account());
    expect(within(menu()).getByText("owner")).toBeVisible();
    expect(within(menu()).getAllByText("owner")).toHaveLength(1);
  });

  it("renders a name as text, never as HTML", async () => {
    const { user } = setup(makeUser({ username: "<b>x</b>", display_name: "<img src=x>" }));
    await user.click(account());
    expect(within(menu()).getByText("<img src=x>")).toBeVisible();
    expect(document.querySelector("img, b")).toBeNull();
  });

  it("is opened, walked and closed with the keyboard, focus going back to the button", async () => {
    const { user } = setup();
    await user.tab();
    expect(account()).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(menu()).toBeVisible();
    await waitFor(() => expect(item(/^Time zone/)).toHaveFocus());
    await user.keyboard("{ArrowDown}");
    expect(radio("System")).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).toBeNull();
    expect(account()).toHaveFocus();
  });
});

describe("the introduction", () => {
  it("is shown on the Overview, going there from another screen, its heading to take focus, not the button", async () => {
    const { user, queryClient } = setup(undefined, "desktop", "/today");
    expect(welcomeOf(queryClient).get()).toEqual({ hidden: false, asked: false, focus: false });
    await user.click(account());
    await user.click(item("Show the introduction"));
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent(/^\/$/));
    expect(welcomeOf(queryClient).get()).toEqual({ hidden: false, asked: true, focus: true });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(account()).not.toHaveFocus();
  });

  it("is shown where it is, on the Overview, from the keyboard", async () => {
    const { user, queryClient } = setup(undefined, "phone");
    await user.tab();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(item(/^Time zone/)).toHaveFocus());
    // Past the theme's three choices and keeping the tasks on this device.
    await user.keyboard("{ArrowDown}{ArrowDown}{ArrowDown}{ArrowDown}{ArrowDown}");
    expect(item("Show the introduction")).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(welcomeOf(queryClient).get().asked).toBe(true);
    expect(screen.getByTestId("where")).toHaveTextContent(/^\/$/);
  });
});

describe("the theme", () => {
  it("applies and keeps the choice", async () => {
    const { user } = setup();
    await user.click(account());
    await user.click(radio("Dark"));
    expect(document.documentElement).toHaveAttribute("data-theme", "dark");
    expect(window.localStorage.getItem(THEME_KEY)).toBe("dark");
    await user.click(account());
    expect(radio("Dark")).toHaveAttribute("aria-checked", "true");
    await user.click(radio("System"));
    expect(document.documentElement).toHaveAttribute("data-theme", "light");
    expect(window.localStorage.getItem(THEME_KEY)).toBe("system");
  });
});

describe("the time zone", () => {
  it("opens the dialog, and focus goes back to the button when it closes", async () => {
    const { user } = setup();
    await user.click(account());
    await user.click(item(/^Time zone/));
    const dialog = await screen.findByRole("dialog", { name: "Time zone" });
    expect(screen.queryByRole("menu")).toBeNull();
    await waitFor(() => expect(within(dialog).getByRole("combobox")).toHaveFocus());
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(account()).toHaveFocus());
    expect(document.body).not.toHaveStyle({ pointerEvents: "none" });
  });
});

describe("reporting a problem", () => {
  /** The server's config says reports are on, or off. */
  function reports(on: boolean) {
    server.use(http.get("/api/v1/config", () => HttpResponse.json(publicConfig(on))));
  }

  it("is not offered while the server passes no reports on", async () => {
    reports(false);
    const { user, queryClient } = setup();
    await waitFor(() => expect(queryClient.getQueryData(keys.config)).toBeDefined());
    await user.click(account());
    expect(within(menu()).queryByRole("menuitem", { name: /Report/ })).toBeNull();
  });

  it.each<Layout>(["desktop", "phone"])(
    "is offered above Sign out on %s, and opens the dialog once the menu has closed",
    async (layout) => {
      reports(true);
      const { user } = setup(undefined, layout);
      await user.click(account());
      const report = await within(menu()).findByRole("menuitem", { name: "Report a problem…" });
      const items = within(menu()).getAllByRole("menuitem");
      expect(items.slice(-2).map((i) => i.textContent)).toEqual(["Report a problem…", "Sign out"]);
      // In a group of its own, between separators.
      expect(report.previousElementSibling).toHaveAttribute("role", "separator");
      expect(report.nextElementSibling).toHaveAttribute("role", "separator");
      if (layout === "phone") expect(report).toHaveClass("min-h-11");

      await user.click(report);
      const dialog = await screen.findByRole("dialog", { name: "Report a problem" });
      expect(screen.queryByRole("menu")).toBeNull();
      await waitFor(() => expect(dialog).toContainElement(document.activeElement as HTMLElement));
      expect(within(dialog).getByRole("radio", { name: "Bug" })).toBeChecked();
      await user.keyboard("{Escape}");
      expect(screen.queryByRole("dialog")).toBeNull();
      await waitFor(() => expect(account()).toHaveFocus());
      expect(document.body).not.toHaveStyle({ pointerEvents: "none" });
    },
  );
});

describe("access", () => {
  it("is offered to an owner, and goes to the Access page", async () => {
    const { user } = setup(makeUser({ owner: true }));
    await user.click(account());
    await user.click(item("Access"));
    expect(screen.getByTestId("where")).toHaveTextContent("/access");
  });

  it("is not offered to anyone else", async () => {
    const { user } = setup(makeUser({ owner: false }));
    await user.click(account());
    expect(within(menu()).queryByRole("menuitem", { name: "Access" })).toBeNull();
  });
});

describe("signing out", () => {
  it("posts JSON with no body, then forgets the drafts and the cache, and goes to /", async () => {
    const answer = deferred();
    const posts = answers("post", "/api/v1/logout", async () => {
      await answer.promise;
      return noContent();
    });
    writeDraft("quick-add", "half typed");
    writeDraft("comment:abc", "a comment");
    window.sessionStorage.setItem("gray:stale-bundle-reload", "1");
    const { user, assign, queryClient } = setup();
    await waitFor(() => expect(queryClient.getQueryData(keys.projects)).toEqual([]));

    await user.click(account());
    await user.click(item("Sign out"));
    await waitFor(() => expect(posts).toHaveLength(1));
    expect(posts[0].method).toBe("POST");
    expect(posts[0].headers.get("Content-Type")).toBe("application/json");
    expect(posts[0].body).toBe("");
    // Nothing is forgotten until the server has answered.
    expect(assign).not.toHaveBeenCalled();
    expect(window.sessionStorage.getItem("gray:draft:quick-add")).not.toBeNull();

    answer.resolve();
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/"));
    expect(Object.keys(window.sessionStorage).filter((k) => k.startsWith("gray:draft:"))).toEqual(
      [],
    );
    expect(window.sessionStorage.getItem("gray:stale-bundle-reload")).toBe("1");
    expect(queryClient.getQueryCache().getAll()).toEqual([]);
  });

  it("stays, keeping the drafts, and says so when Gray does not confirm it", async () => {
    answers("post", "/api/v1/logout", noAnswer);
    writeDraft("quick-add", "half typed");
    const { user, assign } = setup();
    await user.click(account());
    await user.click(item("Sign out"));
    const notifications = screen.getByRole("region", { name: /^Notifications/ });
    expect(
      await within(notifications).findByText(
        "Gray didn't confirm it; you may or may not have been signed out.",
      ),
    ).toBeInTheDocument();
    expect(assign).not.toHaveBeenCalled();
    expect(window.sessionStorage.getItem("gray:draft:quick-add")).not.toBeNull();
  });

  it("goes to / when the session had already ended", async () => {
    answers("post", "/api/v1/logout", gray(401, "UNAUTHORIZED", "Sign in to continue"));
    const { user, assign } = setup();
    await user.click(account());
    await user.click(item("Sign out"));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/"));
  });
});

it("gives a phone 44 px targets", async () => {
  const { user } = setup(undefined, "phone");
  expect(account()).toHaveClass("size-11");
  await user.click(account());
  for (const el of [
    ...within(menu()).getAllByRole("menuitem"),
    ...within(menu()).getAllByRole("menuitemradio"),
  ]) {
    expect(el).toHaveClass("min-h-11");
  }
});

for (const theme of ["light", "dark"] as const) {
  for (const layout of ["desktop", "phone"] as const) {
    it(`has no violations axe can find, closed and open (${theme}, ${layout})`, async () => {
      setMedia({ dark: theme === "dark" });
      const { user } = setup(undefined, layout);
      const options = { rules: { "color-contrast": { enabled: false } } };
      expect((await runAxe(document.body, options)).violations).toEqual([]);
      await user.click(account());
      expect(menu()).toBeVisible();
      expect(document.documentElement).toHaveAttribute("data-theme", theme);
      expect((await runAxe(document.body, options)).violations).toEqual([]);
    });
  }
}

describe("keeping the tasks on this device", () => {
  const NAME = "Keep my tasks on this device for faster opening";
  const keep = () => within(menu()).getByRole("menuitemcheckbox", { name: NAME });

  it("is on by default, and turning it off removes what is kept and stays off", async () => {
    window.localStorage.setItem(SNAPSHOT_KEY, "{}");
    const { user } = setup();
    await user.click(account());
    expect(keep()).toHaveAttribute("aria-checked", "true");
    await user.click(keep());
    // The menu stays open, showing the switch's new state.
    expect(keep()).toHaveAttribute("aria-checked", "false");
    expect(window.localStorage.getItem(SNAPSHOT_KEY)).toBeNull();
    expect(window.localStorage.getItem(SNAPSHOT_OFF_KEY)).toBe("off");
    expect(snapshotsOn()).toBe(false);
    await user.click(keep());
    expect(keep()).toHaveAttribute("aria-checked", "true");
    expect(window.localStorage.getItem(SNAPSHOT_OFF_KEY)).toBeNull();
  });

  it("is read from this device", async () => {
    window.localStorage.setItem(SNAPSHOT_OFF_KEY, "off");
    const { user } = setup();
    await user.click(account());
    expect(keep()).toHaveAttribute("aria-checked", "false");
  });
});
