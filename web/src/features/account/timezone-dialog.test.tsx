import { useQuery } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useRef, useState } from "react";

import { send } from "@/api/client";
import { keys } from "@/api/keys";
import type { User } from "@/api/types.gen";
import { TimezoneDialog, ZONE_WARNING } from "@/features/account/timezone-dialog";
import { runAxe } from "@/test/axe";
import { user as makeUser } from "@/test/fixtures";
import { answers, deferred, gray, ok, timeout, until, type Reply } from "@/test/http";
import { setMedia } from "@/test/media";
import { renderWithProviders, type Layout } from "@/test/render";
import { Toaster } from "@/ui/toast";

function deviceZone(zone: string) {
  vi.spyOn(Intl.DateTimeFormat.prototype, "resolvedOptions").mockReturnValue({
    ...new Intl.DateTimeFormat().resolvedOptions(),
    timeZone: zone,
  });
}

/** The home's query, as the home screen will hold it, so a refetch can be seen. */
function Home() {
  useQuery({
    queryKey: keys.home,
    queryFn: ({ signal }) =>
      send<unknown>({ method: "GET", path: "/api/internal/home", kind: "read", signal }),
  });
  return null;
}

function Harness({ me, layout = "desktop" }: { me: User; layout?: Layout }) {
  const [open, setOpen] = useState(true);
  const opener = useRef<HTMLButtonElement>(null);
  return (
    <>
      <button ref={opener} type="button" onClick={() => setOpen(true)}>
        Change zone
      </button>
      <Home />
      <TimezoneDialog
        me={me}
        open={open}
        onOpenChange={setOpen}
        layout={layout}
        returnFocusTo={opener}
      />
      <Toaster />
    </>
  );
}

function setup(me = makeUser({ timezone: "Europe/London" }), layout: Layout = "desktop") {
  const home = answers("get", "/api/internal/home", ok({ sections: [] }));
  const user = userEvent.setup();
  const view = renderWithProviders(<Harness me={me} layout={layout} />, { layout });
  return { user, home, ...view };
}

const dialog = () => screen.getByRole("dialog", { name: "Time zone" });
const select = () => within(dialog()).getByRole("combobox", { name: "Time zone" });
const save = () => within(dialog()).getByRole("button", { name: /^(Save|Saving…)$/ });
const options = () =>
  within(select())
    .getAllByRole("option")
    .map((o) => (o as HTMLOptionElement).value);

beforeEach(() => deviceZone("Europe/London"));

