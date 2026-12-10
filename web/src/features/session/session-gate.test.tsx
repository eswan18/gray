import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { useState } from "react";
import { useLocation } from "react-router";

import { keys } from "@/api/keys";
import { api } from "@/api/routes";
import { reachability, signalSignedOut } from "@/api/session";
import { SessionGate } from "@/features/session/session-gate";
import { browser } from "@/lib/browser";
import { forgetDraftsOwner, readDraft, writeDraft } from "@/lib/drafts";
import { signInUrl } from "@/lib/sign-in";
import { runAxe } from "@/test/axe";
import { home, user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, noAnswer, ok, page, until } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderApp, renderWithProviders, type Layout } from "@/test/render";
import { server } from "@/test/server";

afterEach(() => reachability.report(true));

/** The signed-in app, as far as the gate knows: something that shows. */
function App() {
  return <p>The tasks</p>;
}

/** The router's address, shown beside the gate. */
function Where() {
  const l = useLocation();
  return <p data-testid="where">{l.pathname + l.search + l.hash}</p>;
}

function gate(url = "/", layout?: Layout) {
  const assign = vi.spyOn(browser, "assign").mockImplementation(() => {});
  const view = renderWithProviders(
    <>
      <SessionGate>
        <App />
      </SessionGate>
      <Where />
    </>,
    { url, layout },
  );
  return { assign, ...view };
}

const signIn = () => screen.getByRole("button", { name: "Sign in" });
const where = () => screen.getByTestId("where").textContent;

describe("signed out", () => {
  it("shows the sign-in screen for a 401, and goes to sign-in only when asked", async () => {
    vi.spyOn(Intl.DateTimeFormat.prototype, "resolvedOptions").mockReturnValue({
      ...new Intl.DateTimeFormat().resolvedOptions(),
      timeZone: "Europe/London",
    });
    const user = userEvent.setup();
    answers("get", "/api/v1/me", gray(401, "UNAUTHORIZED", "Sign in to continue"));
    const { assign } = gate("/task/abc?x=1");

    expect(
      await screen.findByRole("heading", { level: 1, name: "Sign in to see your tasks." }),
    ).toBeInTheDocument();
    expect(screen.queryByText("The tasks")).toBeNull();
    expect(assign).not.toHaveBeenCalled();

    await user.click(signIn());
    expect(assign).toHaveBeenCalledTimes(1);
    expect(assign).toHaveBeenCalledWith(
      signInUrl({ pathname: "/task/abc", search: "?x=1" }, "Europe/London"),
    );
    expect(assign.mock.calls[0][0]).toBe(
      "/oauth/login?returnUrl=%2Ftask%2Fabc%3Fx%3D1&tz=Europe%2FLondon",
    );
  });

  it("swaps to sign-in when any later request finds the session ended", async () => {
    answers("get", "/api/v1/me", ok(makeUser()));
    answers("get", "/api/v1/projects", gray(401, "UNAUTHORIZED", "Sign in to continue"));
    gate();
    expect(await screen.findByText("The tasks")).toBeInTheDocument();

    await act(async () => {
      await api.projects().catch(() => {});
    });
    expect(signIn()).toBeInTheDocument();
    expect(screen.queryByText("The tasks")).toBeNull();
  });

  it("keeps the text being typed across the trip to sign in and back", async () => {
    const user = userEvent.setup();
    function DraftField() {
      const [text, setText] = useState(() => readDraft("quick-add"));
      return (
        <input
          aria-label="Add a task"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            writeDraft("quick-add", e.target.value);
          }}
        />
      );
    }
    answers("get", "/api/v1/me", ok(makeUser()));
    const first = renderWithProviders(
      <SessionGate>
        <DraftField />
      </SessionGate>,
    );
    await user.type(await screen.findByRole("textbox", { name: "Add a task" }), "half typed");

    act(() => signalSignedOut());
    expect(signIn()).toBeInTheDocument();
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(readDraft("quick-add")).toBe("half typed");

    // Signed in again: a fresh page, and the field holds the draft.
    first.unmount();
    renderWithProviders(
      <SessionGate>
        <DraftField />
      </SessionGate>,
    );
    expect(await screen.findByRole("textbox", { name: "Add a task" })).toHaveValue("half typed");
  });

  describe("drafts belong to the account that typed them (the review's scenario F)", () => {
    const alice = makeUser({ id: "0f000000-0000-4000-8000-0000000000aa", username: "alice" });
    const bob = makeUser({ id: "0f000000-0000-4000-8000-0000000000bb", username: "bob" });

    /** The app as alice, a draft typed into quick add, her session ending (401), and a fresh page (sign-in's round trip). */
    async function aliceTypesAndIsSignedOut() {
      const user = userEvent.setup();
      answers("get", "/api/v1/me", ok(alice));
      answers("get", "/api/internal/home", ok(home([])));
      const first = renderApp("/");
      const field = await screen.findByRole("textbox", { name: "Add a task" });
      await user.type(field, "Alice's private note");
      act(() => signalSignedOut());
      expect(signIn()).toBeInTheDocument();
      first.unmount();
      // A fresh page: the app's modules start again, the tab's storage stays.
      forgetDraftsOwner();
    }

    it("are offered to the same account when it signs in again", async () => {
      await aliceTypesAndIsSignedOut();
      answers("get", "/api/v1/me", ok(alice));
      renderApp("/");
      expect(await screen.findByRole("textbox", { name: "Add a task" })).toHaveValue(
        "Alice's private note",
      );
    });

    it("are never offered to another account signing in in the same tab, and are dropped", async () => {
      await aliceTypesAndIsSignedOut();
      answers("get", "/api/v1/me", ok(bob));
      renderApp("/");
      expect(await screen.findByRole("textbox", { name: "Add a task" })).toHaveValue("");
      expect(Object.keys(window.sessionStorage).filter((k) => k.startsWith("gray:draft:"))).toEqual(
        [],
      );
    });
  });
});

