// SPDX-License-Identifier: Apache-2.0
// Our own charts, four kinds (spec 012, D7). A chart reads a table in the document,
// so it follows every edit. Series differ by shape as well as colour (WCAG 1.4.1),
// and a real table always sits beside the picture.
import { useLayoutEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useDates } from '../dates';
import { layoutOf, textWidth, type TimelineItem, type TimelineLayout } from './timeline-layout';

const WIDTH = 640;
const HEIGHTS = { small: 180, medium: 280, large: 400 };
const MARGIN = 36;
const POINT_RADIUS = 4;
const AXIS_TEXT_INSET = 8;
/** How far a smooth line looks ahead, as a share of the step between two points. */
const CURVE = 0.4;
const MAX_ROWS = 500;
const SERIES_CLASSES = 6;
const DASHES = ['', '6 3', '2 3', '8 3 2 3', '1 4', '10 4'];
const FULL_CIRCLE = Math.PI * 2;

export interface ChartData {
  labels: string[];
  series: { name: string; values: (number | null)[] }[];
  skipped: number;
}

/** Reads a number the way people write it: 1.5, 1,5 or 1 000. */
export function parseCell(text: string): number | null {
  const clean = text.trim().replace(/\s/g, '').replace(',', '.');
  if (clean === '') return null;
  const value = Number(clean);
  return Number.isFinite(value) ? value : null;
}

export type ChartTotal = 'sum' | 'average' | 'count';

export interface ChartLook {
  no_legend?: boolean | null;
  legend_position?: string | null;
  height?: string | null;
  smooth?: boolean | null;
  points?: boolean | null;
  x_title?: string | null;
  y_title?: string | null;
}

function totalOf(values: (number | null)[], total: ChartTotal): number | null {
  const numbers = values.filter((v): v is number => v !== null);
  if (total === 'count') return numbers.length;
  if (numbers.length === 0) return null;
  const sum = numbers.reduce((all, v) => all + v, 0);
  return total === 'sum' ? sum : sum / numbers.length;
}

/** Rows with the same label become one, by the chosen total. */
function totalled(data: ChartData, total: ChartTotal): ChartData {
  const labels = [...new Set(data.labels)];
  const series = data.series.map((s) => ({
    name: s.name,
    values: labels.map((label) =>
      totalOf(
        s.values.filter((_, i) => data.labels[i] === label),
        total,
      ),
    ),
  }));
  return { ...data, labels, series };
}

/** Turns table rows into a chart: the first row names the series. */
export function chartData(
  rows: string[][],
  axis: number,
  columns: number[] | null,
  total?: ChartTotal | null,
): ChartData {
  const [head = [], ...body] = rows.slice(0, MAX_ROWS);
  const wanted = columns ?? head.map((_, i) => i).filter((i) => i !== axis);
  let skipped = 0;
  const series = wanted.map((column) => ({
    name: head[column] ?? '',
    values: body.map((row) => {
      const value = parseCell(row[column] ?? '');
      if (value === null) skipped += 1;
      return value;
    }),
  }));
  const data = { labels: body.map((row) => row[axis] ?? ''), series, skipped };
  return total ? totalled(data, total) : data;
}

function scale(data: ChartData, height: number): (value: number) => number {
  const values = data.series.flatMap((s) => s.values.filter((v): v is number => v !== null));
  const top = Math.max(0, ...values);
  const bottom = Math.min(0, ...values);
  const range = top - bottom || 1;
  return (value) => height - MARGIN - ((value - bottom) / range) * (height - 2 * MARGIN);
}

/** A line through points with soft corners. The curve stays between its two points. */
export function smoothPath(points: { x: number; y: number }[]): string {
  const [first, ...rest] = points;
  if (!first) return '';
  let previous = first;
  const parts = [`M ${first.x} ${first.y}`];
  for (const point of rest) {
    const reach = (point.x - previous.x) * CURVE;
    parts.push(`C ${previous.x + reach} ${previous.y} ${point.x - reach} ${point.y} ${point.x} ${point.y}`);
    previous = point;
  }
  return parts.join(' ');
}

/** A point of a series. Its shape tells series apart without colour (EDT-133). */
function Marker({ x, y, series }: { x: number; y: number; series: number }) {
  const r = POINT_RADIUS;
  const className = `chart-point chart-series-${series % SERIES_CLASSES}`;
  const shapes = [
    <circle key="c" className={className} cx={x} cy={y} r={r} />,
    <rect key="s" className={className} x={x - r} y={y - r} width={2 * r} height={2 * r} />,
    <path key="t" className={className} d={`M ${x} ${y - r} L ${x + r} ${y + r} L ${x - r} ${y + r} Z`} />,
    <path
      key="d"
      className={className}
      d={`M ${x} ${y - r} L ${x + r} ${y} L ${x} ${y + r} L ${x - r} ${y} Z`}
    />,
  ];
  return shapes[series % shapes.length];
}

