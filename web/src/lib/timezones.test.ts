import { isIanaZone, MAX_ZONE_LENGTH, timezones } from "@/lib/timezones";

describe("isIanaZone", () => {
  it.each([
    "UTC",
    "Europe/London",
    "America/Argentina/Buenos_Aires",
    "America/Port-au-Prince",
    "Etc/GMT+5",
    "Asia/Kolkata",
  ])("accepts %s", (zone) => {
    expect(isIanaZone(zone)).toBe(true);
  });

  it.each([
    "",
    "EST", // a legacy zone the database refuses: it reads as an abbreviation
    "GB",
    "Zulu",
    "utc",
    "Europe/Lon don",
    "Europe/",
    "/London",
    "Europe//London",
    "x;y",
    "Europe/London\n",
    " Europe/London",
    "Europe/Lóndon",
    "../etc/passwd",
    "Europe/London;DROP",
  ])("refuses %j", (zone) => {
    expect(isIanaZone(zone)).toBe(false);
  });

  it("refuses a name longer than the server keeps", () => {
    const long = "A/" + "b".repeat(MAX_ZONE_LENGTH - 2);
    expect(isIanaZone(long)).toBe(true);
    expect(isIanaZone(long + "c")).toBe(false);
  });
});

describe("timezones", () => {
  it("holds UTC and the runtime's Area/Location names, sorted, and no legacy names", () => {
    const zones = timezones();
    expect(zones).toContain("UTC");
    expect(zones).toContain("Europe/London");
    expect(zones).toContain("Asia/Tokyo");
    expect(zones).not.toContain("EST");
    expect(zones).not.toContain("GB");
    expect(zones.every(isIanaZone)).toBe(true);
    expect(zones).toEqual([...zones].sort());
    expect(new Set(zones).size).toBe(zones.length);
  });

  it("puts a zone missing from the runtime's list first, and only a valid one", () => {
    const zones = timezones("Asia/Calcutta_Old", "EST", "Europe/London");
    expect(zones[0]).toBe("Asia/Calcutta_Old");
    expect(zones).not.toContain("EST");
    expect(zones.filter((z) => z === "Europe/London")).toHaveLength(1);
  });

  it("is UTC and the extras when the runtime lists no zones", () => {
    vi.spyOn(Intl, "supportedValuesOf").mockImplementation(() => {
      throw new RangeError("unsupported");
    });
    expect(timezones("Europe/Paris")).toEqual(["Europe/Paris", "UTC"]);
  });
});