describe("not allowed", () => {
  it("asks for access for a 403 from /me, once, with a note, and never starts a sign-in", async () => {
    const user = userEvent.setup();
    answers(
      "get",
      "/api/v1/me",
      gray(403, "UNAUTHORIZED", "This account has not been invited to Gray yet"),
    );
    answers("get", "/api/internal/access/mine", ok({ standing: "none" }));
    const asked = answers("post", "/api/internal/access/mine", ok({ standing: "pending" }));
    const { assign } = gate();

    expect(await screen.findByRole("heading", { level: 1, name: "Ask to use Gray" })).toBeVisible();
    expect(screen.queryByText("The tasks")).toBeNull();
    expect(screen.queryByRole("button", { name: /sign in/i })).toBeNull();
    await user.type(
      screen.getByRole("textbox", { name: "A note for the owner (optional)" }),
      "It's Sam, from the gym.",
    );
    await user.click(screen.getByRole("button", { name: "Request access" }));

    expect(
      await screen.findByRole("heading", { level: 1, name: "Your request is waiting" }),
    ).toBeVisible();
    expect(asked).toHaveLength(1);
    expect(JSON.parse(asked[0].body)).toEqual({ note: "It's Sam, from the gym." });
    expect(asked[0].headers.get("Content-Type")).toBe("application/json");
    for (const [url] of assign.mock.calls) expect(String(url)).not.toContain("/oauth/");
  });

  it("says why a request was not sent, and keeps the note", async () => {
    const user = userEvent.setup();
    answers("get", "/api/v1/me", gray(403, "UNAUTHORIZED", "Not invited"));
    answers("get", "/api/internal/access/mine", ok({ standing: "none" }));
    answers(
      "post",
      "/api/internal/access/mine",
      gray(400, "VALIDATION_ERROR", "The request is not valid.", {
        fields: { note: ["must not contain control characters"] },
      }),
    );
    gate();
    const field = await screen.findByRole("textbox", { name: "A note for the owner (optional)" });
    await user.type(field, "Hello");
    await user.click(screen.getByRole("button", { name: "Request access" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The note must not contain control characters.",
    );
    expect(field).toHaveValue("Hello");
  });

  it("checks again while a request waits, and opens Gray once the account is let in", async () => {
    const user = userEvent.setup();
    answers(
      "get",
      "/api/v1/me",
      gray(403, "UNAUTHORIZED", "Not invited"),
      gray(403, "UNAUTHORIZED", "Not invited"),
      ok(makeUser()),
    );
    answers(
      "get",
      "/api/internal/access/mine",
      ok({ standing: "pending" }),
      ok({ standing: "granted" }),
    );
    gate();
    await user.click(await screen.findByRole("button", { name: "Check again" }));
    expect(await screen.findByRole("heading", { level: 1, name: "You're in" })).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Open Gray" }));
    expect(await screen.findByText("The tasks")).toBeInTheDocument();
  });

  it("tells a declined account it is not invited, and offers Sign out, which clears the tab's drafts", async () => {
    const user = userEvent.setup();
    answers("get", "/api/v1/me", gray(403, "UNAUTHORIZED", "Removed from the list"));
    answers("get", "/api/internal/access/mine", ok({ standing: "declined" }));
    const logouts = answers("post", "/api/v1/logout", () => new Response(null, { status: 204 }));
    writeDraft("quick-add", "half typed");
    const { assign } = gate();
    expect(
      await screen.findByRole("heading", { level: 1, name: "This account isn't invited" }),
    ).toBeVisible();
    expect(screen.queryByRole("button", { name: "Request access" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/"));
    expect(logouts).toHaveLength(1);
    expect(logouts[0].headers.get("Content-Type")).toBe("application/json");
    expect(Object.keys(window.sessionStorage).filter((k) => k.startsWith("gray:draft:"))).toEqual(
      [],
    );
  });

  it("leaves the app showing when a later request is refused with 403", async () => {
    answers("get", "/api/v1/me", ok(makeUser()));
    answers("get", "/api/v1/projects", gray(403, "UNAUTHORIZED", "Not allowed"));
    const { assign } = gate();
    expect(await screen.findByText("The tasks")).toBeInTheDocument();
    await act(async () => {
      await api.projects().catch(() => {});
    });
    expect(screen.getByText("The tasks")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sign in" })).toBeNull();
    expect(assign).not.toHaveBeenCalled();
  });
});

describe("a refused sign-in", () => {
  it("asks for access once an account without it is signed in, and takes the error out of the address", async () => {
    answers("get", "/api/v1/me", gray(403, "UNAUTHORIZED", "Not invited"));
    answers("get", "/api/internal/access/mine", ok({ standing: "none" }));
    gate("/?error=not_invited");
    expect(await screen.findByRole("heading", { level: 1, name: "Ask to use Gray" })).toBeVisible();
    await waitFor(() => expect(where()).toBe("/"));
    expect(screen.getByRole("button", { name: "Request access" })).toBeVisible();
  });

  it("shows the not-invited page without a session, and takes the error out of the address", async () => {
    const user = userEvent.setup();
    answers("get", "/api/v1/me", gray(401, "UNAUTHORIZED", "Sign in to continue"));
    answers("get", "/api/internal/access/mine", gray(401, "UNAUTHORIZED", "Sign in to continue"));
    const { assign } = gate("/?error=not_invited");

    expect(
      await screen.findByRole("heading", { level: 1, name: "This account isn't invited" }),
    ).toBeVisible();
    expect(
      screen.getByText(
        "Gray is invite-only, and the account you signed in with isn't on the list.",
      ),
    ).toBeVisible();
    await waitFor(() => expect(where()).toBe("/"));
    // Still the refusal, though the address no longer says it.
    expect(screen.getByRole("heading", { name: "This account isn't invited" })).toBeVisible();

    await user.click(screen.getByRole("button", { name: "Sign in with another account" }));
    expect(assign).toHaveBeenCalledTimes(1);
    expect(new URL(assign.mock.calls[0][0], "http://x").searchParams.get("returnUrl")).toBe("/");
  });

  it("shows the sign-in-failed page, whatever /me says", async () => {
    const user = userEvent.setup();
    answers("get", "/api/v1/me", ok(makeUser()));
    const { assign, queryClient } = gate("/?error=sign_in_failed&x=1");

    expect(screen.getByRole("heading", { level: 1, name: "Signing in didn't work" })).toBeVisible();
    await waitFor(() => expect(where()).toBe("/?x=1"));
    // /me answered, and the page is still the refusal.
    await waitFor(() => expect(queryClient.getQueryState(keys.me)?.status).toBe("success"));
    expect(screen.queryByText("The tasks")).toBeNull();

    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(new URL(assign.mock.calls[0][0], "http://x").searchParams.get("returnUrl")).toBe(
      "/?x=1",
    );
  });

  it.each(["/?error=bogus", "/task/abc?error=not_invited"])(
    "ignores %s, which is not a sign-in's refusal",
    async (url) => {
      answers("get", "/api/v1/me", ok(makeUser()));
      gate(url);
      expect(await screen.findByText("The tasks")).toBeInTheDocument();
      expect(where()).toBe(url);
    },
  );
});

describe("while /me is asked", () => {
  it("shows the frame with an empty, busy main, and nothing of the app", async () => {
    const answer = deferred();
    server.use(
      http.get("/api/v1/me", async () => {
        await answer.promise;
        return HttpResponse.json(makeUser());
      }),
    );
    gate();
    expect(screen.getByRole("main")).toHaveAttribute("aria-busy", "true");
    expect(screen.getByRole("banner")).toHaveTextContent("Gray");
    expect(screen.queryByText("The tasks")).toBeNull();
    answer.resolve();
    expect(await screen.findByText("The tasks")).toBeInTheDocument();
  });
});

describe("a problem", () => {
  it("says Gray can't be reached when /me gets no answer, and tries again when asked", async () => {
    vi.useFakeTimers();
    const seen = answers("get", "/api/v1/me", noAnswer, noAnswer, ok(makeUser()));
    gate();
    await act(async () => {
      await until(() => screen.queryByRole("button", { name: "Try again" }) !== null);
    });
    expect(
      screen.getByRole("heading", { level: 1, name: "Gray can't be reached right now." }),
    ).toBeVisible();
    expect(seen).toHaveLength(2);

    vi.useRealTimers();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("The tasks")).toBeInTheDocument();
    expect(seen).toHaveLength(3);
  });

  it("says something went wrong on Gray's side for a 500, never its words", async () => {
    answers("get", "/api/v1/me", gray(500, "DATABASE_ERROR", "pq: relation does not exist"));
    gate();
    expect(
      await screen.findByRole("heading", {
        level: 1,
        name: "Something went wrong on Gray's side.",
      }),
    ).toBeVisible();
    expect(screen.queryByText(/relation/)).toBeNull();
    expect(screen.getByRole("button", { name: "Try again" })).toBeVisible();
  });

  it("never shows the body of an answer that is not Gray's", async () => {
    answers("get", "/api/v1/me", page(418, "<h1>I'm a proxy</h1><script>x()</script>"));
    gate();
    expect(await screen.findByRole("button", { name: "Try again" })).toBeVisible();
    expect(screen.queryByText(/proxy/)).toBeNull();
    expect(document.querySelector("main script, main h1 h1")).toBeNull();
  });
});

describe("accessibility", () => {
  const states = {
    "the sign-in screen": () => {
      answers("get", "/api/v1/me", gray(401, "UNAUTHORIZED", "Sign in"));
      return { url: "/", ready: () => screen.findByRole("button", { name: "Sign in" }) };
    },
    "the not-invited page": () => {
      answers("get", "/api/v1/me", gray(401, "UNAUTHORIZED", "Sign in"));
      answers("get", "/api/internal/access/mine", gray(401, "UNAUTHORIZED", "Sign in"));
      return {
        url: "/?error=not_invited",
        ready: () => screen.findByRole("button", { name: "Sign in with another account" }),
      };
    },
    "the sign-in-failed page": () => {
      answers("get", "/api/v1/me", gray(401, "UNAUTHORIZED", "Sign in"));
      return {
        url: "/?error=sign_in_failed",
        ready: () => screen.findByRole("button", { name: "Try again" }),
      };
    },
    "asking for access": () => {
      answers("get", "/api/v1/me", gray(403, "UNAUTHORIZED", "Not invited"));
      answers("get", "/api/internal/access/mine", ok({ standing: "none" }));
      return { url: "/", ready: () => screen.findByRole("button", { name: "Request access" }) };
    },
    "a request waiting": () => {
      answers("get", "/api/v1/me", gray(403, "UNAUTHORIZED", "Not invited"));
      answers("get", "/api/internal/access/mine", ok({ standing: "pending" }));
      return { url: "/", ready: () => screen.findByRole("button", { name: "Check again" }) };
    },
    "a declined account": () => {
      answers("get", "/api/v1/me", gray(403, "UNAUTHORIZED", "Not invited"));
      answers("get", "/api/internal/access/mine", ok({ standing: "declined" }));
      return {
        url: "/",
        ready: () => screen.findByRole("heading", { name: "This account isn't invited" }),
      };
    },
    "a server error": () => {
      answers("get", "/api/v1/me", gray(500, "UNKNOWN_ERROR", "x"));
      return { url: "/", ready: () => screen.findByRole("button", { name: "Try again" }) };
    },
    loading: () => {
      server.use(http.get("/api/v1/me", () => new Promise<never>(() => {})));
      return { url: "/", ready: async () => screen.getByRole("main") };
    },
  };

  for (const [name, arrange] of Object.entries(states)) {
    for (const theme of ["light", "dark"] as const) {
      for (const layout of ["desktop", "phone"] as const) {
        it(`${name} has no violations axe can find (${theme}, ${layout})`, async () => {
          setMedia({ dark: theme === "dark" });
          const { url, ready } = arrange();
          vi.spyOn(browser, "assign").mockImplementation(() => {});
          const { container } = renderWithProviders(
            <SessionGate>
              <App />
            </SessionGate>,
            { url, layout },
          );
          await ready();
          expect(document.documentElement).toHaveAttribute("data-theme", theme);
          const results = await runAxe(container, {
            rules: { "color-contrast": { enabled: false } },
          });
          expect(results.violations).toEqual([]);
          for (const button of screen.queryAllByRole("button")) {
            expect(button).toHaveClass("min-h-11");
          }
        });
      }
    }
  }
});