function Bars({ data, height }: { data: ChartData; height: number }) {
  const y = scale(data, height);
  const slot = (WIDTH - 2 * MARGIN) / Math.max(1, data.labels.length);
  const bar = slot / (data.series.length + 1);
  return data.series.map((series, s) =>
    series.values.map((value, i) =>
      value === null ? null : (
        <rect
          key={`${series.name}-${i}`}
          className={`chart-series-${s % SERIES_CLASSES}`}
          x={MARGIN + i * slot + s * bar + bar / 2}
          y={Math.min(y(value), y(0))}
          width={bar}
          height={Math.abs(y(0) - y(value))}
        />
      ),
    ),
  );
}

function Lines({
  data,
  filled,
  height,
  look,
}: {
  data: ChartData;
  filled: boolean;
  height: number;
  look: ChartLook;
}) {
  const y = scale(data, height);
  const step = (WIDTH - 2 * MARGIN) / Math.max(1, data.labels.length - 1);
  return data.series.map((series, s) => {
    const points = series.values.flatMap((value, i) =>
      value === null ? [] : [{ x: MARGIN + i * step, y: y(value) }],
    );
    const className = `chart-line chart-series-${s % SERIES_CLASSES} ${filled ? 'filled' : ''}`;
    const dash = DASHES[s % DASHES.length];
    return (
      <g key={series.name}>
        {look.smooth ? (
          <path className={className} d={smoothPath(points)} strokeDasharray={dash} />
        ) : (
          <polyline
            className={className}
            points={points.map((p) => `${p.x},${p.y}`).join(' ')}
            strokeDasharray={dash}
          />
        )}
        {look.points && points.map((p) => <Marker key={`${p.x}`} x={p.x} y={p.y} series={s} />)}
      </g>
    );
  });
}

function Pie({ data, height }: { data: ChartData; height: number }) {
  const values = (data.series[0]?.values ?? []).map((v) => Math.max(0, v ?? 0));
  const total = values.reduce((sum, v) => sum + v, 0) || 1;
  const radius = height / 2 - MARGIN / 2;
  const centre = { x: WIDTH / 2, y: height / 2 };
  let angle = 0;
  return values.map((value, i) => {
    const start = angle;
    angle += (value / total) * FULL_CIRCLE;
    // An arc that ends where it starts draws nothing, so a whole pie is a circle.
    if (value === total) {
      return (
        <circle
          key={data.labels[i] ?? i}
          className={`chart-series-${i % SERIES_CLASSES} chart-slice`}
          cx={centre.x}
          cy={centre.y}
          r={radius}
        />
      );
    }
    const large = angle - start > Math.PI ? 1 : 0;
    const from = `${centre.x + radius * Math.sin(start)} ${centre.y - radius * Math.cos(start)}`;
    const to = `${centre.x + radius * Math.sin(angle)} ${centre.y - radius * Math.cos(angle)}`;
    return (
      <path
        key={data.labels[i] ?? i}
        className={`chart-series-${i % SERIES_CLASSES} chart-slice`}
        d={`M ${centre.x} ${centre.y} L ${from} A ${radius} ${radius} 0 ${large} 1 ${to} Z`}
      />
    );
  });
}

