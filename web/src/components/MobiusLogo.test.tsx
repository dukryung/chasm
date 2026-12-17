import { act, render } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { MobiusLogo } from "./MobiusLogo";

// A 2D context whose methods do nothing, and a controllable reduced-motion query.
let reduce: { matches: boolean; listeners: (() => void)[] };
beforeEach(() => {
  reduce = { matches: false, listeners: [] };
  const ctx = new Proxy(
    { canvas: document.createElement("canvas") },
    {
      get: (t, k) => (k in t ? t[k as keyof typeof t] : vi.fn(() => ({ addColorStop: vi.fn() }))),
      set: () => true,
    },
  );
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(ctx as never);
  vi.stubGlobal(
    "matchMedia",
    vi.fn((q: string) =>
      q.includes("reduced-motion")
        ? {
            get matches() {
              return reduce.matches;
            },
            addEventListener: (_: string, f: () => void) => reduce.listeners.push(f),
            removeEventListener: vi.fn(),
          }
        : { matches: false, addEventListener: vi.fn(), removeEventListener: vi.fn() },
    ),
  );
  vi.stubGlobal(
    "requestAnimationFrame",
    vi.fn(() => 7),
  );
  vi.stubGlobal("cancelAnimationFrame", vi.fn());
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

test("animates, and stops on unmount", () => {
  const { unmount } = render(<MobiusLogo />);
  expect(requestAnimationFrame).toHaveBeenCalled();
  unmount();
  expect(cancelAnimationFrame).toHaveBeenCalledWith(7);
});

test("reduced motion: a still frame, also when switched on while open", () => {
  reduce.matches = true;
  render(<MobiusLogo />);
  expect(requestAnimationFrame).not.toHaveBeenCalled();

  reduce.matches = false;
  act(() => reduce.listeners.forEach((f) => f()));
  expect(requestAnimationFrame).toHaveBeenCalledTimes(1);
  reduce.matches = true;
  act(() => reduce.listeners.forEach((f) => f()));
  expect(cancelAnimationFrame).toHaveBeenCalledWith(7);
  expect(requestAnimationFrame).toHaveBeenCalledTimes(1);
});
