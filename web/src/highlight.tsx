import { createContext, useContext } from "react";
import type { Feedback, ResultA, ResultB } from "./api";

/**
 * Highlights in the source text: the passages the AI based its judgements on.
 * Quotes are matched the way the server checks them (letters and digits only, case ignored),
 * so spacing and punctuation differences between the quote and the text do not matter.
 */

export type MarkKind = "finding" | "intent" | "missed";

export type Mark = {
  id: string; // "f12" for finding 12, "i0" for the first author quote, "m0" for a missed point
  kind: MarkKind;
  n?: number; // number shown on a finding's highlight and its card
  label: string; // tooltip: what the AI said about this passage
  start: number; // offsets into the source text
  end: number;
};

const WORD = /[\p{L}\p{N}]/u;

/** Finds quote in text, ignoring everything but letters and digits; returns [start, end) or null. */
export function locate(text: string, quote: string): [number, number] | null {
  // Lower-cased one character at a time, exactly like the text below (whole-string lower-casing
  // differs for a few letters, e.g. a final Greek sigma).
  const q = [...quote]
    .filter((c) => WORD.test(c))
    .map((c) => c.toLowerCase())
    .join("");
  if ([...q].length < 4) return null;
  // Squashed text with each kept character's offset in the original.
  let squashed = "";
  const at: number[] = [];
  let i = 0;
  for (const c of text) {
    if (WORD.test(c)) {
      const low = c.toLowerCase();
      squashed += low;
      for (let k = 0; k < low.length; k++) at.push(i);
    }
    i += c.length;
  }
  const s = squashed.indexOf(q);
  if (s < 0) return null;
  const lastStart = at[s + q.length - 1];
  const last = text.codePointAt(lastStart)! > 0xffff ? 2 : 1;
  return [at[s], lastStart + last];
}

/** All marks for the source text from feedback A and B, findings numbered in order. */
export function collectMarks(
  text: string,
  a: Feedback<ResultA> | null,
  b: Feedback<ResultB> | null,
): Mark[] {
  if (!text) return [];
  const marks: Mark[] = [];
  let n = 0;
  for (const fb of [a, b]) {
    if (fb?.status !== "done") continue;
    for (const f of fb.findings) {
      if (!f.quote_source || f.source_verified === false) continue;
      const r = locate(text, f.quote_source);
      if (r)
        marks.push({
          id: `f${f.id}`,
          kind: "finding",
          n: ++n,
          label: `${f.pattern_name} — ${f.explanation}`,
          start: r[0],
          end: r[1],
        });
    }
  }
  const ra = a?.status === "done" ? a.result : undefined;
  ra?.author_quotes.forEach((q, i) => {
    const r = locate(text, q);
    if (r)
      marks.push({
        id: `i${i}`,
        kind: "intent",
        label: `글의 의도 근거 — ${ra.author_intent}`,
        start: r[0],
        end: r[1],
      });
  });
  ra?.reading.missed.forEach((p, i) => {
    const r = p.source_quote ? locate(text, p.source_quote) : null;
    if (r)
      marks.push({
        id: `m${i}`,
        kind: "missed",
        label: `내가 놓친 것 — ${p.point}`,
        start: r[0],
        end: r[1],
      });
  });
  return marks;
}

export type Piece = { text: string; start: number; end: number; marks: Mark[] };

/** Cuts text[from, to) into pieces at mark boundaries; each piece lists the marks covering it. */
export function pieces(text: string, from: number, to: number, marks: Mark[]): Piece[] {
  const inside = marks.filter((m) => m.start < to && m.end > from);
  const cuts = new Set([from, to]);
  for (const m of inside) {
    cuts.add(Math.max(from, m.start));
    cuts.add(Math.min(to, m.end));
  }
  const xs = [...cuts].sort((p, q) => p - q);
  const out: Piece[] = [];
  for (let k = 0; k < xs.length - 1; k++) {
    const [s, e] = [xs[k], xs[k + 1]];
    out.push({
      text: text.slice(s, e),
      start: s,
      end: e,
      marks: inside.filter((m) => m.start <= s && m.end >= e),
    });
  }
  return out;
}

/** Paragraphs as [start, end) offsets (split on blank lines, like the source view). */
export function paragraphs(text: string): [number, number][] {
  const out: [number, number][] = [];
  const re = /\n{2,}/g;
  let start = 0;
  for (let m = re.exec(text); m; m = re.exec(text)) {
    if (m.index > start) out.push([start, m.index]);
    start = m.index + m[0].length;
  }
  if (start < text.length) out.push([start, text.length]);
  return out;
}

/** Links finding cards and the highlights in the source: which number a finding has, and jumping. */
export type HighlightLinks = {
  numberOf: (findingId: number) => number | undefined;
  showInSource: (findingId: number) => void;
};

export const HighlightContext = createContext<HighlightLinks>({
  numberOf: () => undefined,
  showInSource: () => undefined,
});

export const useHighlights = () => useContext(HighlightContext);

/** Scrolls an element into view and flashes it (the flash is off under reduced motion). */
// It runs after React has re-rendered (a re-render resets className and would drop the class).
export function flash(target: Element | null | (() => Element | null)) {
  setTimeout(() => flashNow(typeof target === "function" ? target() : target), 0);
}

function flashNow(el: Element | null) {
  if (!el) return;
  const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
  el.scrollIntoView?.({ block: "center", behavior: still ? "auto" : "smooth" });
  el.classList.remove("flash");
  void (el as HTMLElement).offsetWidth; // restart the animation
  el.classList.add("flash");
}
