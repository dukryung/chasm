import "@testing-library/jest-dom/vitest";

// jsdom has no canvas: the logo draws nothing in tests.
HTMLCanvasElement.prototype.getContext = (() =>
  null) as typeof HTMLCanvasElement.prototype.getContext;
