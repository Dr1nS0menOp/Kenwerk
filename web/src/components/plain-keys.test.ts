// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { isMenuLetter, isSpokenFor } from './plain-keys';

const key = (value: string, held: Partial<KeyboardEvent> = {}) => ({
  key: value,
  ctrlKey: false,
  metaKey: false,
  altKey: false,
  defaultPrevented: false,
  ...held,
});

describe('a key without Ctrl, Alt or Meta', () => {
  it('is not for the shortcuts once a widget used it', () => {
    expect(isSpokenFor(key('c', { defaultPrevented: true }))).toBe(true);
    expect(isSpokenFor(key('/', { defaultPrevented: true }))).toBe(true);
  });

  it('is for the shortcuts when nothing used it', () => {
    expect(isSpokenFor(key('c'))).toBe(false);
  });

  it('is not for the shortcuts when held with Ctrl, Alt or Meta', () => {
    for (const held of [{ ctrlKey: true }, { altKey: true }, { metaKey: true }]) {
      expect(isSpokenFor(key('c', held))).toBe(true);
    }
  });

  it("is the menu's own on an entry of a menu, whichever letter or sign it is", () => {
    for (const value of ['c', 'g', '/', '?']) expect(isMenuLetter(key(value), 'menuitem')).toBe(true);
    expect(isMenuLetter(key('c'), 'menuitemradio')).toBe(true);
  });

  it('is left to the entry when it chooses it, and to what is no entry', () => {
    expect(isMenuLetter(key(' '), 'menuitem')).toBe(false);
    expect(isMenuLetter(key('Enter'), 'menuitem')).toBe(false);
    expect(isMenuLetter(key('c'), null)).toBe(false);
    expect(isMenuLetter(key('c', { ctrlKey: true }), 'menuitem')).toBe(false);
  });
});
