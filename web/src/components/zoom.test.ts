// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  clampZoom,
  DEFAULT_ZOOM,
  fitZoom,
  nextZoom,
  pinchZoom,
  scrollOffsetAfterZoom,
  wheelSteps,
  ZOOM_MAX,
  ZOOM_MIN,
} from './zoom';

describe('the steps of the zoom', () => {
  it('runs from 20 to 200 percent in steps of 10', () => {
    expect([ZOOM_MIN, ZOOM_MAX, DEFAULT_ZOOM]).toEqual([20, 200, 100]);
    let zoom = ZOOM_MIN;
    let count = 1;
    while (zoom < ZOOM_MAX) {
      const next = nextZoom(zoom, 1);
      expect(next - zoom).toBe(10);
      zoom = next;
      count++;
    }
    expect(count).toBe(19);
  });

  it('never goes past the first or the last step', () => {
    expect(nextZoom(ZOOM_MIN, -1)).toBe(ZOOM_MIN);
    expect(nextZoom(ZOOM_MAX, 1)).toBe(ZOOM_MAX);
    expect(nextZoom(30, -1)).toBe(20);
    expect(nextZoom(190, 1)).toBe(200);
  });

  it('puts any number on the nearest step that exists', () => {
    expect(clampZoom(0)).toBe(20);
    expect(clampZoom(14)).toBe(20);
    expect(clampZoom(94)).toBe(90);
    expect(clampZoom(96)).toBe(100);
    expect(clampZoom(1000)).toBe(200);
    expect(clampZoom(-50)).toBe(20);
  });

  it('gives the default for what is no number', () => {
    expect(clampZoom(Number.NaN)).toBe(100);
    expect(clampZoom(Number.POSITIVE_INFINITY)).toBe(100);
  });
});

describe('the wheel', () => {
  const plain = { deltaMode: 0, ctrlKey: false };

  it('zooms in when it turns up and out when it turns down', () => {
    expect(wheelSteps(0, { ...plain, deltaY: -100 }).steps).toBeGreaterThan(0);
    expect(wheelSteps(0, { ...plain, deltaY: 100 }).steps).toBeLessThan(0);
  });

  it('makes a notch of a mouse at least one step, whichever size the browser gives it', () => {
    for (const delta of [53, 100, 120]) {
      expect(Math.abs(wheelSteps(0, { ...plain, deltaY: delta }).steps)).toBeGreaterThanOrEqual(1);
    }
  });

  it('makes one swipe of a touchpad a few steps, not the whole range', () => {
    let carry = 0;
    let total = 0;
    for (let i = 0; i < 30; i++) {
      const turn = wheelSteps(carry, { ...plain, deltaY: 3 });
      carry = turn.carry;
      total += turn.steps;
    }
    expect(total).toBe(-1);
  });

  it('carries what is left over to the next turn, in both directions', () => {
    const first = wheelSteps(0, { ...plain, deltaY: -30 });
    expect(first.steps).toBe(0);
    expect(wheelSteps(first.carry, { ...plain, deltaY: -30 }).steps).toBe(1);
    const down = wheelSteps(0, { ...plain, deltaY: 30 });
    expect(down.steps).toBe(0);
    expect(wheelSteps(down.carry, { ...plain, deltaY: 30 }).steps).toBe(-1);
  });

  it('counts a pinch, which the browser sends with Control, in smaller turns', () => {
    expect(wheelSteps(0, { deltaMode: 0, ctrlKey: true, deltaY: -5 }).steps).toBe(1);
    expect(wheelSteps(0, { deltaMode: 0, ctrlKey: false, deltaY: -5 }).steps).toBe(0);
  });

  it('counts lines and pages as the browsers define them', () => {
    expect(wheelSteps(0, { deltaMode: 1, ctrlKey: false, deltaY: -3 }).steps).toBe(1);
    expect(wheelSteps(0, { deltaMode: 2, ctrlKey: false, deltaY: -1 }).steps).toBeGreaterThan(10);
  });
});

describe('a pinch of two fingers', () => {
  it('zooms by the change of the distance between them', () => {
    expect(pinchZoom(100, 100, 200)).toBe(200);
    expect(pinchZoom(100, 100, 50)).toBe(50);
    expect(pinchZoom(100, 100, 100)).toBe(100);
    expect(pinchZoom(50, 100, 200)).toBe(100);
    expect(pinchZoom(200, 200, 100)).toBe(100);
  });

  it('stays within the steps', () => {
    expect(pinchZoom(100, 10, 1000)).toBe(200);
    expect(pinchZoom(100, 1000, 10)).toBe(20);
  });

  it('keeps the zoom when a distance is missing', () => {
    expect(pinchZoom(80, 0, 50)).toBe(80);
    expect(pinchZoom(80, 50, 0)).toBe(80);
    expect(pinchZoom(80, Number.NaN, 50)).toBe(80);
  });
});

describe('the point under the pointer', () => {
  it('stays where it was: the same spot of the content is under the pointer after the zoom', () => {
    const offset = 300;
    const pointer = 120;
    const from = 100;
    const to = 150;
    const next = scrollOffsetAfterZoom(offset, pointer, from, to);
    expect((offset + pointer) / from).toBeCloseTo((next + pointer) / to);
  });

  it('does not scroll when the zoom does not change', () => {
    expect(scrollOffsetAfterZoom(40, 25, 100, 100)).toBeCloseTo(40);
  });

  it('keeps the start of the content under a pointer at the start of the view', () => {
    expect(scrollOffsetAfterZoom(0, 0, 50, 100)).toBe(0);
  });

  it('scrolls further when zooming in at the end of the view', () => {
    expect(scrollOffsetAfterZoom(0, 400, 100, 200)).toBe(400);
  });
});

describe('fitting the whole chain', () => {
  const view = { width: 800, height: 600 };

  it('picks the largest step at which the chain fits, measured at the zoom it is at', () => {
    expect(fitZoom({ width: 1600, height: 600 }, view, 100)).toBe(50);
    expect(fitZoom({ width: 800, height: 1200 }, view, 100)).toBe(50);
    expect(fitZoom({ width: 800, height: 600 }, view, 100)).toBe(100);
  });

  it('measures a chain seen at another zoom as it is at 100 percent', () => {
    expect(fitZoom({ width: 800, height: 1200 }, view, 100)).toBe(50);
    expect(fitZoom({ width: 400, height: 600 }, view, 50)).toBe(50);
    expect(fitZoom({ width: 3200, height: 2400 }, view, 200)).toBe(50);
  });

  it('never enlarges past 100 percent', () => {
    expect(fitZoom({ width: 100, height: 100 }, view, 100)).toBe(100);
  });

  it('never goes below 20 percent', () => {
    expect(fitZoom({ width: 100000, height: 100000 }, view, 100)).toBe(20);
  });

  it('rounds down to a step, so it still fits', () => {
    expect(fitZoom({ width: 1000, height: 100 }, view, 100)).toBe(80);
  });

  it('does not put a chain that fits exactly one step lower for the rounding of the divisions', () => {
    // 93.6 / (20.8 / 0.2) * 100 is 89.99999999999999 in floating point, but the chain fits at 90.
    expect(fitZoom({ width: 20.8, height: 10 }, { width: 93.6, height: 1000 }, 20)).toBe(90);
  });

  it('gives the default for a chain that has no size yet', () => {
    expect(fitZoom({ width: 0, height: 0 }, view, 100)).toBe(100);
  });
});
