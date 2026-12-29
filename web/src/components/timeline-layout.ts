// SPDX-License-Identifier: Apache-2.0
// Where everything of a timeline goes, in CSS pixels. It is worked out from the width of the block, so
// the words keep the size of other small text on every page width, and nothing stands over another item.

export interface TimelineItem {
  lane: string;
  label: string;
  start: number;
  end?: number;
  text: string;
}

export type ScaleUnit = 'day' | 'month' | 'year';

export interface PlacedItem {
  item: TimelineItem;
  /** The start edge of a bar, or the middle of a marker. */
  x: number;
  /** Absent for a marker. */
  width?: number;
  middle: number;
  label: string;
  labelX: number;
}

export interface TimelineLayout {
  width: number;
  height: number;
  axisHeight: number;
  barHeight: number;
  markerRadius: number;
  lanes: { name: string; middle: number }[];
  items: PlacedItem[];
  ticks: { x: number; time: number; unit: ScaleUnit; withYear: boolean }[];
}

const DAY = 24 * 60 * 60 * 1000;
const MONTH = 30.4 * DAY;
const YEAR = 365.25 * DAY;

const MIN_PLOT_WIDTH = 440;
const MAX_LANE_WIDTH = 160;
const LANE_GAP = 16;
const AXIS_HEIGHT = 28;
const ROW_HEIGHT = 28;
const SPACE_UNDER_LANE = 8;
const BAR_HEIGHT = 20;
const MIN_BAR_WIDTH = 2;
const MARKER_RADIUS = 7;
const LABEL_GAP = 6;
const ITEM_GAP = 8;
const MIN_TICK_DISTANCE = 88;
/** A longer plan reads by month, also where a wide page has room for its weeks. */
const LONGEST_PLAN_BY_DAY = 70 * DAY;

const STEPS: { unit: ScaleUnit; count: number; length: number }[] = [
  ...[1, 2, 7, 14].map((count) => ({ unit: 'day' as const, count, length: count * DAY })),
  ...[1, 2, 3, 6].map((count) => ({ unit: 'month' as const, count, length: count * MONTH })),
  ...[1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 5000, 20_000, 100_000].map((count) => ({
    unit: 'year' as const,
    count,
    length: count * YEAR,
  })),
];

const NARROW_LETTER = 7;
const CAPITAL = 9;
const WIDE_LETTER = 14;
/** From here on scripts have letters as wide as they are high, such as Chinese, and emoji. */
const FIRST_WIDE_LETTER = 0x1100;

function letterWidth(letter: string): number {
  if ((letter.codePointAt(0) ?? 0) >= FIRST_WIDE_LETTER) return WIDE_LETTER;
  return letter !== letter.toLowerCase() ? CAPITAL : NARROW_LETTER;
}

/** An estimate on the wide side. Measuring the words would need another drawing after each change of font. */
export function textWidth(text: string): number {
  return [...text].reduce((sum, letter) => sum + letterWidth(letter), 0);
}

/** The text as far as it fits, with an ellipsis for the rest. */
export function fitText(text: string, room: number): string {
  if (textWidth(text) <= room) return text;
  let kept = '';
  let used = WIDE_LETTER;
  for (const letter of text) {
    used += letterWidth(letter);
    if (used > room) break;
    kept += letter;
  }
  return `${kept.trimEnd()}…`;
}

/** Midnight UTC, as the dates of a timeline are read. Date.UTC takes the years 0 to 99 for 1900 to 1999. */
function utcDay(year: number, month: number, day: number): number {
  return new Date(0).setUTCFullYear(year, month, day);
}

function floorTo(time: number, unit: ScaleUnit, count: number): number {
  const at = new Date(time);
  if (unit === 'year') return utcDay(Math.floor(at.getUTCFullYear() / count) * count, 0, 1);
  if (unit === 'month') return utcDay(at.getUTCFullYear(), Math.floor(at.getUTCMonth() / count) * count, 1);
  return utcDay(at.getUTCFullYear(), at.getUTCMonth(), at.getUTCDate());
}

function stepOn(time: number, unit: ScaleUnit, count: number): number {
  const at = new Date(time);
  const [year, month, day] = [at.getUTCFullYear(), at.getUTCMonth(), at.getUTCDate()];
  if (unit === 'year') return utcDay(year + count, 0, 1);
  if (unit === 'month') return utcDay(year, month + count, 1);
  return utcDay(year, month, day + count);
}

