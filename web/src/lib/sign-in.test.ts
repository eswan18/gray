import { browserTimeZone, MAX_RETURN_PATH, safeReturnPath, signInUrl } from "@/lib/sign-in";

/** The parameters of a sign-in URL, read back as the server reads them. */
function params(url: string): Record<string, string> {
  const u = new URL(url, "http://localhost:5173");
  expect(u.origin).toBe("http://localhost:5173");
  expect(u.pathname).toBe("/oauth/login");
  return Object.fromEntries(u.searchParams);
}

describe("signInUrl", () => {
  it("comes back to the path and query, and gives the browser's zone", () => {
    expect(signInUrl({ pathname: "/task/abc", search: "?x=1" }, "Europe/London")).toBe(
      "/oauth/login?returnUrl=%2Ftask%2Fabc%3Fx%3D1&tz=Europe%2FLondon",
    );
  });

  it("drops a sign-in error from the return address", () => {
    expect(params(signInUrl({ pathname: "/", search: "?error=not_invited" }, "UTC"))).toEqual({
      returnUrl: "/",
      tz: "UTC",
    });
    expect(
      params(signInUrl({ pathname: "/search", search: "?error=sign_in_failed&q=milk" }, "UTC"))
        .returnUrl,
    ).toBe("/search?q=milk");
  });

  it("leaves out tz when the browser has no zone", () => {
    expect(signInUrl({ pathname: "/", search: "" }, "")).toBe("/oauth/login?returnUrl=%2F");
  });

  it.each(["EST", "Europe/Lon don", "x;y", "A/" + "b".repeat(70), "utc"])(
    "leaves out tz %j, which is not an IANA name",
    (zone) => {
      expect(params(signInUrl({ pathname: "/", search: "" }, zone))).toEqual({ returnUrl: "/" });
    },
  );

  it("encodes a query holding spaces, & and =", () => {
    const url = signInUrl({ pathname: "/search", search: "?q=a%20b%26c%3Dd" }, "UTC");
    const back = params(url).returnUrl;
    expect(back).toBe("/search?q=a+b%26c%3Dd");
    expect(new URLSearchParams(back.split("?")[1]).get("q")).toBe("a b&c=d");
    // Nothing the server's return-path check refuses: printable ASCII, no backslash.
    expect(safeReturnPath(back)).toBe(back);
  });

  it("never carries the fragment", () => {
    const where = { pathname: "/task/abc", search: "", hash: "#comments" };
    expect(params(signInUrl(where, "UTC")).returnUrl).toBe("/task/abc");
  });

  it.each([
    "//evil.example/x",
    "///evil.example",
    "/\\evil.example",
    "\\\\evil.example",
    "/%2F%2Fevil.example",
    "/%2f/evil.example",
    "https://evil.example/",
    "http:/evil.example",
    "javascript:alert(1)",
    "evil.example",
    "",
    "/t x",
    "/tâches",
    "/tasks\r\nSet-Cookie: x=1",
    "/tasks\u0000",
    "/a\\b",
    "/%zz",
  ])("sends a hostile path %j back to /", (pathname) => {
    expect(params(signInUrl({ pathname, search: "?x=1" }, "UTC")).returnUrl).toBe("/");
  });

  it("keeps the path alone when its query would make the return address too long", () => {
    const search = "?where=" + "a".repeat(MAX_RETURN_PATH);
    expect(params(signInUrl({ pathname: "/search", search }, "UTC")).returnUrl).toBe("/search");
  });

  it("sends a path too long to return to back to /", () => {
    const pathname = "/" + "a".repeat(MAX_RETURN_PATH);
    expect(params(signInUrl({ pathname, search: "" }, "UTC")).returnUrl).toBe("/");
  });

  it("treats another parameter named returnUrl or tz as part of the query, not the sign-in's", () => {
    const url = signInUrl(
      { pathname: "/search", search: "?returnUrl=%2F%2Fevil.example&tz=EST" },
      "Asia/Tokyo",
    );
    expect(params(url)).toEqual({
      returnUrl: "/search?returnUrl=%2F%2Fevil.example&tz=EST",
      tz: "Asia/Tokyo",
    });
  });

  it("reads the browser's zone when given none", () => {
    vi.spyOn(Intl.DateTimeFormat.prototype, "resolvedOptions").mockReturnValue({
      ...new Intl.DateTimeFormat().resolvedOptions(),
      timeZone: "Pacific/Auckland",
    });
    expect(params(signInUrl({ pathname: "/", search: "" })).tz).toBe("Pacific/Auckland");
  });
});

describe("safeReturnPath", () => {
  // The server's own table (api/internal/auth/oauth_test.go,
  // TestLoginReturnURL), less what a browser's location can never hold.
  it.each([
    ["", "/"],
    ["/", "/"],
    ["/tasks", "/tasks"],
    ["/tasks?x=1&y=2", "/tasks?x=1&y=2"],
    ["/a:b", "/a:b"],
    ["https://evil.example/", "/"],
    ["http://gray.test/x", "/"],
    ["//evil.example", "/"],
    ["///evil.example", "/"],
    ["/\\evil.example", "/"],
    ["\\\\evil.example", "/"],
    ["/a\\b", "/"],
    ["javascript:alert(1)", "/"],
    ["evil.example", "/"],
    ["tasks", "/"],
    [" /tasks", "/"],
    ["/tasks\r\nSet-Cookie:", "/"],
    ["/tasks\u0000", "/"],
    ["/t\tx", "/"],
    ["/t x", "/"],
    ["/tâches", "/"],
    ["/%2F%2Fevil.example", "/"],
    ["/" + "a".repeat(MAX_RETURN_PATH), "/"],
    ["/" + "a".repeat(MAX_RETURN_PATH - 1), "/" + "a".repeat(MAX_RETURN_PATH - 1)],
  ])("%j is %j", (raw, want) => {
    expect(safeReturnPath(raw)).toBe(want);
  });
});

describe("browserTimeZone", () => {
  it("is the zone Intl reports", () => {
    vi.spyOn(Intl.DateTimeFormat.prototype, "resolvedOptions").mockReturnValue({
      ...new Intl.DateTimeFormat().resolvedOptions(),
      timeZone: "Europe/Paris",
    });
    expect(browserTimeZone()).toBe("Europe/Paris");
  });

  it('is "" when Intl throws', () => {
    vi.spyOn(Intl, "DateTimeFormat").mockImplementation(() => {
      throw new Error("no Intl");
    });
    expect(browserTimeZone()).toBe("");
  });

  it('is "" when Intl reports no zone', () => {
    vi.spyOn(Intl.DateTimeFormat.prototype, "resolvedOptions").mockReturnValue({
      ...new Intl.DateTimeFormat().resolvedOptions(),
      timeZone: undefined as unknown as string,
    });
    expect(browserTimeZone()).toBe("");
  });
});
