import {
  useLayoutEffect,
  useRef,
  useState,
  type ClipboardEvent,
  type CSSProperties,
  type DragEvent,
} from "react";
import { api, ApiError } from "../api";
import { imageToken } from "../rich";

/**
 * A text editor that takes pictures, like a blog editor: text boxes with pictures between them.
 * The value stays plain text; a picture is a paragraph of its own, ![설명](img:<id>).
 * Pictures come in by pasting (a screenshot, or a web page's text with its pictures), by dropping
 * files, by the "이미지 넣기" button, or (for a PDF) as a page turned into a picture.
 */

export type Block = { kind: "text"; text: string } | { kind: "image"; id: number; alt: string };

const IMG = /^!\[([^\]\n]*)\]\(img:(\d+)\)$/gm;

/** Text and picture blocks, always text first and last, with a text block between pictures. */
export function parseBlocks(value: string): Block[] {
  const out: Block[] = [];
  let last = 0;
  IMG.lastIndex = 0;
  for (let m = IMG.exec(value); m; m = IMG.exec(value)) {
    let seg = value.slice(last, m.index);
    if (out.length > 0) seg = seg.replace(/^\n{1,2}/, "");
    out.push({ kind: "text", text: seg.replace(/\n{1,2}$/, "") });
    out.push({ kind: "image", id: Number(m[2]), alt: m[1] });
    last = m.index + m[0].length;
  }
  let tail = value.slice(last);
  if (out.length > 0) tail = tail.replace(/^\n{1,2}/, "");
  out.push({ kind: "text", text: tail });
  return out;
}

export function serialize(blocks: Block[]): string {
  const parts: string[] = [];
  for (const b of blocks) {
    if (b.kind === "image") parts.push(imageToken(b.id, b.alt));
    else if (b.text !== "") parts.push(b.text);
  }
  return parts.join("\n\n");
}

type Part = { text: string } | { src: string; alt: string };

const BLOCK_TAGS =
  /^(P|DIV|H[1-6]|LI|BLOCKQUOTE|PRE|FIGURE|FIGCAPTION|TR|SECTION|ARTICLE|UL|OL|TABLE|HEADER|FOOTER|DT|DD)$/;

/** Paragraphs and pictures, in order, of HTML pasted from a web page. */
export function htmlToParts(html: string): Part[] {
  const doc = new DOMParser().parseFromString(html, "text/html");
  const parts: Part[] = [];
  let buf = "";
  const flush = () => {
    const t = buf
      .split("\n")
      .map((l) => l.replace(/\s+/g, " ").trim())
      .filter((l) => l !== "")
      .join("\n");
    if (t) parts.push({ text: t });
    buf = "";
  };
  const walk = (n: Node) => {
    if (n.nodeType === Node.TEXT_NODE) {
      buf += (n.textContent ?? "").replace(/\s+/g, " ");
      return;
    }
    if (n.nodeType !== Node.ELEMENT_NODE) return;
    const el = n as Element;
    const tag = el.tagName;
    if (tag === "SCRIPT" || tag === "STYLE" || tag === "NOSCRIPT") return;
    if (tag === "IMG") {
      const src = el.getAttribute("src") ?? "";
      if (/^(https?:|data:image\/)/.test(src)) {
        flush();
        parts.push({ src, alt: el.getAttribute("alt") ?? "" });
      }
      return;
    }
    if (tag === "BR") {
      buf += "\n";
      return;
    }
    const block = BLOCK_TAGS.test(tag);
    if (block) flush();
    el.childNodes.forEach(walk);
    if (block) flush();
  };
  walk(doc.body);
  flush();
  return parts;
}

type Cursor = { block: number; start: number; end: number };

