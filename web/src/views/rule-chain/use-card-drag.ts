// SPDX-License-Identifier: Apache-2.0
// Dragging a card to another place in the chain (PLT-166), on pointer events so a mouse, a pen and
// a finger all work, with no library (spec 121, D6). Where a card may go is decided by the pure
// `dropRefusal` of the model; this only follows the pointer. Move up, Move down and the keys do
// the same without dragging (WCAG 2.5.7).
//
// A mouse or a pen lifts a card by moving it a few pixels. A finger lifts it by pressing and
// holding, so that a finger that moves over a card still scrolls the canvas; letting go of a
// card that was held but not moved opens the menu of the card instead.
import { useEffect, useLayoutEffect, useRef, useState, type PointerEvent, type RefObject } from 'react';
import { useTranslation } from 'react-i18next';
import type { ScreenPoint } from '../../components/context-menu';
import { armOf, isForEach, placeOf, type Card, type Chain, type Depth } from './chain-model';
import { dropRefusal, dropSlot, moveTo, slotDepth, type Beside, type DropRefusal } from './chain-moves';
import { titleKey } from './sentences';

const DRAG_START_PX = 5;
const HOLD_MS = 400;
const HOLD_SLOP_PX = 10;
const EDGE_ZONE_PX = 40;
const EDGE_SCROLL_PX = 14;
const EDGE_TICK_MS = 30;
const GHOST_OFFSET_PX = 12;
/** How long after a drag a click on the same card is still the end of that drag. */
const DRAG_CLICK_MS = 400;

/** Where a lifted card would land, for the line between two cards. */
export interface Drop {
  from: number;
  slot: number;
  /** Whether the card would join the arm of the For each step above the slot, or stay on the main line. */
  depth: Depth;
  refusal: DropRefusal | null;
}

/** Where a lifted card would land: the slot, whether inside an arm, and why not if it may not. */
type Aim = Pick<Drop, 'slot' | 'depth' | 'refusal'>;

interface Session {
  pointerId: number;
  pointerType: string;
  index: number;
  element: HTMLElement;
  start: ScreenPoint;
  last: ScreenPoint;
  slot: number;
  depth: Depth;
  lifted: boolean;
  moved: boolean;
  /** Escape was pressed: the card is back, and the rest of the press does nothing. */
  cancelled: boolean;
  hold: number | undefined;
  edge: number | undefined;
  stop: AbortController;
}

interface Options {
  chain: Chain;
  canvas: RefObject<HTMLElement | null>;
  list: RefObject<HTMLElement | null>;
  ghost: RefObject<HTMLElement | null>;
  onDrop: (from: number, slot: number, depth: Depth) => void;
  onSay: (words: string) => void;
  onMenu: (index: number, at: ScreenPoint) => void;
}

/** The slot under a height of the screen, from where the cards are. */
function slotUnder(list: HTMLElement | null, y: number): number {
  const middles = Array.from(list?.querySelectorAll<HTMLElement>('[data-card]') ?? [], (card) => {
    const box = card.getBoundingClientRect();
    return box.top + box.height / 2;
  });
  return dropSlot(middles, y);
}

/**
 * Whether the pointer is over the arm of the For each step that the card above a slot belongs to,
 * judged from the side the arm is indented from. Only the gaps that end an arm need it.
 */
function besideAt(list: HTMLElement | null, chain: Chain, slot: number, x: number): Beside {
  const above = chain.cards[slot - 1];
  const arm = above && (isForEach(above) ? above.key : armOf(above));
  const head = arm ? list?.querySelector<HTMLElement>(`[data-arm-box="${arm}"]`) : null;
  if (!list || !head) return 'line';
  const box = head.getBoundingClientRect();
  const inArm = getComputedStyle(list).direction === 'rtl' ? x <= box.right : x >= box.left;
  return inArm ? 'arm' : 'line';
}

function isInside(element: HTMLElement | null, at: ScreenPoint): boolean {
  if (!element) return false;
  const box = element.getBoundingClientRect();
  return at.x >= box.left && at.x <= box.right && at.y >= box.top && at.y <= box.bottom;
}

