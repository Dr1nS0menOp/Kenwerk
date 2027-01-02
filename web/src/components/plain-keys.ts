// SPDX-License-Identifier: Apache-2.0
// Who a key without Ctrl, Alt or Meta belongs to. The single-key shortcuts of the app listen on the
// document, so they hear every such key after the widget that has the focus.

type Key = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey' | 'defaultPrevented'>;

/**
 * Whether a key is not for the shortcuts: a widget used it, which it says with preventDefault, or it
 * is held with Ctrl, Alt or Meta.
 */
export const isSpokenFor = (e: Key): boolean => e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey;

/**
 * Whether a key pressed on an entry of a menu is the menu's own, also when no entry starts with it.
 * Space is left alone: it chooses the entry.
 */
export const isMenuLetter = (e: Key, role: string | null): boolean =>
  !isSpokenFor(e) && e.key.length === 1 && e.key !== ' ' && (role?.startsWith('menuitem') ?? false);
