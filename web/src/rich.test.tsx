import { expect, test } from "vitest";
import { locate } from "./highlight";
import { maskImages } from "./rich";

test("a quote across a picture is still found, at the same offsets", () => {
  const text = "앞 문단의 끝 문장.\n\n![금리 추이 그림](img:12)\n\n뒤 문단의 첫 문장.";
  const masked = maskImages(text);
  expect(masked.length).toBe(text.length);
  const at = locate(masked, "끝 문장. 뒤 문단의");
  expect(at).not.toBeNull();
  expect(text.slice(at![0], at![1])).toContain("뒤 문단의");
  expect(locate(masked, "금리 추이")).toBeNull();
});
