// SPDX-License-Identifier: Apache-2.0
// Looking at the chain (PLT-167): zooming with the wheel and with a pinch around the pointer,
// Fit, moving the canvas by dragging its empty part, and the keys of the canvas. The sums are in
// `components/zoom.ts`; this hooks them to the screen.
import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
  type RefObject,
} from 'react';
import {
  clampZoom,
  DEFAULT_ZOOM,
  fitZoom,
  nextZoom,
  pinchZoom,
  scrollOffsetAfterZoom,
  wheelSteps,
  type Zoom,
} from '../../components/zoom';

/** Where the picture was looking when a zoom started, so the same point can stay under the pointer. */
interface Anchor {
  offset: { x: number; y: number };
  pointer: { x: number; y: number };
  from: Zoom;
}

/** What a press of an interactive thing inside the canvas must not start: a move of the canvas. */
const OWN_PRESS = 'button, a, input, select, textarea, [role="menu"], .zoom-control';

function isRightToLeft(element: HTMLElement): boolean {
  return getComputedStyle(element).direction === 'rtl';
}

/** How far the view is scrolled from the start of the content on the horizontal axis, also for right to left. */
function horizontalOffset(canvas: HTMLElement): number {
  return isRightToLeft(canvas)
    ? canvas.scrollLeft + (canvas.scrollWidth - canvas.clientWidth)
    : canvas.scrollLeft;
}

function setHorizontalOffset(canvas: HTMLElement, offset: number) {
  canvas.scrollLeft = isRightToLeft(canvas) ? offset - (canvas.scrollWidth - canvas.clientWidth) : offset;
}

/** The size the whole chain takes at the zoom it is at, from its cards and the room around them. */
function chainSize(content: HTMLElement, zoom: Zoom): { width: number; height: number } {
  const cards = Array.from(content.querySelectorAll<HTMLElement>('.step-card'), (c) =>
    c.getBoundingClientRect(),
  );
  const steps = Array.from(content.querySelectorAll<HTMLElement>('.chain-step'), (s) =>
    s.getBoundingClientRect(),
  );
  const first = steps[0];
  const last = steps[steps.length - 1];
  if (!first || !last || cards.length === 0) return { width: 0, height: 0 };
  const style = getComputedStyle(content);
  // The padding is read as written in the sheet, so what the zoom makes of it is added here.
  const around = (...sides: string[]) =>
    sides.reduce((sum, side) => sum + parseFloat(style.getPropertyValue(side)), 0) * (zoom / DEFAULT_ZOOM);
  const left = Math.min(...cards.map((c) => c.left));
  const right = Math.max(...cards.map((c) => c.right));
  return {
    width: right - left + around('padding-inline-start', 'padding-inline-end'),
    height: last.bottom - first.top + around('padding-block-start', 'padding-block-end'),
  };
}

interface Pinch {
  startZoom: Zoom;
  startDistance: number;
}

