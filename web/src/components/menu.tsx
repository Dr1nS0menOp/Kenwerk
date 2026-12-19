// SPDX-License-Identifier: Apache-2.0
// Spike of wave UI0 (spec 123): Menu and MenuSub on Base UI's Menu, with the same props. Entries
// outside such a menu, as in ContextMenu, keep the plain elements they had.
import { DirectionProvider } from '@base-ui/react/direction-provider';
import { Menu as BaseMenu } from '@base-ui/react/menu';
import {
  createContext,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type AnchorHTMLAttributes,
  type ButtonHTMLAttributes,
  type PointerEvent,
  type ReactNode,
} from 'react';
import { Link } from '../router';
import { IconChevronRight } from './icons';

const SUB_ARROW_SIZE = 16;

export const ENABLED_ITEMS = '[role^=menuitem]:not(:disabled)';
const FLOATING_GAP_PX = 4;
/** How far a sub-menu that has no room beside its menu moves in, so both stay readable. */
const SUBMENU_INDENT_PX = 24;

/** Inside a menu built on Base UI: whether choosing an entry leaves it open, and where lists go. */
interface BaseMenuSettings {
  keepOpen: boolean;
  container: HTMLElement | null;
}
const BaseMenuContext = createContext<BaseMenuSettings | null>(null);

/** The edges of something on the screen, as `getBoundingClientRect` gives them. */
export interface ScreenBox {
  top: number;
  bottom: number;
  left: number;
  right: number;
}

/**
 * Where a sub-menu goes: beside its entry on the end side, else on the start side, else over
 * the menu a little lower and further in, as on a phone. It always stays on the screen.
 */
export function submenuPlace(
  entry: ScreenBox,
  size: { width: number; height: number },
  room: { width: number; height: number },
  rtl: boolean,
): { top: number; left: number } {
  const after = entry.right + FLOATING_GAP_PX;
  const before = entry.left - FLOATING_GAP_PX - size.width;
  const fitsAfter = after + size.width <= room.width - FLOATING_GAP_PX;
  const fitsBefore = before >= FLOATING_GAP_PX;
  const sides = rtl ? [fitsBefore && before, fitsAfter && after] : [fitsAfter && after, fitsBefore && before];
  const beside = sides.find((left): left is number => typeof left === 'number');
  const lowest = room.height - size.height - FLOATING_GAP_PX;
  if (beside !== undefined) {
    return { top: Math.max(FLOATING_GAP_PX, Math.min(entry.top, lowest)), left: beside };
  }
  const inward = rtl ? entry.right - SUBMENU_INDENT_PX - size.width : entry.left + SUBMENU_INDENT_PX;
  return {
    top: Math.max(FLOATING_GAP_PX, Math.min(entry.bottom, lowest)),
    left: Math.max(FLOATING_GAP_PX, Math.min(inward, room.width - size.width - FLOATING_GAP_PX)),
  };
}

/** Whether an entry stands elsewhere on the screen than where its sub-menu was placed beside it. */
export function entryMoved(placed: ScreenBox, now: ScreenBox): boolean {
  return placed.top !== now.top || placed.left !== now.left;
}

/** The entries of one list, without those of a sub-menu inside it. */
export function itemsOf(list: Element | null): HTMLElement[] {
  if (!list) return [];
  return Array.from(list.querySelectorAll<HTMLElement>(ENABLED_ITEMS)).filter(
    (item) => item.closest('[role=menu]') === list,
  );
}

function isRightToLeft(element: Element): boolean {
  return getComputedStyle(element).direction === 'rtl';
}

/** Moves the focus to the first entry of a list, unless it is on an entry of it already. */
function focusFirstEntry(list: Element | null) {
  if (!list) return;
  const items = itemsOf(list);
  if (items.includes(document.activeElement as HTMLElement)) return;
  items[0]?.focus({ preventScroll: true });
}
/** The bars that stay in place while the page, and any menu in it, slides under them. */
export const FIXED_BARS = '.top, .account-bar, .edit-bar, .toolbar, .find-bar';

/**
 * How far a menu moves sideways to stay inside the window: on a phone, and in right-to-left,
 * a menu that hangs from its button's end can run past an edge.
 */