export function RichEditor({
  id,
  value,
  onChange,
  onBlur,
  minRows = 6,
  placeholder,
  pdf,
  style,
}: {
  id?: string;
  value: string;
  onChange: (v: string) => void;
  onBlur?: () => void;
  minRows?: number;
  placeholder?: string;
  /** For a PDF entry: offer to put one of its pages in as a picture. */
  pdf?: { entryId: number; pages: number };
  style?: CSSProperties;
}) {
  const blocks = parseBlocks(value);
  const latest = useRef(value);
  latest.current = value;
  const cursor = useRef<Cursor | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [page, setPage] = useState("");

  const setBlocks = (bs: Block[]) => onChange(serialize(bs));

  /** Puts parts where the cursor was (replacing a selection), or at the end. */
  const insert = (at: Cursor | null, parts: Block[]) => {
    const bs = parseBlocks(latest.current);
    let bi = at?.block ?? bs.length - 1;
    if (bi >= bs.length || bs[bi].kind !== "text") bi = bs.length - 1;
    const text = (bs[bi] as { text: string }).text;
    const start = Math.min(at?.start ?? text.length, text.length);
    const end = Math.min(Math.max(at?.end ?? start, start), text.length);
    const before = text.slice(0, start).replace(/\n+$/, "");
    const after = text.slice(end).replace(/^\n+/, "");
    setBlocks([
      ...bs.slice(0, bi),
      { kind: "text", text: before },
      ...parts,
      { kind: "text", text: after },
      ...bs.slice(bi + 1),
    ]);
  };

  const running = useRef(false);
  const run = async (label: string, at: Cursor | null, work: () => Promise<[Block[], number]>) => {
    if (running.current) return; // one at a time: the cursor was taken before the wait
    running.current = true;
    setBusy(label);
    setError("");
    try {
      const [parts, failed] = await work();
      if (parts.length > 0) insert(at, parts);
      if (failed > 0)
        setError(`그림 ${failed}개는 가져오지 못했어요 (사이트가 막았거나 지원하지 않는 형식).`);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "그림을 넣지 못했어요.");
    } finally {
      running.current = false;
      setBusy("");
      onBlur?.();
    }
  };

  const addFiles = (files: File[], at: Cursor | null) => {
    const pics = files.filter((f) => f.type.startsWith("image/"));
    if (pics.length === 0) return false;
    if (running.current) return true;
    void run("그림 올리는 중…", at, async () => {
      const out: Block[] = [];
      let failed = 0;
      let lastError: unknown = null;
      for (const f of pics) {
        try {
          const img = await api.uploadImage(f);
          out.push({ kind: "image", id: img.id, alt: "" });
        } catch (e) {
          failed++;
          lastError = e;
        }
      }
      if (out.length === 0 && lastError) throw lastError;
      return [out, failed];
    });
    return true;
  };

  const onPaste = (i: number) => (e: ClipboardEvent<HTMLTextAreaElement>) => {
    // While pictures are being added, nothing else may move the blocks they are going between.
    if (busy) {
      e.preventDefault();
      return;
    }
    const t = e.currentTarget;
    const at = { block: i, start: t.selectionStart, end: t.selectionEnd };
    if (addFiles([...e.clipboardData.files], at)) {
      e.preventDefault();
      return;
    }
    const html = e.clipboardData.getData("text/html");
    if (!html) return;
    const parts = htmlToParts(html);
    if (!parts.some((p) => "src" in p)) return; // no pictures: an ordinary paste
    e.preventDefault();
    void run("붙여 넣은 글의 그림을 가져오는 중…", at, async () => {
      const out: Block[] = [];
      let failed = 0;
      for (const p of parts) {
        if ("text" in p) {
          out.push({ kind: "text", text: p.text });
          continue;
        }
        try {
          const img = await api.fetchImage(p.src);
          out.push({ kind: "image", id: img.id, alt: p.alt });
        } catch {
          failed++;
        }
      }
      return [out, failed];
    });
  };

  const onDrop = (e: DragEvent) => {
    if (e.dataTransfer.files.length === 0) return;
    e.preventDefault();
    if (busy) return;
    addFiles([...e.dataTransfer.files], cursor.current);
  };

  const addPage = () => {
    const n = Number(page);
    if (!pdf || !Number.isInteger(n) || n < 1 || n > pdf.pages) {
      setError(`쪽 번호는 1에서 ${pdf?.pages ?? 1} 사이로 적어 주세요.`);
      return;
    }
    void run(`${n}쪽을 그림으로 바꾸는 중…`, cursor.current, async () => {
      const img = await api.pageImage(pdf.entryId, n);
      return [[{ kind: "image", id: img.id, alt: `${n}쪽` }], 0];
    });
  };

  const track = (i: number) => (e: { currentTarget: HTMLTextAreaElement }) => {
    cursor.current = {
      block: i,
      start: e.currentTarget.selectionStart,
      end: e.currentTarget.selectionEnd,
    };
  };

  const onlyText = blocks.length === 1;
  return (
    <div style={style}>
      <div
        className="rich"
        onDragOver={(e) => e.dataTransfer.types.includes("Files") && e.preventDefault()}
        onDrop={onDrop}
        aria-busy={busy !== ""}
      >
        {blocks.map((b, i) =>
          b.kind === "text" ? (
            <AutoText
              key={i}
              id={i === 0 ? id : undefined}
              value={b.text}
              rows={onlyText ? minRows : i === 0 || i === blocks.length - 1 ? 2 : 1}
              placeholder={
                onlyText ? placeholder : i === blocks.length - 1 ? "이어서 쓰기" : undefined
              }
              readOnly={busy !== ""}
              aria-label={i === 0 ? undefined : "그림 사이 글"}
              onChange={(v) =>
                setBlocks(blocks.map((x, k) => (k === i ? { kind: "text", text: v } : x)))
              }
              onBlur={onBlur}
              onPaste={onPaste(i)}
              onSelect={track(i)}
              onFocus={track(i)}
            />
          ) : (
            <figure key={i} className="rich-img">
              <img src={`/api/images/${b.id}`} alt={b.alt || "그림"} />
              <div style={{ display: "flex", gap: 8, marginTop: 6 }}>
                <input
                  aria-label="그림 설명"
                  placeholder="그림 설명 (선택)"
                  value={b.alt}
                  readOnly={busy !== ""}
                  onChange={(e) =>
                    setBlocks(blocks.map((x, k) => (k === i ? { ...b, alt: e.target.value } : x)))
                  }
                  onBlur={onBlur}
                />
                <button
                  type="button"
                  aria-label="그림 빼기"
                  disabled={busy !== ""}
                  onClick={() => {
                    setBlocks(blocks.filter((_, k) => k !== i));
                    onBlur?.();
                  }}
                >
                  빼기
                </button>
              </div>
            </figure>
          ),
        )}
      </div>
      <div className="rich-tools">
        <button type="button" onClick={() => fileInput.current?.click()} disabled={busy !== ""}>
          이미지 넣기
        </button>
        <input
          ref={fileInput}
          type="file"
          accept="image/png,image/jpeg,image/gif,image/webp"
          multiple
          hidden
          aria-label="이미지 파일"
          onChange={(e) => {
            addFiles([...(e.target.files ?? [])], cursor.current);
            e.target.value = "";
          }}
        />
        {pdf && (
          <span style={{ display: "inline-flex", gap: 6, alignItems: "center" }}>
            <input
              aria-label="그림으로 넣을 PDF 쪽"
              inputMode="numeric"
              placeholder={`쪽 (1–${pdf.pages})`}
              value={page}
              onChange={(e) => setPage(e.target.value.replace(/\D/g, ""))}
              style={{ width: 84 }}
            />
            <button type="button" onClick={addPage} disabled={busy !== "" || page === ""}>
              PDF 쪽 넣기
            </button>
          </span>
        )}
        <span role="status" style={{ color: error ? "var(--red)" : "var(--muted)" }}>
          {busy ||
            error ||
            "글과 그림을 함께 복사해 붙여 넣거나, 캡처를 붙여 넣거나, 파일을 끌어다 놓아도 돼요."}
        </span>
      </div>
    </div>
  );
}

/** A textarea that grows with its text. */
function AutoText({
  value,
  onChange,
  ...rest
}: {
  value: string;
  onChange: (v: string) => void;
  id?: string;
  rows: number;
  placeholder?: string;
  readOnly: boolean;
  "aria-label"?: string;
  onBlur?: () => void;
  onPaste: (e: ClipboardEvent<HTMLTextAreaElement>) => void;
  onSelect: (e: { currentTarget: HTMLTextAreaElement }) => void;
  onFocus: (e: { currentTarget: HTMLTextAreaElement }) => void;
}) {
  const ref = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    if (el.scrollHeight > 0) el.style.height = `${el.scrollHeight + 2}px`;
  }, [value]);
  return <textarea ref={ref} value={value} onChange={(e) => onChange(e.target.value)} {...rest} />;
}
