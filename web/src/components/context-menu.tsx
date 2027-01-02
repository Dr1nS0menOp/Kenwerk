// SPDX-License-Identifier: Apache-2.0
// A menu that opens at a point of the screen instead of under a button: for the menu key, Shift
// F10, a right click and a press and hold on a touch screen. It looks and moves as `Menu` does.
import { useEffect, useLayoutEffect, useRef, type KeyboardEvent, type ReactNode } from 'react';
import { ENABLED_ITEMS, itemForKey, itemsOf } from './menu';
import { isMenuLetter } from './plain-keys';

const EDGE_GAP_PX = 4;

/** A point of the screen, in the pixels that pointer events give. */
export interface ScreenPoint {
  x: number;
  y: number;
}

/** Keeps a list of a given size, put at a point, on the screen. */
function keptOnScreen(at: ScreenPoint, size: { width: number; height: number }): ScreenPoint {
  const x = Math.min(at.x, window.innerWidth - size.width - EDGE_GAP_PX);
  const y = Math.min(at.y, window.innerHeight - size.height - EDGE_GAP_PX);
  return { x: Math.max(x, EDGE_GAP_PX), y: Math.max(y, EDGE_GAP_PX) };
}

export function ContextMenu({
  label,
  at,
  onClose,
  children,
}: {
  label: string;
  at: ScreenPoint;
  /** Runs when the menu shuts, by Escape, by Tab, by a click outside, or by choosing an entry. */
  onClose: () => void;
  children: ReactNode;
}) {
  const list = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  useEffect(() => {
    close.current = onClose;
  });

  useLayoutEffect(() => {
    const element = list.current;
    if (!element) return;
    const place = keptOnScreen(at, { width: element.offsetWidth, height: element.offsetHeight });
    element.style.left = `${place.x}px`;
    element.style.top = `${place.y}px`;
    element.querySelector<HTMLElement>(ENABLED_ITEMS)?.focus();
  }, [at]);

  useEffect(() => {
    // A fixed list would stay behind while the page moves under it.
    const shut = () => close.current();
    // A pointer press, not a mouse press: a tap on a touch screen follows its own release with mouse
    // events of its own, which must not close a menu that the release has just opened.
    const outside = (e: PointerEvent) => {
      if (!list.current?.contains(e.target as Node)) shut();
    };
    document.addEventListener('pointerdown', outside);
    window.addEventListener('scroll', shut, { capture: true, passive: true });
    window.addEventListener('resize', shut);
    return () => {
      document.removeEventListener('pointerdown', outside);
      window.removeEventListener('scroll', shut, { capture: true });
      window.removeEventListener('resize', shut);
    };
  }, []);

  const keys = (e: KeyboardEvent) => {
    if (e.key === 'Escape' || e.key === 'Tab') {
      e.preventDefault();
      onClose();
      return;
    }
    const items = itemsOf(list.current);
    const target = itemForKey(e.key, items, items.indexOf(document.activeElement as HTMLElement));
    if (isMenuLetter(e.nativeEvent, (e.target as Element).getAttribute('role'))) e.preventDefault();
    if (!target) return;
    e.preventDefault();
    target.focus();
  };

  return (
    <div
      ref={list}
      role="menu"
      aria-label={label}
      className="menu-list floating"
      onKeyDown={keys}
      onClick={onClose}
      onContextMenu={(e) => e.preventDefault()}
    >
      {children}
    </div>
  );
}