export function sidewaysShift(left: number, right: number, windowWidth: number): number {
  if (right > windowWidth - FLOATING_GAP_PX)
    return Math.max(FLOATING_GAP_PX - left, windowWidth - FLOATING_GAP_PX - right);
  if (left < FLOATING_GAP_PX) return FLOATING_GAP_PX - left;
  return 0;
}

/** The item a key leads to: arrows, Home, End, or the next item that starts with a letter. */
export function itemForKey(key: string, items: HTMLElement[], at: number): HTMLElement | undefined {
  if (key === 'ArrowDown') return items[(at + 1) % items.length];
  if (key === 'ArrowUp') return items[(at - 1 + items.length) % items.length];
  if (key === 'Home') return items[0];
  if (key === 'End') return items[items.length - 1];
  if (key.length !== 1) return undefined;
  const after = [...items.slice(at + 1), ...items.slice(0, at + 1)];
  return after.find((item) => item.textContent?.trim().toLowerCase().startsWith(key.toLowerCase()));
}

/**
 * A dropdown menu on Base UI's Menu: arrows, Home, End and letters move, Escape and Tab close. Its
 * list is put inside the menu's own box rather than at the end of the page, so the style rules
 * that place a menu by where it stands keep working.
 */
export function Menu({
  label,
  trigger,
  className,
  children,
  align = 'end',
  floating,
  opensOnDrag,
  tabIndex,
  keepOpen,
  onLeave,
}: {
  label: string;
  trigger: ReactNode;
  className?: string;
  children: ReactNode;
  align?: 'start' | 'end';
  /** For a menu inside a scrolling area, which would otherwise be cut off. */
  floating?: boolean;
  /** Holding a dragged item of this type over the button opens the menu. */
  opensOnDrag?: string;
  /** For a menu in a list with roving focus, where only one row is a Tab stop. */
  tabIndex?: number;
  /** For a menu of actions that are often repeated, such as adding three rows. */
  keepOpen?: boolean;
  /** Runs when Escape leaves the menu, for what should get the focus back. */
  onLeave?: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [root, setRoot] = useState<HTMLDivElement | null>(null);
  const direction = root && isRightToLeft(root) ? 'rtl' : 'ltr';

  useEffect(() => {
    if (!open || !root) return;
    // Base UI focuses the list itself when a pointer opens it; our menus always start on the
    // first entry, as the keyboard tests expect.
    const frame = requestAnimationFrame(() => focusFirstEntry(root.querySelector('[role=menu]')));
    return () => cancelAnimationFrame(frame);
  }, [open, root]);

  return (
    <div className="menu" ref={setRoot}>
      <DirectionProvider direction={direction}>
        <BaseMenu.Root
          open={open}
          modal={false}
          onOpenChange={(next, details) => {
            setOpen(next);
            if (!next && details.reason === 'escape-key') onLeave?.();
          }}
        >
          <BaseMenu.Trigger
            className={className ?? 'icon'}
            tabIndex={tabIndex}
            aria-label={label}
            title={label}
            onDragEnter={(e) => {
              if (opensOnDrag && e.dataTransfer.types.includes(opensOnDrag)) setOpen(true);
            }}
          >
            {trigger}
          </BaseMenu.Trigger>
          <BaseMenu.Portal container={root}>
            <BaseMenu.Positioner
              className="menu-positioner"
              side="bottom"
              align={floating ? 'start' : align}
              sideOffset={FLOATING_GAP_PX}
              collisionPadding={FLOATING_GAP_PX}
              positionMethod={floating ? 'fixed' : 'absolute'}
            >
              <BaseMenu.Popup
                aria-label={label}
                className={floating ? 'menu-list floating' : `menu-list ${align}`}
                onDrop={() => setOpen(false)}
              >
                <BaseMenuContext.Provider value={{ keepOpen: keepOpen ?? false, container: root }}>
                  {children}
                </BaseMenuContext.Provider>
              </BaseMenu.Popup>
            </BaseMenu.Positioner>
          </BaseMenu.Portal>
        </BaseMenu.Root>
      </DirectionProvider>
    </div>
  );
}

export function MenuItem({ children, ...rest }: ButtonHTMLAttributes<HTMLButtonElement>) {
  const settings = useContext(BaseMenuContext);
  if (!settings) {
    return (
      <button type="button" role="menuitem" {...rest}>
        {children}
      </button>
    );
  }
  return (
    <BaseMenu.Item
      closeOnClick={!settings.keepOpen}
      disabled={rest.disabled}
      render={<button type="button" {...rest} />}
    >
      {children}
    </BaseMenu.Item>
  );
}

export function MenuLink({
  href,
  children,
  ...rest
}: AnchorHTMLAttributes<HTMLAnchorElement> & { href: string }) {
  const settings = useContext(BaseMenuContext);
  if (!settings) {
    return (
      <Link href={href} role="menuitem" {...rest}>
        {children}
      </Link>
    );
  }
  return (
    <BaseMenu.Item closeOnClick render={<Link href={href} {...rest} />}>
      {children}
    </BaseMenu.Item>
  );
}

/** A file the browser downloads, which the client-side router must leave alone. */
export function MenuDownload({
  href,
  children,
  ...rest
}: AnchorHTMLAttributes<HTMLAnchorElement> & { href: string }) {
  const settings = useContext(BaseMenuContext);
  if (!settings) {
    return (
      <a href={href} role="menuitem" {...rest}>
        {children}
      </a>
    );
  }
  return (
    <BaseMenu.LinkItem href={href} {...rest}>
      {children}
    </BaseMenu.LinkItem>
  );
}

export function MenuSeparator() {
  return <div role="separator" className="menu-separator" />;
}

/**
 * An entry that opens a sub-menu. Resting the pointer on it shows the sub-menu; a click, Enter,
 * Space or the arrow towards the end side opens it and focuses its first entry; the arrow towards
 * the start side and Escape close it and return to the entry. Choosing an entry in it closes the
 * whole menu.
 */
export function MenuSub(props: { label: string; icon?: ReactNode; className?: string; children: ReactNode }) {
  const settings = useContext(BaseMenuContext);
  if (!settings) return <PlainMenuSub {...props} />;
  return <BaseMenuSub {...props} container={settings.container} />;
}

/** The sub-menu inside a menu on Base UI. Opened on purpose, it starts on its first entry. */
function BaseMenuSub({
  label,
  icon,
  className,
  children,
  container,
}: {
  label: string;
  icon?: ReactNode;
  className?: string;
  children: ReactNode;
  container: HTMLElement | null;
}) {
  const list = useRef<HTMLDivElement>(null);
  const [chosen, setChosen] = useState(false);

  useEffect(() => {
    if (!chosen) return;
    const frame = requestAnimationFrame(() => focusFirstEntry(list.current));
    return () => cancelAnimationFrame(frame);
  }, [chosen]);

  return (
    <div className="menu-sub">
      <BaseMenu.SubmenuRoot
        onOpenChange={(next, details) => setChosen(next && details.reason !== 'trigger-hover')}
      >
        <BaseMenu.SubmenuTrigger
          className={className}
          label={label}
          render={<button type="button" />}
          nativeButton
        >
          {icon}
          <span className="menu-sub-label">{label}</span>
          <span className="menu-sub-arrow">
            <IconChevronRight size={SUB_ARROW_SIZE} />
          </span>
        </BaseMenu.SubmenuTrigger>
        <BaseMenu.Portal container={container}>
          <BaseMenu.Positioner
            className="menu-positioner"
            side="inline-end"
            align="start"
            sideOffset={FLOATING_GAP_PX}
            collisionPadding={FLOATING_GAP_PX}
          >
            <BaseMenu.Popup ref={list} aria-label={label} className="menu-list menu-sub-list">
              {children}
            </BaseMenu.Popup>
          </BaseMenu.Positioner>
        </BaseMenu.Portal>
      </BaseMenu.SubmenuRoot>
    </div>
  );
}

/**
 * How a sub-menu is open: shut, shown because the pointer rests on its entry (the focus stays
 * in the menu around it), or opened on purpose with the focus on its first entry.
 */
type SubMenuState = 'shut' | 'hovered' | 'chosen';

/** How long the pointer may be away before a sub-menu it opened shuts, so it can cross the gap. */
const HOVER_LEAVE_MS = 300;

/** The sub-menu of a menu that is not built on Base UI, such as ContextMenu. */
function PlainMenuSub({
  label,
  icon,
  className,
  children,
}: {
  label: string;
  icon?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  const [state, setState] = useState<SubMenuState>('shut');
  const open = state !== 'shut';
  const entry = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const leaving = useRef<number | undefined>(undefined);
  const placedBeside = useRef<ScreenBox | null>(null);

  useLayoutEffect(() => {
    const box = list.current;
    if (!open || !box || !entry.current) return;
    placedBeside.current = entry.current.getBoundingClientRect();
    const place = submenuPlace(
      placedBeside.current,
      { width: box.offsetWidth, height: box.offsetHeight },
      { width: window.innerWidth, height: window.innerHeight },
      isRightToLeft(entry.current),
    );
    box.style.top = `${place.top}px`;
    box.style.left = `${place.left}px`;
  }, [open]);

  useLayoutEffect(() => {
    if (state === 'chosen') itemsOf(list.current)[0]?.focus({ preventScroll: true });
  }, [state]);

  useEffect(() => () => window.clearTimeout(leaving.current), []);

  useEffect(() => {
    if (!open) return;
    // The list stands on the screen, so it would stay behind while the page scrolls. A
    // scroll inside the menu itself, such as a long menu reaching its entry, leaves it open.
    const close = (e: Event) => {
      const menu = entry.current?.closest('.menu-list');
      if (e.target instanceof Node && menu?.contains(e.target)) return;
      const placed = placedBeside.current;
      if (placed && entry.current && !entryMoved(placed, entry.current.getBoundingClientRect())) return;
      setState('shut');
    };
    window.addEventListener('scroll', close, { capture: true, passive: true });
    return () => window.removeEventListener('scroll', close, { capture: true });
  }, [open]);

  const back = () => {
    setState('shut');
    entry.current?.focus();
  };
  const towardsEnd = (key: string) =>
    key === (isRightToLeft(entry.current ?? document.body) ? 'ArrowLeft' : 'ArrowRight');
  const towardsStart = (key: string) =>
    key === (isRightToLeft(entry.current ?? document.body) ? 'ArrowRight' : 'ArrowLeft');
  // Only a mouse hovers: a touch or a pen press arrives as a click as well.
  const pointerIn = (e: PointerEvent<HTMLDivElement>) => {
    if (e.pointerType !== 'mouse') return;
    window.clearTimeout(leaving.current);
    setState((now) => (now === 'shut' ? 'hovered' : now));
  };
  const pointerOut = (e: PointerEvent<HTMLDivElement>) => {
    if (e.pointerType !== 'mouse') return;
    window.clearTimeout(leaving.current);
    leaving.current = window.setTimeout(() => {
      if (list.current?.contains(document.activeElement)) entry.current?.focus();
      setState('shut');
    }, HOVER_LEAVE_MS);
  };

  return (
    <div className="menu-sub" onPointerEnter={pointerIn} onPointerLeave={pointerOut}>
      <button
        ref={entry}
        type="button"
        role="menuitem"
        className={className}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={(e) => {
          e.stopPropagation();
          setState(state === 'chosen' ? 'shut' : 'chosen');
        }}
        onKeyDown={(e) => {
          if (!towardsEnd(e.key)) return;
          e.preventDefault();
          e.stopPropagation();
          setState('chosen');
        }}
      >
        {icon}
        <span className="menu-sub-label">{label}</span>
        <span className="menu-sub-arrow">
          <IconChevronRight size={SUB_ARROW_SIZE} />
        </span>
      </button>
      {open && (
        <div
          ref={list}
          role="menu"
          aria-label={label}
          className="menu-list menu-sub-list"
          onKeyDown={(e) => {
            if (e.key === 'Escape' || towardsStart(e.key)) {
              e.preventDefault();
              e.stopPropagation();
              back();
            }
          }}
        >
          {children}
        </div>
      )}
    </div>
  );
}
