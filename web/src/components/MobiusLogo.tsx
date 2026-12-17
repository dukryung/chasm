import { useEffect, useRef } from "react";

/**
 * chasm's logo: a Möbius strip laid out as an infinity sign — a band that runs along a figure
 * eight with one half twist, so it has a single surface and a single edge. Rendered in 3D on a
 * canvas: it holds still while a light runs along the band and a bloom glows around it. With reduced motion
 * it is a still frame.
 */

type Vec = [number, number, number];

const sub = (a: Vec, b: Vec): Vec => [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
const cross = (a: Vec, b: Vec): Vec => [
  a[1] * b[2] - a[2] * b[1],
  a[2] * b[0] - a[0] * b[2],
  a[0] * b[1] - a[1] * b[0],
];
const norm = (a: Vec): Vec => {
  const l = Math.hypot(a[0], a[1], a[2]) || 1;
  return [a[0] / l, a[1] / l, a[2] / l];
};
const dot = (a: Vec, b: Vec) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];

/**
 * How far the band has turned at u. Both lobes lie flat toward the viewer; the whole half turn
 * happens close to the crossing (u = π/2 ± TWIST_SPAN), so the lobes and the holes inside them
 * keep clean, untwisted edges and the left and right halves mirror each other.
 * twist(u + 2π) = twist(u) + π.
 */
const TWIST_SPAN = 0.6;
function twist(u: number): number {
  const laps = Math.floor(u / (2 * Math.PI));
  const x = u - laps * 2 * Math.PI;
  const from = Math.PI / 2 - TWIST_SPAN;
  const to = Math.PI / 2 + TWIST_SPAN;
  let turned = 0;
  if (x >= to) turned = Math.PI;
  else if (x > from) {
    const s = (x - from) / (to - from); // eases in and out: no kink where the twist starts or ends
    turned = Math.PI * (s - Math.sin(2 * Math.PI * s) / (2 * Math.PI));
  }
  return laps * Math.PI + turned;
}

const A = 1.08; // half-length of the figure eight
const H = 1.8; // stretches the lobes upward so they are round, not flat
const B = H / (2 * Math.SQRT2); // half-height of the eight: the largest |y| of the centre line
const LIFT = 0.2; // the two strands pass over and under each other at the crossing
const W = 0.2; // half-width of the band

/**
 * Centre line: a lemniscate of Bernoulli, stretched upward, crossing itself at u = π/2 and 3π/2.
 * Its lobes are rounded at both ends, so the holes inside the eight are smooth ovals.
 */
function centre(u: number): Vec {
  const s = Math.sin(u);
  const d = 1 + s * s;
  return [(A * Math.cos(u)) / d, (H * s * Math.cos(u)) / d, LIFT * s];
}

/**
 * Point of the strip: u goes along the band (0..2π), v across it (-W..W). The band turns half a
 * turn over one lap, so (u, v) and (u + 2π, -v) are the same point: a Möbius strip.
 */
export function mobius(u: number, v: number): Vec {
  const e = 1e-4;
  const a = centre(u - e);
  const b = centre(u + e);
  const t = norm(sub(b, a)); // tangent
  const n = norm([-t[1], t[0], 0]); // in the plane of the eight, across the curve
  const bn = cross(t, n); // out of the plane
  const phi = twist(u);
  const c = centre(u);
  const d: Vec = [
    Math.cos(phi) * n[0] + Math.sin(phi) * bn[0],
    Math.cos(phi) * n[1] + Math.sin(phi) * bn[1],
    Math.cos(phi) * n[2] + Math.sin(phi) * bn[2],
  ];
  return [c[0] + v * d[0], c[1] + v * d[1], c[2] + v * d[2]];
}

// Colours along the band (theme-free on purpose: the logo is artwork, not UI chrome).
const STOPS: Vec[] = [
  [96, 165, 250], // blue
  [167, 139, 250], // violet
  [244, 114, 182], // pink
  [34, 211, 238], // cyan
];

function colourAt(f: number): Vec {
  const x = (((f % 1) + 1) % 1) * STOPS.length;
  const i = Math.floor(x);
  const t = x - i;
  const a = STOPS[i];
  const b = STOPS[(i + 1) % STOPS.length];
  return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t];
}

const LIGHT = norm([0, -0.85, 0.55]); // from above, centred: both lobes lit alike
const HALF = norm([LIGHT[0], LIGHT[1], LIGHT[2] + 1]);
const CAMERA = 5;

type Frame = {
  spin: number;
  tilt: number;
  yaw: number;
  reveal: number;
  light: number;
  hue: number;
};