/** How far the canvas scrolls while the pointer stands near its top or bottom edge. */
function edgeScroll(canvas: HTMLElement | null, y: number): number {
  if (!canvas) return 0;
  const box = canvas.getBoundingClientRect();
  if (y < box.top + EDGE_ZONE_PX) return -EDGE_SCROLL_PX;
  if (y > box.bottom - EDGE_ZONE_PX) return EDGE_SCROLL_PX;
  return 0;
}

/** The copy of the card that follows the pointer is placed by the DOM: a style attribute is not allowed. */
function placeGhost(ghost: HTMLElement | null, at: ScreenPoint) {
  if (!ghost) return;
  const x = at.x + GHOST_OFFSET_PX;
  const inline = getComputedStyle(ghost).direction === 'rtl' ? window.innerWidth - x : x;
  ghost.style.insetInlineStart = `${inline}px`;
  ghost.style.insetBlockStart = `${at.y + GHOST_OFFSET_PX}px`;
}

export function useCardDrag({ chain, canvas, list, ghost, onDrop, onSay, onMenu }: Options) {
  const { t } = useTranslation();
  const [drop, setDrop] = useState<Drop | null>(null);
  const session = useRef<Session | null>(null);
  // The card a drag ended on and when: the click that follows it must not select. Never 0 for the time:
  // the clock starts when the page loads, so a click in its first 400 ms would count as the end of a drag.
  const lastDrag = useRef({ key: '', at: Number.NEGATIVE_INFINITY });
  const lastPointer = useRef('mouse');
  // The listeners below live as long as one press, so they read what is current from here.
  const latest = useRef({ chain, onDrop, onSay, onMenu, t });
  useEffect(() => {
    latest.current = { chain, onDrop, onSay, onMenu, t };
  });

  const say = (words: string) => latest.current.onSay(words);
  const titleOf = (card: Card | undefined) => (card ? latest.current.t(titleKey(card)) : '');

  const wordsFor = (index: number, aim: Aim): string => {
    const { chain: now } = latest.current;
    const title = titleOf(now.cards[index]);
    if (aim.refusal) return latest.current.t(`ruleChain.drop_${aim.refusal}`, { title });
    const moved = moveTo(now, index, aim.slot, aim.depth);
    const { place, of } = placeOf(moved.chain, moved.index);
    const key = aim.depth === 'arm' ? 'ruleChain.dropIntoArm' : 'ruleChain.dropAt';
    return latest.current.t(key, { title, place, of });
  };

  /** Where a card put down at a point of the screen would land, and whether it may. */
  const aimAt = (index: number, at: ScreenPoint): Aim => {
    const { chain: now } = latest.current;
    const slot = slotUnder(list.current, at.y);
    const depth = slotDepth(now, index, slot, besideAt(list.current, now, slot, at.x));
    return { slot, depth, refusal: dropRefusal(now, index, slot, depth) };
  };

  /** Follows the pointer: the copy of the card, the slot under it, and the line that shows it. */
  const follow = (s: Session) => {
    placeGhost(ghost.current, s.last);
    const aim = aimAt(s.index, s.last);
    setDrop((before) =>
      before && before.slot === aim.slot && before.depth === aim.depth && before.refusal === aim.refusal
        ? before
        : { from: s.index, ...aim },
    );
    if (aim.slot !== s.slot || aim.depth !== s.depth) {
      s.slot = aim.slot;
      s.depth = aim.depth;
      say(wordsFor(s.index, aim));
    }
  };

  const lift = (s: Session) => {
    s.lifted = true;
    try {
      s.element.setPointerCapture(s.pointerId);
    } catch {
      // The pointer is already gone, as when a finger lifted at the same moment; the press ends itself.
    }
    s.edge = window.setInterval(() => {
      const by = edgeScroll(canvas.current, s.last.y);
      if (by === 0 || s.cancelled || !canvas.current) return;
      canvas.current.scrollTop += by;
      follow(s);
    }, EDGE_TICK_MS);
    follow(s);
  };

  const finish = (s: Session) => {
    window.clearTimeout(s.hold);
    window.clearInterval(s.edge);
    s.stop.abort();
    session.current = null;
    setDrop(null);
  };

  const putBack = (s: Session) => {
    s.cancelled = true;
    window.clearInterval(s.edge);
    setDrop(null);
    say(latest.current.t('ruleChain.droppedBack', { title: titleOf(latest.current.chain.cards[s.index]) }));
  };

  const onMove = (e: globalThis.PointerEvent) => {
    const s = session.current;
    if (!s || e.pointerId !== s.pointerId || s.cancelled) return;
    s.last = { x: e.clientX, y: e.clientY };
    const away = Math.hypot(s.last.x - s.start.x, s.last.y - s.start.y);
    if (!s.lifted) {
      // A finger that moves before it was held is scrolling the canvas, and this press is not ours.
      if (s.pointerType === 'touch') {
        if (away > HOLD_SLOP_PX) finish(s);
        return;
      }
      if (away < DRAG_START_PX) return;
      lift(s);
      s.moved = true;
      return;
    }
    s.moved = s.moved || away > HOLD_SLOP_PX;
    follow(s);
  };

  const onEnd = (e: globalThis.PointerEvent) => {
    const s = session.current;
    if (!s || e.pointerId !== s.pointerId) return;
    const at = { x: e.clientX, y: e.clientY };
    const { lifted, cancelled, moved, index } = s;
    const { slot, depth, refusal } = aimAt(index, at);
    const gone = e.type === 'pointercancel';
    finish(s);
    if (!lifted) return;
    // The key, not the place: a drop moves the card, and the click arrives at its new place.
    lastDrag.current = { key: latest.current.chain.cards[index]?.key ?? '', at: performance.now() };
    if (cancelled) return;
    if (!moved && s.pointerType === 'touch' && !gone) latest.current.onMenu(index, at);
    else if (gone || refusal || !isInside(canvas.current, at)) {
      say(latest.current.t('ruleChain.droppedBack', { title: titleOf(latest.current.chain.cards[index]) }));
    } else latest.current.onDrop(index, slot, depth);
  };

  const onKey = (e: KeyboardEvent) => {
    const s = session.current;
    if (!s || !s.lifted || s.cancelled || e.key !== 'Escape') return;
    e.preventDefault();
    putBack(s);
  };

  const holdScroll = (e: TouchEvent) => {
    // Once a card is held, moving the finger moves the card and never the canvas.
    if (session.current?.lifted && e.cancelable) e.preventDefault();
  };

  const press = (index: number) => (e: PointerEvent<HTMLElement>) => {
    lastPointer.current = e.pointerType;
    const card = latest.current.chain.cards[index];
    const own = e.pointerType !== 'mouse' || e.button === 0;
    if (!card || card.kind === 'trigger' || !e.isPrimary || !own || session.current) return;
    const stop = new AbortController();
    const at = { x: e.clientX, y: e.clientY };
    const s: Session = {
      pointerId: e.pointerId,
      pointerType: e.pointerType,
      index,
      element: e.currentTarget,
      start: at,
      last: at,
      slot: -1,
      depth: 'top',
      lifted: false,
      moved: false,
      cancelled: false,
      hold: undefined,
      edge: undefined,
      stop,
    };
    session.current = s;
    window.addEventListener('pointermove', onMove, { signal: stop.signal });
    window.addEventListener('pointerup', onEnd, { signal: stop.signal });
    window.addEventListener('pointercancel', onEnd, { signal: stop.signal });
    window.addEventListener('keydown', onKey, { signal: stop.signal });
    window.addEventListener('touchmove', holdScroll, { signal: stop.signal, passive: false });
    if (e.pointerType === 'touch') s.hold = window.setTimeout(() => lift(s), HOLD_MS);
  };

  // Leaving the screen in the middle of a press must not leave listeners or a timer behind.
  useEffect(
    () => () => {
      const s = session.current;
      if (s) finish(s);
    },
    [],
  );

  // The copy that follows the pointer is drawn after the first move; this puts it at the pointer at once.
  useLayoutEffect(() => {
    if (drop && session.current) placeGhost(ghost.current, session.current.last);
  }, [drop, ghost]);

  return {
    drop,
    press,
    /** Whether a click on this card is the end of a drag that began on it, which must not also select it. */
    isEndOfDrag: (key: string) =>
      lastDrag.current.key === key && performance.now() - lastDrag.current.at < DRAG_CLICK_MS,
    /** Whether the last pointer was a finger, whose long press is the hold of a drag, not a right click. */
    wasTouch: () => lastPointer.current === 'touch',
  };
}
