/** Snow from 1 December to 6 January, by the clock of the device that shows it. */
export function inSnowSeason(day: Date): boolean {
  return day.getMonth() === 11 || (day.getMonth() === 0 && day.getDate() <= 6);
}

/** The deepest the snow at the bottom gets, in CSS pixels. */
export const MAX_DEPTH = 32;
const COLUMN = 4;
// How far to each side a landed flake spreads.
const SPREAD = 24;
const AREA_PER_FLAKE = 11_000;
const MAX_FLAKES = 110;

/** A number in [0, 1) that is always the same for the same place, so the texture of the snow does not flicker. */
export function grain(place: number): number {
  const n = Math.sin(place * 127.1 + 3.7) * 43758.5453;
  return n - Math.floor(n);
}

export interface Flake {
  x: number;
  y: number;
  r: number;
  speed: number;
  phase: number;
}

/**
 * Falling flakes and the snow they leave along the bottom edge. It only does the arithmetic; Snow.tsx draws it.
 * The Android app has the same rules in ui/components/Snow.kt.
 */
export class Snowfall {
  readonly flakes: Flake[];
  /** Snow depth every COLUMN pixels, from the left edge to past the right one. */
  readonly depth: Float32Array;
  private time = 0;

  constructor(
    readonly width: number,
    readonly height: number,
    before?: Snowfall,
    private readonly random: () => number = Math.random,
  ) {
    const count = Math.min(MAX_FLAKES, Math.ceil((width * height) / AREA_PER_FLAKE));
    this.flakes = Array.from({ length: count }, () => this.flake(random() * height));
    this.depth = new Float32Array(Math.ceil(width / COLUMN) + 1);
    // A resized window keeps the snow it had.
    if (before) this.depth.forEach((_, i) => (this.depth[i] = before.depthAt(((i * COLUMN) / width) * before.width)));
  }

  static readonly column = COLUMN;

  private flake(y: number): Flake {
    // Bigger flakes look nearer, so they also fall faster.
    const size = this.random();
    return { x: this.random() * this.width, y, r: 1 + size * 2, speed: 28 + size * 42, phase: this.random() * 2 * Math.PI };
  }

  depthAt(x: number): number {
    const i = Math.round(x / COLUMN);
    return this.depth[Math.max(0, Math.min(this.depth.length - 1, i))];
  }

  /** Where the snow stops growing: uneven, so that a full drift is not a flat bar. */
  private limitAt(x: number): number {
    return MAX_DEPTH * (0.72 + 0.18 * Math.sin(x / 97) + 0.1 * Math.sin(x / 41 + 2));
  }

  step(seconds: number) {
    this.time += seconds;
    this.flakes.forEach((f, i) => {
      f.y += f.speed * seconds;
      f.x += Math.sin(this.time * 0.9 + f.phase) * 14 * seconds;
      if (f.y < this.height - this.depthAt(f.x)) return;
      this.settle(f);
      this.flakes[i] = this.flake(-4);
    });
  }

  private settle(f: Flake) {
    const from = Math.max(0, Math.ceil((f.x - SPREAD) / COLUMN));
    const to = Math.min(this.depth.length - 1, Math.floor((f.x + SPREAD) / COLUMN));
    for (let i = from; i <= to; i++) {
      const x = i * COLUMN;
      const near = (1 + Math.cos((Math.PI * (x - f.x)) / SPREAD)) / 2;
      // Less and less sticks as the snow gets near its limit.
      const room = Math.max(0, 1 - this.depth[i] / this.limitAt(x));
      this.depth[i] += f.r * 1.3 * near * room;
    }
  }
}