/** Pose and light at time t (seconds). */
export function frameAt(t: number, hero: boolean): Frame {
  const reveal = hero ? Math.min(1, t / 1.8) : 1;
  return {
    // It holds still, facing the viewer; only the light and the colours move.
    spin: 0,
    tilt: 0.3,
    yaw: 0,
    reveal: 1 - (1 - reveal) ** 3, // ease out
    light: t * 1.5,
    hue: t * 0.04, // colours flow slowly around the band
  };
}

export function draw(ctx: CanvasRenderingContext2D, w: number, h: number, f: Frame, hero: boolean) {
  const nu = hero ? 220 : 96;
  const nv = hero ? 8 : 3;
  // The pose is fixed, so the strip can fill the canvas, leaving room for the glow.
  const k = Math.min((0.47 * w) / (A + W), (0.44 * h) / (B + W));
  const cx = w / 2;
  const cy = h / 2;
  const [cs, ss] = [Math.cos(f.spin), Math.sin(f.spin)];
  const [ct, st] = [Math.cos(f.tilt), Math.sin(f.tilt)];
  const [cyw, syw] = [Math.cos(f.yaw), Math.sin(f.yaw)];

  // Model → view: spin around z, tilt around x, a little yaw around y.
  const view = (p: Vec): Vec => {
    const x1 = p[0] * cs - p[1] * ss;
    const y1 = p[0] * ss + p[1] * cs;
    const y2 = y1 * ct - p[2] * st;
    const z2 = y1 * st + p[2] * ct;
    return [x1 * cyw + z2 * syw, y2, -x1 * syw + z2 * cyw];
  };
  const project = (p: Vec): [number, number] => {
    const s = CAMERA / (CAMERA - p[2]);
    return [cx + p[0] * k * s, cy + p[1] * k * s];
  };

  // Vertices once per frame.
  const grid: { v: Vec; s: [number, number] }[][] = [];
  for (let i = 0; i <= nu; i++) {
    const u = (2 * Math.PI * i) / nu;
    const row = [];
    for (let j = 0; j <= nv; j++) {
      const p = view(mobius(u, -W + (2 * W * j) / nv));
      row.push({ v: p, s: project(p) });
    }
    grid.push(row);
  }

  type Quad = { z: number; pts: [number, number][]; rgb: Vec; edge: number };
  const quads: Quad[] = [];
  const shown = Math.ceil(nu * f.reveal);
  for (let i = 0; i < shown; i++) {
    const u = (2 * Math.PI * (i + 0.5)) / nu;
    // The light runs along the band; on a one-sided strip it needs two laps to come back.
    let d = Math.abs(((u - (f.light % (2 * Math.PI)) + 3 * Math.PI) % (2 * Math.PI)) - Math.PI);
    d = Math.min(d, 2 * Math.PI - d);
    const glow = Math.exp(-(d * d) / 0.09);
    const base = colourAt(u / (2 * Math.PI) + f.hue);
    for (let j = 0; j < nv; j++) {
      const a = grid[i][j];
      const b = grid[i + 1][j];
      const c = grid[i + 1][j + 1];
      const e = grid[i][j + 1];
      const n = norm(cross(sub(b.v, a.v), sub(e.v, a.v)));
      // One-sided surface: light whichever face is toward us.
      const lambert = 0.3 + 0.6 * Math.abs(dot(n, LIGHT));
      const spec = Math.abs(dot(n, HALF)) ** 60 * 0.2;
      const z = (a.v[2] + b.v[2] + c.v[2] + e.v[2]) / 4;
      const fog = 0.66 + 0.34 * ((z + A + W) / (2 * (A + W)));
      const across = 1 - Math.abs((j + 0.5) / nv - 0.5) * 2; // 1 at the centre line
      const lit = glow * (0.35 + 0.65 * across);
      const rgb: Vec = [0, 1, 2].map((ch) =>
        Math.min(255, base[ch] * lambert * fog * (1 + lit * 0.6) + 255 * (spec + lit * 0.22)),
      ) as Vec;
      quads.push({ z, pts: [a.s, b.s, c.s, e.s], rgb, edge: j === 0 ? 1 : j === nv - 1 ? 2 : 0 });
    }
  }
  quads.sort((p, q) => p.z - q.z);

  ctx.clearRect(0, 0, w, h);
  ctx.lineJoin = "round";
  for (const q of quads) {
    const col = `rgb(${q.rgb[0] | 0},${q.rgb[1] | 0},${q.rgb[2] | 0})`;
    ctx.beginPath();
    ctx.moveTo(q.pts[0][0], q.pts[0][1]);
    for (let m = 1; m < 4; m++) ctx.lineTo(q.pts[m][0], q.pts[m][1]);
    ctx.closePath();
    ctx.fillStyle = col;
    ctx.fill();
    ctx.strokeStyle = col; // hides hairline seams between quads
    ctx.lineWidth = hero ? 0.9 : 0.6;
    ctx.stroke();
    if (q.edge) {
      // The single edge, drawn a little brighter.
      const [p0, p1] = q.edge === 1 ? [q.pts[0], q.pts[1]] : [q.pts[2], q.pts[3]];
      ctx.beginPath();
      ctx.moveTo(p0[0], p0[1]);
      ctx.lineTo(p1[0], p1[1]);
      ctx.strokeStyle = "rgba(255,255,255,0.28)";
      ctx.lineWidth = hero ? 1 : 0.6;
      ctx.stroke();
    }
  }

  // The pen tip while drawing itself in.
  if (f.reveal < 1) {
    const tip = project(view(mobius(2 * Math.PI * f.reveal, 0)));
    const g = ctx.createRadialGradient(tip[0], tip[1], 0, tip[0], tip[1], w * 0.05);
    g.addColorStop(0, "rgba(255,255,255,0.95)");
    g.addColorStop(1, "rgba(167,139,250,0)");
    ctx.fillStyle = g;
    ctx.fillRect(tip[0] - w * 0.05, tip[1] - w * 0.05, w * 0.1, w * 0.1);
  }

  // Bloom: the frame, blurred, added on top of itself.
  if ("filter" in ctx) {
    ctx.save();
    ctx.globalCompositeOperation = "lighter";
    ctx.filter = `blur(${hero ? Math.round(w / 36) : 2}px)`;
    ctx.globalAlpha = hero ? 0.32 : 0.22;
    ctx.drawImage(ctx.canvas, 0, 0, w, h);
    ctx.restore();
  }
}

