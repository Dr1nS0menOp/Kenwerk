// SPDX-License-Identifier: Apache-2.0
// A small client-side router. About a dozen screens do not justify a dependency.
import { useSyncExternalStore, type AnchorHTMLAttributes, type MouseEvent } from 'react';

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
  if (to !== shown && leaveGuard && !leaveGuard(to)) window.history.pushState(null, '', shown);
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
 * screen, which then asks the person itself (spec 091, D15). One screen at a time holds it: a
 * page has one router, so this is the router's own state, like its listeners.
 */
export type LeaveGuard = (to: string) => boolean;

let leaveGuard: LeaveGuard | null = null;

/**
 * Sets the one guard that navigate, Link, Back and Forward consult, or clears it with null. Answers the
 * guard before it, so a dialog over a screen that has one can give it back.
 */
export function guardLeaving(guard: LeaveGuard | null): LeaveGuard | null {
  const before = leaveGuard;
  leaveGuard = guard;
  return before;
}

export function navigate(to: string, replace = false): void {
  if (leaveGuard && !leaveGuard(to)) return;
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
