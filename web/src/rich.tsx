/** Pictures inside texts. A picture is a paragraph of its own: ![설명](img:<id>). */

const LINE = /^!\[([^\]\n]*)\]\(img:(\d+)\)$/;
const LINES = /^!\[([^\]\n]*)\]\(img:(\d+)\)$/gm;

export type ImageRef = { id: number; alt: string };

/** The picture a paragraph stands for, or null when it is text. */
export function imageOf(paragraph: string): ImageRef | null {
  const m = LINE.exec(paragraph.trim());
  return m ? { id: Number(m[2]), alt: m[1] } : null;
}

export function imageToken(id: number, alt: string): string {
  return `![${alt.replace(/[[\]\n]/g, " ").trim()}](img:${id})`;
}

/** The text without its picture lines (for counting characters). */
export function plainText(text: string): string {
  return text.replace(LINES, "");
}

/**
 * The text with each picture line blanked out, same length: finding quotes and highlights uses
 * this, so a picture's description and number neither match nor sit between two paragraphs.
 */
export function maskImages(text: string): string {
  return text.replace(LINES, (m) => " ".repeat(m.length));
}

export function countRunes(text: string): number {
  return [...plainText(text)].length;
}

export function Figure({ id, alt }: ImageRef) {
  return (
    <figure style={{ margin: "16px 0 0" }}>
      <img
        src={`/api/images/${id}`}
        alt={alt || "그림"}
        loading="lazy"
        style={{
          display: "block",
          maxWidth: "100%",
          height: "auto",
          borderRadius: 6,
          border: "1px solid var(--border)",
          background: "var(--surface)",
        }}
      />
      {alt && (
        <figcaption style={{ marginTop: 6, fontSize: 13, color: "var(--muted)" }}>{alt}</figcaption>
      )}
    </figure>
  );
}

/** Text with its pictures, read-only. */
export function RichText({ text, style }: { text: string; style?: React.CSSProperties }) {
  const paras = text.split(/\n{2,}/).filter((p) => p.trim() !== "");
  return (
    <div style={style}>
      {paras.map((p, i) => {
        const img = imageOf(p);
        return img ? (
          <Figure key={i} {...img} />
        ) : (
          <p key={i} style={{ margin: i === 0 ? 0 : "10px 0 0", whiteSpace: "pre-wrap" }}>
            {p}
          </p>
        );
      })}
    </div>
  );
}
