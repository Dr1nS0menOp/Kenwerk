// SPDX-License-Identifier: Apache-2.0
// A small client-side router. About a dozen screens do not justify a dependency.
import {
  useCallback,
  useEffect,
  useRef,
  useSyncExternalStore,
  type AnchorHTMLAttributes,
  type MouseEvent,
} from 'react';

const listeners = new Set<() => void>();

const snapshot = () => window.location.pathname + window.location.search;

/** The address of the screen that is shown, to go back to when a guard refuses Back or Forward. */
let shown = '';

/** Tells every screen the address, after it changed. */
function tellListeners() {
  shown = snapshot();
  listeners.forEach((l) => l());
}

/** Back and Forward move the address before anyone can ask, so a refusal puts it back. */
function onPopState() {
  const to = snapshot();
  if (to !== shown && !mayLeave(to, true)) window.history.pushState(null, '', shown);
  else tellListeners();
}

function subscribe(listener: () => void): () => void {
  if (listeners.size === 0) {
    shown = snapshot();
    window.addEventListener('popstate', onPopState);
  }
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) window.removeEventListener('popstate', onPopState);
  };
}

export function useLocation(): URL {
  return new URL(useSyncExternalStore(subscribe, snapshot), window.location.origin);
}

/**
 * Decides whether the app may leave the screen for another address. Returning false keeps the
 * screen, which then asks the person itself (spec 091, D15). `replace` says that the address takes
 * the place of the one shown, as after Back, and is passed to navigate after a yes.
 */
export type LeaveGuard = (to: string, replace: boolean) => boolean;

/** The guards that hold, the one of a dialog after the one of the screen under it; the last is asked. */
const guards: LeaveGuard[] = [];

function mayLeave(to: string, replace: boolean): boolean {
  const last = guards.at(-1);
  return last === undefined || last(to, replace);
}

/**
 * Sets a guard that navigate, Link, Back and Forward ask. The answer takes away that guard and no
 * other one, whichever goes first.
 */
export function guardLeaving(guard: LeaveGuard): () => void {
  guards.push(guard);
  return () => {
    const at = guards.lastIndexOf(guard);
    if (at !== -1) guards.splice(at, 1);
  };
}

/**
 * Asks `guard` before the screen is left while `held`. The answer lets the person go at once, for a
 * way out that needs no question or got its yes.
 */
export function useLeaveGuard(held: boolean, guard: LeaveGuard): () => void {
  const latest = useRef(guard);
  latest.current = guard;
  const release = useRef<(() => void) | null>(null);
  useEffect(() => {
    if (!held) return;
    const letGo = guardLeaving((to, replace) => latest.current(to, replace));
    release.current = letGo;
    // Closing or reloading the tab is asked by the browser itself.
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => {
      letGo();
      window.removeEventListener('beforeunload', warn);
    };
  }, [held]);
  return useCallback(() => release.current?.(), []);
}

export function navigate(to: string, replace = false): void {
  if (!mayLeave(to, replace)) return;
  const page = window.location.pathname;
  if (replace) window.history.replaceState(null, '', to);
  else window.history.pushState(null, '', to);
  tellListeners();
  window.scrollTo(0, 0);
  // Moving within a page raises no event by itself, and the page may have to jump.
  if (window.location.hash && window.location.pathname === page) {
    window.dispatchEvent(new HashChangeEvent('hashchange'));
  }
}

/**
 * Goes to the login screen because the session is over. Every guard goes: there is nothing left to
 * save with. `from` is the address to come back to after a new login; without it, as after Log out,
 * the login screen is a step of its own in the history.
 */
export function goToLogin(from?: string): void {
  guards.length = 0;
  if (from === undefined) navigate('/login');
  else navigate(from === '/' ? '/login' : `/login?next=${encodeURIComponent(from)}`, true);
}

/**
 * Replaces the address in the bar with another form of the same screen, without a new entry in
 * the history and without moving the page (spec 094): what is shown stays as it is.
 */
export function replaceAddress(to: string): void {
  window.history.replaceState(window.history.state, '', to);
  tellListeners();
}

/** Returns the named parts when the path fits the pattern: /pages/:id/edit */
export function match(pattern: string, path: string): Record<string, string> | null {
  const a = pattern.split('/');
  const b = path.replace(/\/$/, '').split('/');
  if (a.length !== b.length) return null;
  const params: Record<string, string> = {};
  for (let i = 0; i < a.length; i++) {
    const part = a[i] ?? '';
    const value = b[i] ?? '';
    if (part.startsWith(':')) params[part.slice(1)] = decodeURIComponent(value);
    else if (part !== value) return null;
  }
  return params;
}

export function Link({ href, onClick, ...rest }: AnchorHTMLAttributes<HTMLAnchorElement> & { href: string }) {
  const click = (e: MouseEvent<HTMLAnchorElement>) => {
    onClick?.(e);
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    navigate(href);
  };
  return <a href={href} onClick={click} {...rest} />;
}