type Props = {
  /** Width in px; the height follows the strip's shape. */
  size?: number;
  /** "mark": header size. "hero": larger, draws itself in, with a stronger glow. */
  variant?: "mark" | "hero";
};

export const LOGO_RATIO = 0.56;

export function MobiusLogo({ size = 40, variant = "mark" }: Props) {
  const ref = useRef<HTMLCanvasElement>(null);
  const hero = variant === "hero";

  useEffect(() => {
    const canvas = ref.current;
    const ctx = canvas?.getContext("2d");
    if (!canvas || !ctx) return;
    const w = size;
    const h = Math.round(size * LOGO_RATIO);
    const motion = window.matchMedia?.("(prefers-reduced-motion: reduce)");
    // The header mark is always on screen: it runs at 30 fps and stops when scrolled away.
    const minGap = hero ? 0 : 1000 / 30;
    let raf = 0;
    let start = 0;
    let last = 0;
    let visible = true;
    let dprQuery: MediaQueryList | undefined;

    const size2x = () => {
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      canvas.width = Math.round(w * dpr);
      canvas.height = Math.round(h * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      // Watch for the next change of pixel ratio (another monitor, zoom).
      dprQuery?.removeEventListener("change", onDpr);
      dprQuery = window.matchMedia?.(`(resolution: ${window.devicePixelRatio || 1}dppx)`);
      dprQuery?.addEventListener("change", onDpr);
    };
    const tick = (now: number) => {
      raf = requestAnimationFrame(tick);
      if (now - last < minGap) return;
      last = now;
      start ||= now;
      draw(ctx, w, h, frameAt((now - start) / 1000, hero), hero);
    };
    const update = () => {
      cancelAnimationFrame(raf);
      raf = 0;
      if (motion?.matches) {
        draw(ctx, w, h, frameAt(2.4, false), hero); // a still frame
      } else if (visible) {
        raf = requestAnimationFrame(tick);
      }
    };
    function onDpr() {
      size2x();
      if (motion?.matches || !visible) update();
      // a running loop redraws on its next frame
    }

    size2x();
    update();
    motion?.addEventListener("change", update);
    const io =
      typeof IntersectionObserver === "undefined"
        ? undefined
        : new IntersectionObserver(([e]) => {
            visible = e.isIntersecting;
            update();
          });
    io?.observe(canvas);
    return () => {
      cancelAnimationFrame(raf);
      motion?.removeEventListener("change", update);
      dprQuery?.removeEventListener("change", onDpr);
      io?.disconnect();
    };
  }, [size, hero]);

  return (
    <canvas
      ref={ref}
      aria-hidden="true"
      data-variant={variant}
      style={{
        width: size,
        maxWidth: "100%",
        height: "auto",
        aspectRatio: `1 / ${LOGO_RATIO}`,
        display: "block",
      }}
    />
  );
}