describe("the choice", () => {
  it("lists UTC and Area/Location names, and no legacy ones, with the account's chosen", () => {
    setup();
    expect(options()).toContain("UTC");
    expect(options()).toContain("Europe/London");
    expect(options()).toContain("Asia/Tokyo");
    expect(options()).not.toContain("EST");
    expect(options()).not.toContain("GB");
    expect(select()).toHaveValue("Europe/London");
  });

  it("warns that dates will be read in the new zone", () => {
    setup();
    expect(ZONE_WARNING).toBe(
      "Dates, “today” and what is overdue will be read in the new time zone.",
    );
    expect(dialog()).toHaveAccessibleDescription(ZONE_WARNING);
  });

  it("offers the device's zone when it is not the account's", async () => {
    deviceZone("Asia/Tokyo");
    const { user } = setup();
    await user.click(
      within(dialog()).getByRole("button", { name: "Use this device's zone (Asia/Tokyo)" }),
    );
    expect(select()).toHaveValue("Asia/Tokyo");
    expect(within(dialog()).queryByRole("button", { name: /this device's zone/ })).toBeNull();
  });

  it.each(["Europe/London", "EST", ""])("does not offer a device zone of %j", (zone) => {
    deviceZone(zone);
    setup();
    expect(within(dialog()).queryByRole("button", { name: /this device's zone/ })).toBeNull();
  });

  it("starts on the select, and goes back to what opened it when closed", async () => {
    const { user } = setup();
    expect(select()).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("button", { name: "Change zone" })).toHaveFocus();
  });
});

describe("saving", () => {
  it("sends the zone alone, then reads everything again and says so", async () => {
    const patches = answers("patch", "/api/v1/me", ok(makeUser({ timezone: "Asia/Tokyo" })));
    const { user, home, queryClient } = setup();
    await waitFor(() => expect(home).toHaveLength(1));

    await user.selectOptions(select(), "Asia/Tokyo");
    await user.click(save());

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(patches).toHaveLength(1);
    expect(patches[0].body).toBe('{"timezone":"Asia/Tokyo"}');
    expect(patches[0].headers.get("Content-Type")).toBe("application/json");
    await waitFor(() => expect(home).toHaveLength(2));
    expect(queryClient.getQueryData<User>(keys.me)?.timezone).toBe("Asia/Tokyo");
    expect(
      within(screen.getByRole("region", { name: /^Notifications/ })).getByText(
        "Time zone is now Asia/Tokyo.",
      ),
    ).toBeInTheDocument();
  });

  it("holds the task lists back while an undo window is open", async () => {
    answers("patch", "/api/v1/me", ok(makeUser({ timezone: "Asia/Tokyo" })));
    const { user, home, gate } = setup();
    await waitFor(() => expect(home).toHaveLength(1));
    const release = gate.hold();

    await user.selectOptions(select(), "Asia/Tokyo");
    await user.click(save());
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(home).toHaveLength(1);

    act(() => release());
    await waitFor(() => expect(home).toHaveLength(2));
  });

  it("sends nothing when the zone is unchanged, and closes", async () => {
    const patches = answers("patch", "/api/v1/me", ok(makeUser()));
    const { user } = setup();
    await user.click(save());
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(patches).toHaveLength(0);
  });

  it("sends nothing for a zone that is not one Gray accepts", async () => {
    const patches = answers("patch", "/api/v1/me", ok(makeUser()));
    // An account whose stored zone this browser does not know as Area/Location.
    const { user } = setup(makeUser({ timezone: "EST" }));
    await user.click(save());
    expect(within(dialog()).getByRole("alert")).toHaveTextContent(
      "Choose a time zone from the list.",
    );
    expect(patches).toHaveLength(0);
  });

  it("shows the server's refusal in the dialog, and keeps it open", async () => {
    answers(
      "patch",
      "/api/v1/me",
      gray(400, "VALIDATION_ERROR", "Invalid request", {
        fields: { timezone: ["not a recognised timezone"] },
      }),
    );
    const { user } = setup();
    await user.selectOptions(select(), "Asia/Tokyo");
    await user.click(save());
    const alert = await within(dialog()).findByRole("alert");
    expect(alert).toHaveTextContent("not a recognised timezone");
    expect(select().getAttribute("aria-describedby")).toContain(alert.id);
    expect(select()).toHaveValue("Asia/Tokyo");
  });

  it.each<[string, Reply, string]>([
    ["a conflict", gray(409, "CONFLICT", "The account changed"), "The account changed"],
    [
      "a server error",
      gray(500, "DATABASE_ERROR", "pq: secret detail"),
      "Something went wrong on Gray's side.",
    ],
  ])("shows %s in the dialog", async (_, reply, message) => {
    answers("patch", "/api/v1/me", reply);
    const { user } = setup();
    await user.selectOptions(select(), "Asia/Tokyo");
    await user.click(save());
    expect(await within(dialog()).findByRole("alert")).toHaveTextContent(message);
    expect(dialog()).not.toHaveTextContent("secret");
  });

  it("says the change may or may not have been made when Gray never confirms it", async () => {
    const patches = answers("patch", "/api/v1/me", timeout);
    const { user, home, queryClient } = setup();
    await user.selectOptions(select(), "Asia/Tokyo");
    // The home's request done, so the fake clock below holds back only the PATCH's.
    await waitFor(() => expect(home).toHaveLength(1));
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    vi.useFakeTimers();
    fireEvent.click(save());
    // A PATCH is repeatable: sent again once, after its Retry-After (1 s of fake time).
    await act(async () => {
      await until(() => patches.length === 2);
    });
    vi.useRealTimers();
    expect(await within(dialog()).findByRole("alert")).toHaveTextContent(
      "Gray didn't confirm it; the time zone may or may not have been changed.",
    );
    expect(patches).toHaveLength(2);
  });

  it("sends once however often Save is pressed while it is saving", async () => {
    const answer = deferred();
    const patches = answers("patch", "/api/v1/me", async () => {
      await answer.promise;
      return Response.json(makeUser({ timezone: "Asia/Tokyo" }));
    });
    const { user } = setup();
    await user.selectOptions(select(), "Asia/Tokyo");
    await user.click(save());
    expect(save()).toHaveTextContent("Saving…");
    await user.click(save());
    answer.resolve();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(patches).toHaveLength(1);
  });

  it("closes on Cancel without sending", async () => {
    const patches = answers("patch", "/api/v1/me", ok(makeUser()));
    const { user } = setup();
    await user.selectOptions(select(), "Asia/Tokyo");
    await user.click(within(dialog()).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(patches).toHaveLength(0);
  });
});

it("draws Save as every dialog draws its confirm, the primary pill", () => {
  // The question dialogs' confirm (Move) is the primary pill too
  // (features/task/confirm-dialog.tsx); a delete's is the danger one.
  setup();
  expect(save()).toHaveClass("bg-inverse", "text-on-inverse", "rounded-full");
});

it("gives a phone 44 px targets", () => {
  deviceZone("Asia/Tokyo");
  setup(undefined, "phone");
  expect(select()).toHaveClass("min-h-11");
  for (const button of within(dialog()).getAllByRole("button")) {
    expect(button).toHaveClass("min-h-11");
  }
});

for (const theme of ["light", "dark"] as const) {
  for (const layout of ["desktop", "phone"] as const) {
    it(`has no violations axe can find, with an error shown (${theme}, ${layout})`, async () => {
      setMedia({ dark: theme === "dark" });
      deviceZone("Asia/Tokyo");
      answers("patch", "/api/v1/me", gray(409, "CONFLICT", "The account changed"));
      const { user } = setup(undefined, layout);
      expect(
        (await runAxe(document.body, { rules: { "color-contrast": { enabled: false } } }))
          .violations,
      ).toEqual([]);
      await user.selectOptions(select(), "Asia/Tokyo");
      await user.click(save());
      await within(dialog()).findByRole("alert");
      expect(document.documentElement).toHaveAttribute("data-theme", theme);
      expect(
        (await runAxe(document.body, { rules: { "color-contrast": { enabled: false } } }))
          .violations,
      ).toEqual([]);
    });
  }
}