interface Scale {
  start: number;
  end: number;
  ticks: { time: number; unit: ScaleUnit; withYear: boolean }[];
}

/** The scale starts at a whole day, month or year, so its first date has a name. */
export function scaleOf(items: TimelineItem[], width: number): Scale {
  const times = items.flatMap((item) => [item.start, item.end ?? item.start]);
  const first = Math.min(...times);
  const last = Math.max(...times, first + DAY);
  const span = last - first;
  const step =
    STEPS.find(
      ({ unit, length }) =>
        (unit !== 'day' || span <= LONGEST_PLAN_BY_DAY) &&
        (length / (span + length)) * width >= MIN_TICK_DISTANCE,
    ) ?? STEPS[STEPS.length - 1]!;
  const start = floorTo(first, step.unit, step.count);
  const ticks: Scale['ticks'] = [];
  let year: number | undefined;
  // A date past what a browser can hold is NaN, which ends the loop as well.
  for (let time = start; time <= last; time = stepOn(time, step.unit, step.count)) {
    const own = new Date(time).getUTCFullYear();
    ticks.push({ time, unit: step.unit, withYear: own !== year });
    year = own;
  }
  return { start, end: last, ticks };
}

type Placed = Omit<PlacedItem, 'middle'> & { from: number; to: number };

function placeItem(
  item: TimelineItem,
  place: (time: number) => number,
  plot: { from: number; to: number },
): Placed {
  const x = place(item.start);
  const width = item.end === undefined ? undefined : Math.max(place(item.end) - x, MIN_BAR_WIDTH);
  const label = fitText(item.label, plot.to - plot.from - 2 * (MARKER_RADIUS + LABEL_GAP));
  const room = textWidth(label);
  const before = width === undefined ? MARKER_RADIUS : 0;
  let labelX = x + before + LABEL_GAP;
  if (labelX + room > plot.to) {
    // No room behind the start: a marker has its words before it, a bar ends with them.
    labelX = width === undefined ? x - before - LABEL_GAP - room : plot.to - room;
    labelX = Math.max(labelX, plot.from);
  }
  return {
    item,
    x,
    width,
    label,
    labelX,
    from: Math.min(x - before, labelX),
    to: Math.max(x + (width ?? before), labelX + room),
  };
}

/** Gives each item the first row where it stands free of the items before it. */
function rowsOf(placed: Placed[]): Placed[][] {
  const rows: Placed[][] = [];
  for (const one of [...placed].sort((a, b) => a.from - b.from)) {
    const free = rows.find((row) => row[row.length - 1]!.to + ITEM_GAP <= one.from);
    if (free) free.push(one);
    else rows.push([one]);
  }
  return rows;
}

/** Lays a timeline out at the size of small text. A block narrower than the result scrolls. */
export function layoutOf(items: TimelineItem[], available: number): TimelineLayout {
  const names = [...new Set(items.map((item) => item.lane))];
  const laneWidth = Math.min(MAX_LANE_WIDTH, Math.max(...names.map(textWidth)));
  const from = laneWidth + LANE_GAP;
  const width = Math.max(available, from + MIN_PLOT_WIDTH);
  const scale = scaleOf(items, width - from);
  // A marker on the last day still stands whole inside the picture.
  const span = width - MARKER_RADIUS - from;
  const place = (time: number) => from + ((time - scale.start) / (scale.end - scale.start)) * span;

  const layout: TimelineLayout = {
    width,
    height: AXIS_HEIGHT,
    axisHeight: AXIS_HEIGHT,
    barHeight: BAR_HEIGHT,
    markerRadius: MARKER_RADIUS,
    lanes: [],
    items: [],
    ticks: scale.ticks.map((tick) => ({ ...tick, x: place(tick.time) })),
  };
  for (const name of names) {
    const own = items.filter((item) => item.lane === name);
    const rows = rowsOf(own.map((item) => placeItem(item, place, { from, to: width })));
    const top = layout.height + SPACE_UNDER_LANE;
    layout.lanes.push({ name: fitText(name, laneWidth), middle: top + ROW_HEIGHT / 2 });
    rows.forEach((row, i) =>
      row.forEach(({ item, x, width: barWidth, label, labelX }) =>
        layout.items.push({
          item,
          x,
          width: barWidth,
          label,
          labelX,
          middle: top + (i + 0.5) * ROW_HEIGHT,
        }),
      ),
    );
    layout.height = top + rows.length * ROW_HEIGHT;
  }
  return layout;
}
