/**
 * Byte sizes as the prototype writes them ("980 MB", "1.2 GB"), and the
 * rule of https://github.com/nebari-dev/nebi/issues/736 for a size that is
 * not known: unknown is not zero, and a total over sizes some of which are
 * unknown is a lower bound.
 */

/** A size in bytes, or null or undefined when it is not known. */
export type MaybeBytes = number | null | undefined;

const UNITS = ['B', 'kB', 'MB', 'GB', 'TB', 'PB'] as const;

/** Whether a size is known: a finite number of bytes, 0 included. */
export function isKnownSize(bytes: MaybeBytes): bytes is number {
  return typeof bytes === 'number' && Number.isFinite(bytes) && bytes >= 0;
}

/** Between the number and the unit: a no-break space, so they never wrap apart. */
const SPACE = '\u00a0';

/**
 * A known size in decimal units, with one decimal under 10 of a unit:
 * 0 → "0 B", 980_000_000 → "980 MB", 1_234_000_000 → "1.2 GB". An unknown
 * size gives null: the caller shows its own unknown marker, never "0".
 * The space is a no-break space.
 */
export function formatBytes(bytes: MaybeBytes): string | null {
  if (!isKnownSize(bytes)) return null;
  let value = bytes;
  let unit = 0;
  while (value >= 1000 && unit < UNITS.length - 1) {
    value /= 1000;
    unit++;
  }
  if (unit === 0) return `${bytes}${SPACE}B`;
  const rounded = value < 10 ? Math.round(value * 10) / 10 : Math.round(value);
  // 999.6 MB rounds to 1000 MB: say 1 GB instead.
  if (rounded >= 1000 && unit < UNITS.length - 1) {
    return `1${SPACE}${UNITS[unit + 1]}`;
  }
  return `${rounded}${SPACE}${UNITS[unit]}`;
}

/** A total of sizes, some of which may be unknown. */
export interface SizeTotal {
  /** The sum of the known sizes; null when none is known. */
  bytes: number | null;
  /** How many of the sizes are unknown. */
  unknown: number;
  /** How many sizes there are. */
  count: number;
  /** Whether bytes is a lower bound: at least one size is unknown. */
  lowerBound: boolean;
}

/** Sums sizes, never counting an unknown one as zero. */
export function totalBytes(sizes: readonly MaybeBytes[]): SizeTotal {
  let sum = 0;
  let known = 0;
  for (const size of sizes) {
    if (isKnownSize(size)) {
      sum += size;
      known++;
    }
  }
  const unknown = sizes.length - known;
  return {
    bytes: known > 0 ? sum : null,
    unknown,
    count: sizes.length,
    lowerBound: known > 0 && unknown > 0,
  };
}

/**
 * A total as words: "212 MB" when every size is known, "At least 212 MB"
 * when some are not, and null when none is (the caller says the size is
 * not recorded).
 */
export function formatTotal(total: SizeTotal): string | null {
  const text = formatBytes(total.bytes);
  if (text === null) return null;
  return total.lowerBound ? `At least ${text}` : text;
}

/**
 * Compares two sizes for a sort, with unknown sizes last in both
 * directions: direction is 1 for ascending and -1 for descending.
 */
export function compareSizes(
  a: MaybeBytes,
  b: MaybeBytes,
  direction: 1 | -1 = 1,
): number {
  const knownA = isKnownSize(a);
  const knownB = isKnownSize(b);
  if (!knownA && !knownB) return 0;
  if (!knownA) return 1;
  if (!knownB) return -1;
  return (a - b) * direction;
}
