import { useEffect, useRef, useSyncExternalStore } from "react";
import { grain, inSnowSeason, Snowfall } from "./snowfall";

const KEY = "recapito.snow";
const listeners = new Set<() => void>();
// Used when storage is blocked: the choice then lasts until the page is reloaded.
let unsaved: boolean | null = null;

function snowOn(): boolean {
  try {
    return (localStorage.getItem(KEY) ?? "on") !== "off";
  } catch {
    return unsaved ?? true;
  }
}

export function chooseSnow(on: boolean) {
  try {
    localStorage.setItem(KEY, on ? "on" : "off");
  } catch {
    unsaved = on;
  }
  listeners.forEach((l) => l());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => void listeners.delete(listener);
}

/** Whether this browser wants snow. */
export const useSnowChoice = () => useSyncExternalStore(subscribe, snowOn);

/** The seasonal snow, drawn behind the page so that it never covers text or takes a click. */
export function Snow() {
  const on = useSnowChoice();
  return on && inSnowSeason(new Date()) ? <SnowCanvas /> : null;
}

function SnowCanvas() {
  const ref = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    const canvas = ref.current;
    const ctx = canvas?.getContext("2d");
    if (!canvas || !ctx || !window.matchMedia) return;
    const still = window.matchMedia("(prefers-reduced-motion: reduce)");
    const dark = window.matchMedia("(prefers-color-scheme: dark)");
    let snow: Snowfall | undefined;
    let colors = { flake: "", drift: "", glint: "" };
    let frame = 0;
    let last = 0;

    const readColors = () => {
      const css = getComputedStyle(canvas);
      const read = (name: string) => css.getPropertyValue(name).trim();
      colors = { flake: read("--snow-flake"), drift: read("--snow-drift"), glint: read("--snow-glint") };
    };
    const resize = () => {
      const ratio = Math.min(window.devicePixelRatio || 1, 2);
      const { clientWidth: w, clientHeight: h } = canvas;
      canvas.width = Math.round(w * ratio);
      canvas.height = Math.round(h * ratio);
      ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
      snow = w && h ? new Snowfall(w, h, snow) : undefined;
    };
    const tick = (now: number) => {
      frame = requestAnimationFrame(tick);
      if (!snow) return;
      // Browsers stop calling this in a hidden tab; the pause must not count as falling time.
      snow.step(Math.min((now - last) / 1000, 0.1));
      last = now;
      draw(ctx, snow, colors);
    };
    const start = () => {
      cancelAnimationFrame(frame);
      if (still.matches) return ctx.clearRect(0, 0, canvas.clientWidth, canvas.clientHeight);
      last = performance.now();
      frame = requestAnimationFrame(tick);
    };

    readColors();
    resize();
    start();
    window.addEventListener("resize", resize);
    dark.addEventListener("change", readColors);
    still.addEventListener("change", start);
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("resize", resize);
      dark.removeEventListener("change", readColors);
      still.removeEventListener("change", start);
    };
  }, []);
  return <canvas ref={ref} className="snow" aria-hidden="true" />;
}

function draw(ctx: CanvasRenderingContext2D, snow: Snowfall, colors: { flake: string; drift: string; glint: string }) {
  const { width, height, depth, flakes } = snow;
  ctx.clearRect(0, 0, width, height);
  ctx.fillStyle = colors.flake;
  ctx.beginPath();
  for (const f of flakes) dot(ctx, f.x, f.y, f.r);
  ctx.fill();

  // Round puffs along the top make an uneven, soft edge; a plain line looks like water.
  ctx.fillStyle = colors.drift;
  ctx.beginPath();
  ctx.moveTo(0, height);
  depth.forEach((d, i) => ctx.lineTo(i * Snowfall.column, height - d));
  ctx.lineTo(width + Snowfall.column, height);
  ctx.fill();
  ctx.beginPath();
  depth.forEach((d, i) => dot(ctx, i * Snowfall.column, height - d, Math.min(d, 1 + 3 * grain(i))));
  ctx.fill();
  ctx.fillStyle = colors.glint;
  ctx.beginPath();
  depth.forEach((d, i) => {
    if (d > 4) dot(ctx, (i + grain(i + 0.5)) * Snowfall.column, height - d * grain(i + 0.25), 0.5 + 0.7 * grain(i));
  });
  ctx.fill();
}

function dot(ctx: CanvasRenderingContext2D, x: number, y: number, r: number) {
  ctx.moveTo(x + r, y);
  ctx.arc(x, y, r, 0, 2 * Math.PI);
}
