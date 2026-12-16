import { useId } from "react";

/** Lemniscate of Bernoulli in a 100×50 box, stretched a little vertically so the loops read round. */
export function infinityPath(steps = 96): string {
  const pts: string[] = [];
  for (let i = 0; i <= steps; i++) {
    const t = (2 * Math.PI * i) / steps;
    const d = 1 + Math.sin(t) ** 2;
    const x = 50 + (46 * Math.cos(t)) / d;
    const y = 25 + (1.35 * 46 * Math.sin(t) * Math.cos(t)) / d;
    pts.push(`${x.toFixed(2)} ${y.toFixed(2)}`);
  }
  return `M${pts.join(" L")} Z`;
}

const PATH = infinityPath();

type Props = {
  /** Width in px; height is half. */
  size?: number;
  /** "mark": header size, one light. "hero": draws itself in, then two lights circle. */
  variant?: "mark" | "hero";
};

/** chasm's logo: an infinity curve with gradient light running along it. */
export function InfinityLogo({ size = 36, variant = "mark" }: Props) {
  const id = useId().replace(/:/g, "");
  const hero = variant === "hero";
  const run = (
    stroke: string,
    width: number,
    dash: string,
    dur: number,
    delay = 0,
    glow = "167,139,250",
  ) => (
    <path
      d={PATH}
      pathLength={100}
      fill="none"
      stroke={stroke}
      strokeWidth={width}
      strokeLinecap="round"
      strokeLinejoin="round"
      style={{
        strokeDasharray: dash,
        animation: `inf-flow ${dur}s linear ${delay}s infinite`,
        filter: `drop-shadow(0 0 ${hero ? 6 : 3}px rgba(${glow},${hero ? 0.9 : 0.7}))`,
      }}
    />
  );
  return (
    <svg
      width={size}
      height={size / 2}
      viewBox={hero ? "-4 -4 108 58" : "0 0 100 50"}
      aria-hidden="true"
      style={{ overflow: "visible", maxWidth: "100%", height: "auto" }}
      data-variant={variant}
    >
      <defs>
        <linearGradient id={`${id}a`} x1="0" y1="0" x2="1" y2="0">
          <stop offset="0" stopColor="#60a5fa" />
          <stop offset="0.5" stopColor="#a78bfa" />
          <stop offset="1" stopColor="#f472b6" />
        </linearGradient>
        <linearGradient id={`${id}b`} x1="0" y1="0" x2="1" y2="0">
          <stop offset="0" stopColor="#22d3ee" />
          <stop offset="0.5" stopColor="#60a5fa" />
          <stop offset="1" stopColor="#a78bfa" />
        </linearGradient>
      </defs>
      <path
        d={PATH}
        pathLength={100}
        fill="none"
        stroke={hero ? "#1f1f1f" : "#3f3f3f"}
        strokeWidth={hero ? 3.2 : 7}
        strokeLinejoin="round"
      />
      {hero && (
        <path
          d={PATH}
          pathLength={100}
          fill="none"
          stroke="#3f3f3f"
          strokeWidth={1.2}
          style={{ strokeDasharray: 100, animation: "inf-draw 1.8s cubic-bezier(.6,0,.2,1) both" }}
        />
      )}
      {hero ? (
        <>
          {run(`url(#${id}a)`, 2.6, "18 82", 4.2)}
          {run(`url(#${id}b)`, 2, "10 90", 4.2, -2.1, "96,165,250")}
        </>
      ) : (
        run(`url(#${id}a)`, 7, "26 74", 2.6)
      )}
    </svg>
  );
}
