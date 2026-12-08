// SPDX-License-Identifier: Apache-2.0
// The periods of PLT-009, shared by the insights and the Automation screen: 7 days, 30 days,
// 3 months and this year, counted in whole days of UTC.

const DAY_MS = 86_400_000;

export const PERIODS = ['7', '30', '90', 'year'] as const;
export type Period = (typeof PERIODS)[number];

/** A moment as the day it falls on, such as 2026-12-07. */
export function dateOnly(at: Date): string {
  return at.toISOString().slice(0, 10);
}

/** The days of a period, both included: it ends today and starts so many days back. */
export function periodDays(period: Period, now: Date): { from: string; to: string } {
  const from =
    period === 'year'
      ? new Date(Date.UTC(now.getUTCFullYear(), 0, 1))
      : new Date(now.getTime() - (Number(period) - 1) * DAY_MS);
  return { from: dateOnly(from), to: dateOnly(now) };
}

/** The query of a period. Empty dates mean the last 30 days to the server. */
export function periodQuery(period: Period, now: Date): string {
  const days = periodDays(period, now);
  return `from=${days.from}&to=${days.to}`;
}
