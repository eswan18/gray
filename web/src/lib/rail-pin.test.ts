import { act, renderHook } from "@testing-library/react";

import { RAIL_KEY, railPinned, setRailPinned, toggleRailPin, useRailPinned } from "@/lib/rail-pin";

// The rail's pin (phase 2 design 5.3): remembered on the device, in local
// storage under gray:rail, the value "pinned" or nothing, read and written
// in try, since a private window or blocked site data throws.

const storage = () => window.localStorage;

afterEach(() => {
  // A refusal below leaves the pin of the visit in memory; storage works
  // again here, so this forgets it.
  setRailPinned(false);
});

it("is kept under gray:rail as the word pinned, or nothing", () => {
  expect(RAIL_KEY).toBe("gray:rail");
  expect(railPinned()).toBe(false);
  setRailPinned(true);
  expect(storage().getItem("gray:rail")).toBe("pinned");
  expect(railPinned()).toBe(true);
  setRailPinned(false);
  expect(storage().getItem("gray:rail")).toBeNull();
  expect(storage().length).toBe(0);
  expect(railPinned()).toBe(false);
});

it("reads what an earlier visit kept", () => {
  storage().setItem("gray:rail", "pinned");
  expect(railPinned()).toBe(true);
});

it("reads anything else kept there as unpinned", () => {
  for (const value of ["", "Pinned", "true", "1", "pinned "]) {
    storage().setItem("gray:rail", value);
    expect(railPinned()).toBe(false);
  }
});

it("reads a refusal of storage as unpinned", () => {
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
    throw new DOMException("denied", "SecurityError");
  });
  expect(railPinned()).toBe(false);
});

it("keeps a pin storage refuses for the rest of the visit", () => {
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new DOMException("full", "QuotaExceededError");
  });
  vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => {
    throw new DOMException("denied", "SecurityError");
  });
  setRailPinned(true);
  expect(railPinned()).toBe(true);
  toggleRailPin();
  expect(railPinned()).toBe(false);
  vi.restoreAllMocks();
});

it("toggles", () => {
  toggleRailPin();
  expect(railPinned()).toBe(true);
  toggleRailPin();
  expect(railPinned()).toBe(false);
});

it("tells every component that reads it when it changes", () => {
  const { result } = renderHook(() => useRailPinned());
  expect(result.current).toBe(false);
  act(() => setRailPinned(true));
  expect(result.current).toBe(true);
  act(() => toggleRailPin());
  expect(result.current).toBe(false);
});
