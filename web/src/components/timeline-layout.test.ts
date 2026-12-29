// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { fitText, layoutOf, scaleOf, textWidth, type PlacedItem, type TimelineItem } from './timeline-layout';

const day = (text: string) => Date.parse(text);

function item(lane: string, label: string, start: string, end?: string): TimelineItem {
  return { lane, label, start: day(start), ...(end ? { end: day(end) } : {}), text: `${lane} | ${label}` };
}

const ROADMAP = [
  item('Bike', 'Cargo rack', '2026-12-08', '2027-02-01'),
  item('Bike', 'Smaller frame size', '2027-01-17', '2027-04-17'),
  item('Light', 'Brighter rear light', '2026-11-13', '2027-01-07'),
  item('Light', 'Brake light', '2027-01-12', '2027-03-18'),
];

const named = (items: PlacedItem[], label: string) => items.find((one) => one.item.label === label)!;

function edges(one: PlacedItem): { from: number; to: number } {
  const [before, after] = one.width === undefined ? [7, 7] : [0, one.width];
  return {
    from: Math.min(one.x - before, one.labelX),
    to: Math.max(one.x + after, one.labelX + textWidth(one.label)),
  };
}

function overlaps(items: PlacedItem[]): string[] {
  return items.flatMap((a, i) =>
    items
      .slice(i + 1)
      .filter((b) => a.middle === b.middle && edges(a).from < edges(b).to && edges(b).from < edges(a).to)
      .map((b) => `${a.item.label} / ${b.item.label}`),
  );
}

describe('the rows of a timeline', () => {
  it('gives items of one lane that overlap in time a row of their own', () => {
    const { items } = layoutOf(ROADMAP, 1600);
    expect(named(items, 'Smaller frame size').middle).toBeGreaterThan(named(items, 'Cargo rack').middle);
    expect(named(items, 'Brake light').middle).toBe(named(items, 'Brighter rear light').middle);
  });

  it('keeps words that run past a short bar off the item after it', () => {
    const short = [
      item('Lane', 'A long name on one short day', '2026-01-01', '2026-01-02'),
      item('Lane', 'Next', '2026-01-04', '2026-01-30'),
    ];
    const { items } = layoutOf(short, 700);
    expect(named(items, 'Next').middle).toBeGreaterThan(items[0]!.middle);
  });

  it('never lets two items touch, at any width', () => {
    const many = Array.from({ length: 50 }, (_, i) =>
      item(
        `Lane ${i % 4}`,
        `Step number ${i}`,
        `2026-0${(i % 9) + 1}-1${i % 10}`,
        i % 3 ? `2026-1${i % 3}-01` : undefined,
      ),
    );
    for (const width of [300, 640, 1100, 2400]) expect(overlaps(layoutOf(many, width).items)).toEqual([]);
  });

  it('puts every lane below the one before it', () => {
    const { lanes, items, height } = layoutOf(ROADMAP, 900);
    expect(lanes.map((lane) => lane.name)).toEqual(['Bike', 'Light']);
    expect(lanes[1]!.middle).toBeGreaterThan(named(items, 'Smaller frame size').middle);
    expect(height).toBeGreaterThan(lanes[1]!.middle);
  });
});

describe('the size of a timeline', () => {
  it('is as wide as its room, with rows of the same height on every width', () => {
    const [small, large] = [layoutOf([ROADMAP[0]!], 800), layoutOf([ROADMAP[0]!], 2400)];
    expect([small.width, large.width]).toEqual([800, 2400]);
    expect(small.height).toBe(large.height);
  });

  it('keeps a smallest width, so a narrow block scrolls', () => {
    expect(layoutOf(ROADMAP, 200).width).toBeGreaterThan(400);
  });

  it('keeps every item and its words inside the picture', () => {
    const late = [...ROADMAP, item('Light', 'Launch of the whole new range', '2027-04-17')];
    const layout = layoutOf(late, 700);
    for (const one of layout.items) {
      expect(edges(one).from).toBeGreaterThanOrEqual(0);
      expect(edges(one).to).toBeLessThanOrEqual(layout.width);
    }
  });

  it('cuts a name without room, and says so', () => {
    expect(fitText('Short', 200)).toBe('Short');
    const cut = fitText('A name that is far too long for this', 100);
    expect(cut).toMatch(/^A name.*…$/);
    expect(textWidth(cut)).toBeLessThanOrEqual(100);
  });
});

describe('the dates of a timeline', () => {
  const isoDays = (items: TimelineItem[], width: number) =>
    scaleOf(items, width).ticks.map((tick) => new Date(tick.time).toISOString().slice(0, 10));

  it('names whole months from the month of the first item, and the year where it changes', () => {
    const { ticks } = scaleOf(ROADMAP, 2400);
    expect(isoDays(ROADMAP, 2400)).toEqual([
      '2026-11-01',
      '2026-12-01',
      '2027-01-01',
      '2027-02-01',
      '2027-03-01',
      '2027-04-01',
    ]);
    expect(ticks.map((tick) => tick.withYear)).toEqual([true, false, true, false, false, false]);
  });

  it('takes larger steps where there is less room', () => {
    expect(isoDays(ROADMAP, 440)).toEqual(['2026-11-01', '2027-01-01', '2027-03-01']);
  });

  it('counts days for a short plan and years for a long one', () => {
    expect(isoDays([item('A', 'b', '2026-02-27', '2026-03-02')], 600)).toEqual([
      '2026-02-27',
      '2026-02-28',
      '2026-03-01',
      '2026-03-02',
    ]);
    expect(scaleOf([item('A', 'b', '1990-05-01', '2026-03-02')], 600).ticks[0]).toMatchObject({
      unit: 'year',
      time: day('1990-01-01'),
    });
  });

  it('has a scale for one marker alone, and a bounded one for the longest plan', () => {
    expect(scaleOf([item('A', 'b', '2026-02-27')], 600).ticks.length).toBeGreaterThan(0);
    const longest = scaleOf([item('A', 'b', '0001-01-01', '9999-12-31')], 600).ticks;
    expect(longest.length).toBeLessThanOrEqual(8);
    expect(new Date(longest[0]!.time).getUTCFullYear()).toBe(0);
  });
});
