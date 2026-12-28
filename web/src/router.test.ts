// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { goToLogin, guardLeaving, match, navigate, type LeaveGuard } from './router';

/** As much of a window as the router needs: an address that its history changes. */
function fakeWindow() {
  const location = { pathname: '/rules/1', search: '', hash: '' };
  const go = (_state: unknown, _title: string, to: string) => {
    const { pathname, search, hash } = new URL(to, 'https://wiki.example.com');
    Object.assign(location, { pathname, search, hash });
  };
  return { location, history: { pushState: go, replaceState: go }, scrollTo: () => undefined };
}

describe('the guard of a screen with changes', () => {
  const refuses: LeaveGuard = () => false;
  const address = () => window.location.pathname + window.location.search;
  beforeEach(() => {
    vi.stubGlobal('window', fakeWindow());
    // Takes away what the test before left, too.
    goToLogin();
    navigate('/rules/1');
  });
  afterEach(() => vi.unstubAllGlobals());

  it('keeps the screen, but not once the session is over', () => {
    guardLeaving(refuses);
    navigate('/people');
    expect(address()).toBe('/rules/1');
    goToLogin('/rules/1?tab=a');
    expect(address()).toBe('/login?next=%2Frules%2F1%3Ftab%3Da');
    navigate('/people');
    expect(address()).toBe('/people');
  });
  it('names no address to come back to after Log out or from the start screen', () => {
    goToLogin();
    expect(address()).toBe('/login');
    navigate('/');
    goToLogin('/');
    expect(address()).toBe('/login');
  });
  it('holds again when a dialog over the screen goes', () => {
    guardLeaving(refuses);
    guardLeaving(() => true)();
    navigate('/people');
    expect(address()).toBe('/rules/1');
  });
  it('takes no guard of a dialog along when the screen under it is let go', () => {
    const letGo = guardLeaving(() => true);
    guardLeaving(refuses);
    letGo();
    navigate('/people');
    expect(address()).toBe('/rules/1');
  });
  it('stays away when screen and dialog go because the session is over', () => {
    const letScreenGo = guardLeaving(refuses);
    const letDialogGo = guardLeaving(refuses);
    goToLogin();
    letScreenGo();
    letDialogGo();
    navigate('/people');
    expect(address()).toBe('/people');
  });
  it('hears whether the address takes the place of the one shown', () => {
    const asked = vi.fn(refuses);
    guardLeaving(asked);
    navigate('/people');
    navigate('/people', true);
    expect(asked.mock.calls).toEqual([
      ['/people', false],
      ['/people', true],
    ]);
  });
});

describe('match', () => {
  it('reads named parts', () => {
    expect(match('/pages/:id/edit', '/pages/abc/edit')).toEqual({ id: 'abc' });
  });
  it('ignores a trailing slash', () => {
    expect(match('/search', '/search/')).toEqual({});
  });
  it('refuses another shape', () => {
    expect(match('/pages/:id', '/pages/abc/edit')).toBeNull();
    expect(match('/pages/:id', '/spaces/abc')).toBeNull();
  });
  it('decodes values', () => {
    expect(match('/spaces/:key', '/spaces/a%20b')).toEqual({ key: 'a b' });
  });
});
