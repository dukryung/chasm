import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { mockFetch } from "../testutil";
import { htmlToParts, parseBlocks, RichEditor, serialize } from "./RichEditor";

afterEach(() => vi.unstubAllGlobals());

test("blocks round-trip through the text", () => {
  for (const text of [
    "",
    "글만 있다",
    "앞 문단\n\n![도표](img:3)\n\n뒤 문단",
    "![](img:1)\n\n![설명](img:2)",
    "앞\n\n\n![x](img:4)",
    "줄 끝 개행\n",
  ]) {
    expect(serialize(parseBlocks(text))).toBe(text);
  }
  const bs = parseBlocks("![a](img:1)\n\n![b](img:2)");
  expect(bs.map((b) => b.kind)).toEqual(["text", "image", "text", "image", "text"]);
  // A picture written inside a sentence is text, not a picture.
  expect(parseBlocks("문장 속 ![x](img:1) 는 글").length).toBe(1);
});

test("pasted web HTML keeps paragraphs and pictures in order", () => {
  const parts = htmlToParts(
    `<div><p>첫  문단
     이어짐</p><figure><img src="https://ex.com/a.png" alt="도표"><figcaption>그림 1</figcaption></figure>
     <p>끝<br>줄바꿈</p><img src="/relative.png"><script>x()</script></div>`,
  );
  expect(parts).toEqual([
    { text: "첫 문단 이어짐" },
    { src: "https://ex.com/a.png", alt: "도표" },
    { text: "그림 1" },
    { text: "끝\n줄바꿈" },
  ]);
});

function Harness({ initial = "", onValue }: { initial?: string; onValue: (v: string) => void }) {
  const [v, setV] = useState(initial);
  return (
    <>
      <label htmlFor="ed">본문</label>
      <RichEditor
        id="ed"
        value={v}
        onChange={(x) => {
          setV(x);
          onValue(x);
        }}
      />
    </>
  );
}

test("pasting a screenshot uploads it and puts it at the cursor", async () => {
  const fetch = mockFetch({
    "POST /api/images": {
      status: 201,
      body: { id: 9, mime: "image/png", width: 10, height: 10, bytes: 1 },
    },
  });
  let value = "";
  render(<Harness initial="앞부분 뒷부분" onValue={(v) => (value = v)} />);
  const box = screen.getByLabelText("본문") as HTMLTextAreaElement;
  box.setSelectionRange(3, 4); // the space
  const file = new File(["x"], "shot.png", { type: "image/png" });
  fireEvent.paste(box, { clipboardData: { files: [file], getData: () => "" } });
  await waitFor(() => expect(value).toBe("앞부분\n\n![](img:9)\n\n뒷부분"));
  expect(fetch).toHaveBeenCalledWith("/api/images", expect.objectContaining({ method: "POST" }));
  expect(screen.getByRole("img", { name: "그림" })).toHaveAttribute("src", "/api/images/9");

  // Caption and removal.
  await userEvent.type(screen.getByLabelText("그림 설명"), "캡처");
  expect(value).toBe("앞부분\n\n![캡처](img:9)\n\n뒷부분");
  await userEvent.click(screen.getByRole("button", { name: "그림 빼기" }));
  expect(value).toBe("앞부분\n\n뒷부분");
});

test("pasting a web page brings its pictures; failures are reported", async () => {
  mockFetch({
    "POST /api/images/fetch": [
      { status: 201, body: { id: 5, mime: "image/png", width: 10, height: 10, bytes: 1 } },
      { status: 502, body: { error: "이미지를 가져오지 못했습니다" } },
    ],
  });
  let value = "";
  render(<Harness onValue={(v) => (value = v)} />);
  const box = screen.getByLabelText("본문");
  const html = `<p>본문 문단</p><img src="https://ex.com/a.png" alt="차트"><p>다음</p><img src="https://ex.com/b.png">`;
  fireEvent.paste(box, {
    clipboardData: { files: [], getData: (t: string) => (t === "text/html" ? html : "") },
  });
  await waitFor(() => expect(value).toBe("본문 문단\n\n![차트](img:5)\n\n다음"));
  expect(await screen.findByText(/그림 1개는 가져오지 못했어요/)).toBeInTheDocument();
});
