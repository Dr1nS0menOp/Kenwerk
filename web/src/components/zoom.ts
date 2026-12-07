// SPDX-License-Identifier: Apache-2.0
// The sums behind zooming a canvas (PLT-140, PLT-167): the steps, what a turn of the wheel or a
// pinch is worth, where the picture must scroll so the point under the pointer stays under it,
// and the step at which a whole chain fits. Pure, so each is tested without a screen.

/** The steps are classes of the design sheet, so every value is a multiple of the step. */
export const ZOOM_MIN = 20;
export const ZOOM_MAX = 200;
export const ZOOM_STEP = 10;
export const DEFAULT_ZOOM = 100;
/** Fit never enlarges: a short chain stays at its size. */
const FIT_MAX = 100;
/** Absorbs the rounding of the divisions, so a chain that fits exactly is not put a step lower. */
const FIT_ROUNDING = 1e-6;

/** A zoom in percent, always one of the steps from ZOOM_MIN to ZOOM_MAX. */
export type Zoom = number;

/** The nearest step that exists; a value that is no number gives the default. */
export function clampZoom(value: number): Zoom {
  if (!Number.isFinite(value)) return DEFAULT_ZOOM;
  const stepped = Math.round(value / ZOOM_STEP) * ZOOM_STEP;
  return Math.min(Math.max(stepped, ZOOM_MIN), ZOOM_MAX);
}

/** The next step out (-1) or in (+1), never past the first or the last. */
export function nextZoom(zoom: Zoom, direction: -1 | 1): Zoom {
  return clampZoom(zoom + direction * ZOOM_STEP);
}

/** How many steps a turn of the wheel is worth, and what is left over for the next one. */
export interface WheelSteps {
  /** Positive zooms in. */
  steps: number;
  carry: number;
}

/** A plain wheel turns in notches of about this many pixels; a notch is one or two steps. */
const WHEEL_STEP_PX = 50;
/** A pinch on a touchpad arrives as small deltas, so each step needs far less. */
const PINCH_STEP_PX = 5;
/** What a line and a page of a wheel are worth in pixels, as the browsers define them. */
const LINE_PX = 33;
const PAGE_PX = 800;

interface WheelTurn {
  deltaY: number;
  deltaMode: number;
  ctrlKey: boolean;
}

function pixelsOf({ deltaY, deltaMode }: WheelTurn): number {
  if (deltaMode === 1) return deltaY * LINE_PX;
  if (deltaMode === 2) return deltaY * PAGE_PX;
  return deltaY;
}

/**
 * Adds a turn to what was carried over. A touchpad sends many small turns, so one swipe does not
 * run from the smallest zoom to the largest; scrolling away from the user zooms out.
 */
export function wheelSteps(carry: number, turn: WheelTurn): WheelSteps {
  const unit = turn.ctrlKey ? PINCH_STEP_PX : WHEEL_STEP_PX;
  const total = carry - pixelsOf(turn);
  // Truncating a small negative number gives -0, which is no step but is not equal to 0 either.
  const steps = Math.trunc(total / unit) || 0;
  return { steps, carry: total - steps * unit };
}

/** The zoom of a pinch of two fingers: the distance now over the distance at the start. */
export function pinchZoom(startZoom: Zoom, startDistance: number, distance: number): Zoom {
  if (!(startDistance > 0) || !(distance > 0)) return startZoom;
  return clampZoom((startZoom * distance) / startDistance);
}

/**
 * Where a picture must be scrolled along one axis so the point under the pointer stays under it
 * when the zoom changes. The offset is from the start of the content to the start of the view,
 * and the pointer is measured from the start of the view.
 */
export function scrollOffsetAfterZoom(offset: number, pointer: number, from: Zoom, to: Zoom): number {
  return ((offset + pointer) / from) * to - pointer;
}

/** The size of something on the screen, in pixels. */
export interface Size {
  width: number;
  height: number;
}

/**
 * The largest step, at most 100, at which the whole chain fits in the view. The chain was
 * measured at the zoom it is at now.
 */
export function fitZoom(chain: Size, view: Size, current: Zoom): Zoom {
  if (!(chain.width > 0) || !(chain.height > 0)) return DEFAULT_ZOOM;
  const unit = current / 100;
  const natural = { width: chain.width / unit, height: chain.height / unit };
  const percent = Math.min((view.width / natural.width) * 100, (view.height / natural.height) * 100);
  const floored = Math.floor((percent + FIT_ROUNDING) / ZOOM_STEP) * ZOOM_STEP;
  return Math.min(Math.max(floored, ZOOM_MIN), FIT_MAX);
}