export function Chart({
  data,
  kind,
  title,
  look = {},
}: {
  data: ChartData;
  kind: string;
  title: string;
  look?: ChartLook;
}) {
  const { t } = useTranslation();
  const [showData, setShowData] = useState(false);
  const name = title || t('chart.untitled');
  const height = HEIGHTS[look.height === 'small' || look.height === 'large' ? look.height : 'medium'];
  return (
    <figure className="chart" role="group" aria-label={name} data-legend={look.legend_position ?? undefined}>
      {title && <figcaption>{title}</figcaption>}
      <div className="block-frame">
        <svg viewBox={`0 0 ${WIDTH} ${height}`} role="img" aria-label={t('chart.picture', { title: name })}>
          {kind === 'pie' ? (
            <Pie data={data} height={height} />
          ) : kind === 'line' || kind === 'area' ? (
            <Lines data={data} filled={kind === 'area'} height={height} look={look} />
          ) : (
            <Bars data={data} height={height} />
          )}
          {look.x_title && (
            <text className="chart-axis" x={WIDTH / 2} y={height - AXIS_TEXT_INSET} textAnchor="middle">
              {look.x_title}
            </text>
          )}
          {look.y_title && (
            <text
              className="chart-axis"
              transform={`translate(${AXIS_TEXT_INSET * 2} ${height / 2}) rotate(-90)`}
              textAnchor="middle"
            >
              {look.y_title}
            </text>
          )}
        </svg>
      </div>
      {!look.no_legend && (
        <ul className="chart-legend">
          {data.series.map((series, s) => (
            <li key={series.name}>
              <span className={`chart-key chart-series-${s % SERIES_CLASSES}`} aria-hidden="true" />
              {series.name}
            </li>
          ))}
        </ul>
      )}
      {data.skipped > 0 && <p className="muted">{t('chart.skipped', { count: data.skipped })}</p>}
      <button type="button" className="ghost" aria-expanded={showData} onClick={() => setShowData(!showData)}>
        {t('chart.showData')}
      </button>
      {/* Always there for a screen reader, and on screen on request (EDT-136). */}
      {
        <table className={showData ? undefined : 'visually-hidden'}>
          <thead>
            <tr>
              <th>{t('chart.label')}</th>
              {data.series.map((series) => (
                <th key={series.name}>{series.name}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {data.labels.map((label, i) => (
              <tr key={`${label}-${i}`}>
                <td>{label}</td>
                {data.series.map((series) => (
                  <td key={series.name}>{series.values[i] ?? ''}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      }
    </figure>
  );
}

/** The size of --text-caption in units of the picture, which grow with the text size of the browser. */
const TIMELINE_TEXT = 13;
const TEXT_DROP = 4;
const USUAL_ROOT_SIZE = 16;
const AXIS_TEXT_BASE = 16;

interface Room {
  width: number;
  /** How much larger than usual the reader has set text in the browser. */
  zoom: number;
  rtl: boolean;
  scrolls: boolean;
}

function roomOf(box: HTMLElement): Room {
  const rootSize = Number.parseFloat(getComputedStyle(document.documentElement).fontSize) || USUAL_ROOT_SIZE;
  return {
    width: box.clientWidth,
    zoom: rootSize / USUAL_ROOT_SIZE,
    rtl: getComputedStyle(box).direction === 'rtl',
    scrolls: box.scrollWidth > box.clientWidth,
  };
}

/** The dates above the lanes, each with a thin line down. A date without room for its words has the line alone. */
function TimelineScale({ layout, flip }: { layout: TimelineLayout; flip: (x: number) => number }) {
  const dates = useDates();
  return layout.ticks.map((tick) => {
    const words = dates.scale(tick.time, tick.unit, tick.withYear);
    const x = flip(tick.x);
    return (
      <g key={tick.time} className="timeline-date">
        <line x1={x} x2={x} y1={layout.axisHeight - TEXT_DROP} y2={layout.height} />
        {tick.x + textWidth(words) <= layout.width && (
          <text x={x} y={AXIS_TEXT_BASE}>
            {words}
          </text>
        )}
      </g>
    );
  });
}

/** Bars by attribute, because a style sheet cannot know a date. The list is for screen readers. */
export function TimelineChart({ items }: { items: TimelineItem[] }) {
  const { t } = useTranslation();
  const box = useRef<HTMLDivElement>(null);
  const [room, setRoom] = useState<Room>({ width: WIDTH, zoom: 1, rtl: false, scrolls: false });
  useLayoutEffect(() => {
    const element = box.current;
    if (!element) return;
    const measure = () => setRoom(roomOf(element));
    measure();
    const watcher = new ResizeObserver(measure);
    watcher.observe(element);
    // The picture gets its width after the first measure, and that can make the box scroll.
    if (element.firstElementChild) watcher.observe(element.firstElementChild);
    return () => watcher.disconnect();
  }, []);
  const layout = layoutOf(items, room.width / room.zoom);
  // Words start at their right edge where people write from right to left, so a place only needs mirroring.
  const flip = (x: number) => (room.rtl ? layout.width - x : x);
  return (
    <div
      ref={box}
      className="block-timeline"
      role={room.scrolls ? 'region' : undefined}
      aria-label={room.scrolls ? t('blocks.timelineScrolls') : undefined}
      tabIndex={room.scrolls ? 0 : undefined}
    >
      <svg
        viewBox={`0 0 ${layout.width} ${layout.height}`}
        width={layout.width * room.zoom}
        height={layout.height * room.zoom}
        fontSize={TIMELINE_TEXT}
        aria-hidden="true"
      >
        <TimelineScale layout={layout} flip={flip} />
        {layout.lanes.map((lane) => (
          <text key={lane.middle} className="timeline-lane" x={flip(0)} y={lane.middle + TEXT_DROP}>
            {lane.name}
          </text>
        ))}
        {layout.items.map(({ item, x, width, middle, label, labelX }, i) => (
          <g key={`${item.text}-${i}`}>
            {width === undefined ? (
              <circle cx={flip(x)} cy={middle} r={layout.markerRadius} />
            ) : (
              <rect
                x={room.rtl ? flip(x + width) : x}
                y={middle - layout.barHeight / 2}
                width={width}
                height={layout.barHeight}
              />
            )}
            <text x={flip(labelX)} y={middle + TEXT_DROP}>
              {label}
            </text>
          </g>
        ))}
      </svg>
      <ul className="visually-hidden">
        {items.map((item, i) => (
          <li key={`${item.text}-${i}`}>{item.text}</li>
        ))}
      </ul>
    </div>
  );
}
