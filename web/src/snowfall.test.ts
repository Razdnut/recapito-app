import { describe, expect, it } from "vitest";
import { inSnowSeason, MAX_DEPTH, Snowfall } from "./snowfall";

// Repeatable numbers in [0, 1).
function seeded() {
  let n = 7;
  return () => (n = (n * 16807) % 2147483647) / 2147483647;
}
const fall = (snow: Snowfall, seconds: number) => {
  for (let t = 0; t < seconds; t += 0.05) snow.step(0.05);
};
const mean = (snow: Snowfall) => snow.depth.reduce((a, b) => a + b, 0) / snow.depth.length;

describe("snow", () => {
  it("falls from 1 December to 6 January", () => {
    expect(inSnowSeason(new Date(2026, 10, 30))).toBe(false);
    expect(inSnowSeason(new Date(2026, 11, 1))).toBe(true);
    expect(inSnowSeason(new Date(2027, 0, 6, 23, 59))).toBe(true);
    expect(inSnowSeason(new Date(2027, 0, 7))).toBe(false);
  });

  it("piles up a little at the bottom, then stops growing", () => {
    const snow = new Snowfall(1200, 800, undefined, seeded());
    expect(mean(snow)).toBe(0);
    fall(snow, 20);
    const early = mean(snow);
    expect(early).toBeGreaterThan(1);
    fall(snow, 1200);
    expect(mean(snow)).toBeGreaterThan(early);
    expect(Math.max(...snow.depth)).toBeLessThanOrEqual(MAX_DEPTH);
  });

  it("keeps the snow when the window changes size", () => {
    const snow = new Snowfall(1200, 800, undefined, seeded());
    fall(snow, 60);
    const smaller = new Snowfall(500, 700, snow, seeded());
    expect(Math.abs(mean(smaller) - mean(snow))).toBeLessThan(1);
  });
});