export function useCanvasControls(
  canvas: RefObject<HTMLDivElement | null>,
  content: RefObject<HTMLDivElement | null>,
) {
  const [zoom, setZoom] = useState<Zoom>(DEFAULT_ZOOM);
  const current = useRef<Zoom>(DEFAULT_ZOOM);
  const anchor = useRef<Anchor | null>(null);
  const carry = useRef(0);
  const touches = useRef(new Map<number, { x: number; y: number }>());
  const pinch = useRef<Pinch | null>(null);
  const panning = useRef<{ x: number; y: number; left: number; top: number } | null>(null);

  /** Zooms to a step. The point of the picture under `at` (the middle when it is not given) stays there. */
  const zoomTo = (next: Zoom, at?: { x: number; y: number }) => {
    const view = canvas.current;
    if (!view || next === current.current) return;
    if (anchor.current === null) {
      const box = view.getBoundingClientRect();
      const pointer = at
        ? { x: at.x - box.left, y: at.y - box.top }
        : { x: view.clientWidth / 2, y: view.clientHeight / 2 };
      anchor.current = {
        offset: { x: horizontalOffset(view), y: view.scrollTop },
        pointer,
        from: current.current,
      };
    }
    current.current = next;
    setZoom(next);
  };

  // After the class of the new zoom is on, the picture is scrolled so the anchor stays under the pointer.
  useLayoutEffect(() => {
    const view = canvas.current;
    const kept = anchor.current;
    anchor.current = null;
    if (!view || !kept) return;
    setHorizontalOffset(view, scrollOffsetAfterZoom(kept.offset.x, kept.pointer.x, kept.from, zoom));
    view.scrollTop = scrollOffsetAfterZoom(kept.offset.y, kept.pointer.y, kept.from, zoom);
  }, [zoom, canvas]);

  // A wheel listener has to be able to stop the page from scrolling or zooming itself, which a
  // listener of React cannot: React registers it as passive.
  useEffect(() => {
    const view = canvas.current;
    if (!view) return;
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      const turned = wheelSteps(carry.current, e);
      carry.current = turned.carry;
      if (turned.steps !== 0)
        zoomTo(clampZoom(current.current + turned.steps * 10), { x: e.clientX, y: e.clientY });
    };
    view.addEventListener('wheel', wheel, { passive: false });
    return () => view.removeEventListener('wheel', wheel);
  }, [canvas]);

  const fit = () => {
    const view = canvas.current;
    const picture = content.current;
    if (!view || !picture) return;
    const size = chainSize(picture, current.current);
    const next = fitZoom(size, { width: view.clientWidth, height: view.clientHeight }, current.current);
    if (next === current.current) {
      view.scrollTop = 0;
      setHorizontalOffset(view, 0);
      return;
    }
    // The whole chain is shown from its start, not around a point.
    anchor.current = { offset: { x: 0, y: 0 }, pointer: { x: 0, y: 0 }, from: current.current };
    zoomTo(next);
  };

  const pointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (e.pointerType === 'touch') {
      touches.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
      if (touches.current.size === 2) startPinch();
      return;
    }
    if (e.button !== 0 || (e.target as Element).closest(OWN_PRESS)) return;
    const view = e.currentTarget;
    view.setPointerCapture(e.pointerId);
    panning.current = { x: e.clientX, y: e.clientY, left: view.scrollLeft, top: view.scrollTop };
  };

  const startPinch = () => {
    const [a, b] = [...touches.current.values()];
    if (!a || !b) return;
    pinch.current = { startZoom: current.current, startDistance: Math.hypot(a.x - b.x, a.y - b.y) };
  };

  const pointerMove = (e: PointerEvent<HTMLDivElement>) => {
    const held = touches.current.get(e.pointerId);
    if (held) {
      held.x = e.clientX;
      held.y = e.clientY;
      const [a, b] = [...touches.current.values()];
      if (pinch.current && a && b) {
        const middle = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
        zoomTo(
          pinchZoom(pinch.current.startZoom, pinch.current.startDistance, Math.hypot(a.x - b.x, a.y - b.y)),
          middle,
        );
      }
      return;
    }
    const start = panning.current;
    if (!start) return;
    e.currentTarget.scrollLeft = start.left - (e.clientX - start.x);
    e.currentTarget.scrollTop = start.top - (e.clientY - start.y);
  };

  const pointerEnd = (e: PointerEvent<HTMLDivElement>) => {
    touches.current.delete(e.pointerId);
    if (touches.current.size < 2) pinch.current = null;
    panning.current = null;
  };

  const keyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    // Only while the canvas itself has the focus: on a card these keys stay the browser's own.
    if (e.target !== e.currentTarget || !(e.ctrlKey || e.metaKey)) return;
    const next =
      e.key === '+' || e.key === '='
        ? nextZoom(current.current, 1)
        : e.key === '-'
          ? nextZoom(current.current, -1)
          : e.key === '0'
            ? DEFAULT_ZOOM
            : null;
    if (next === null) return;
    e.preventDefault();
    zoomTo(next);
  };

  return {
    zoom,
    zoomTo,
    fit,
    handlers: {
      onPointerDown: pointerDown,
      onPointerMove: pointerMove,
      onPointerUp: pointerEnd,
      onPointerCancel: pointerEnd,
      onKeyDown: keyDown,
    },
  };
}
