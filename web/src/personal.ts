// SPDX-License-Identifier: Apache-2.0
// What the browser keeps for one person. On a shared computer the next person must see
// nothing of the last: keys hold the person's id, and logging out removes them all
// (SEC-265, SEC-266). Only work that never reached the server stays, under the id of the
// person who wrote it, for a short time. The theme and the sidebar belong to the device.
// Shared documents are never kept in the browser.
import { createContext, useContext } from 'react';
import type { Json } from './api';

const PERSONAL_PREFIX = 'kenwerk.person.';
// Whose this tab is. It goes with the tab, like all else in sessionStorage.
const TAB_PERSON_KEY = 'kenwerk.tab-person';
const DRAFT_PART = '.draft.';
const UNSAVED_PART = '.unsaved.';
const SHARED_PART = '.shared.';
const OLD_UNSAVED_SHARED_PART = '.unsaved.shared.';
const UNKEYED_NAMES = ['kenwerk.searches'];
const UNKEYED_PREFIXES = ['kenwerk.tree.', 'kenwerk.comment.', 'kenwerk.backup.'];
const DRAFT_KEEP_MS = 7 * 86_400_000;
const RECENT_ITEMS_NAME = 'insert.recent';
const RECENT_EMOJI_NAME = 'emoji.recent';
const MAX_RECENT_EMOJI = 16;
const MAX_RECENT_ITEMS = 5;

const PersonContext = createContext('');

/** Says who is logged in, to everything that keeps something in the browser. */
export const PersonProvider = PersonContext.Provider;

export const usePerson = () => useContext(PersonContext);

export const personalKey = (person: string, name: string) => `${PERSONAL_PREFIX}${person}.${name}`;

const draftKey = (person: string, name: string) => personalKey(person, `draft.${name}`);

function storedKeys(): string[] {
  return Array.from({ length: localStorage.length }, (_, at) => localStorage.key(at) ?? '');
}

/** The names under which this browser holds something that starts with `prefix`. */
export function personalKeys(prefix: string): string[] {
  try {
    return storedKeys().filter((key) => key.startsWith(prefix));
  } catch {
    // A browser that allows no storage holds nothing.
    return [];
  }
}

/** Page text that did not reach the server. Logging out must not cost someone their work. */
export const unsavedKey = (person: string, name: string) => personalKey(person, `unsaved.${name}`);

/** Removes what this browser holds for anyone, except work that was never saved. */
export function forgetPersonalData(): void {
  storedKeys()
    .filter((key) => key.startsWith(PERSONAL_PREFIX) && !key.includes(UNSAVED_PART))
    .forEach((key) => localStorage.removeItem(key));
  sessionStorage.clear();
}

const isWork = (key: string) => key.includes(DRAFT_PART) || key.includes(UNSAVED_PART);

/**
 * Removes what this browser holds for anyone once a session ended without a Log out. Nobody chose
 * that end, so drafts stay as well, under the id of the person who wrote them.
 */
export function forgetEndedSession(): void {
  storedKeys()
    .filter((key) => key.startsWith(PERSONAL_PREFIX) && !isWork(key))
    .forEach((key) => localStorage.removeItem(key));
  sessionStorage.clear();
}

/**
 * Makes this tab the person's. What the browser holds for others goes, except their drafts; what
 * the tab holds goes when it was someone else's, and only then the answer is true.
 */
export function takeOverBrowser(person: string): boolean {
  const before = sessionStorage.getItem(TAB_PERSON_KEY);
  if (before === person) return false;
  const own = personalKey(person, '');
  storedKeys()
    .filter((key) => key.startsWith(PERSONAL_PREFIX) && !key.startsWith(own) && !isWork(key))
    .forEach((key) => localStorage.removeItem(key));
  if (before !== null) sessionStorage.clear();
  sessionStorage.setItem(TAB_PERSON_KEY, person);
  return before !== null;
}

/**
 * The browser copies of shared documents that versions before wave DA3 kept, through
 * y-indexeddb, in a database named `kenwerk.person.<person>.shared.<page>`. Kenwerk keeps none
 * now, so every one goes, whoever it belongs to.
 */
export function oldSharedCopies(names: string[]): string[] {
  return names.filter((name) => name.startsWith(PERSONAL_PREFIX) && name.includes(SHARED_PART));
}

/**
 * Deletes the browser copies older versions kept of shared documents, with the marks that
 * said one held typing the service never had. A copy another tab of an older version still
 * holds open goes when that tab closes it.
 */
export async function dropOldSharedCopies(): Promise<void> {
  storedKeys()
    .filter((key) => key.startsWith(PERSONAL_PREFIX) && key.includes(OLD_UNSAVED_SHARED_PART))
    .forEach((key) => localStorage.removeItem(key));
  const databases = await indexedDB.databases();
  oldSharedCopies(databases.flatMap((d) => (d.name ? [d.name] : []))).forEach((name) =>
    indexedDB.deleteDatabase(name),
  );
}

/** Older versions kept this without a person. Nobody can say whose it is, so it goes. */
export function dropUnkeyedData(): void {
  storedKeys()
    .filter((key) => UNKEYED_NAMES.includes(key) || UNKEYED_PREFIXES.some((prefix) => key.startsWith(prefix)))
    .forEach((key) => localStorage.removeItem(key));
}

function readRecent(person: string, name: string): string[] {
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(personalKey(person, name)) ?? '[]');
    return Array.isArray(stored) ? stored.filter((id): id is string => typeof id === 'string') : [];
  } catch {
    // Unreadable means nothing to show first: the menu keeps its usual order.
    return [];
  }
}

/** What this person took from the `/` menu lately, newest first. */
export const readRecentItems = (person: string): string[] => readRecent(person, RECENT_ITEMS_NAME);

/** The emoji this person took from the picker lately, newest first. */
export const readRecentEmoji = (person: string): string[] => readRecent(person, RECENT_EMOJI_NAME);

export function rememberEmoji(person: string, glyph: string): void {
  const recent = [glyph, ...readRecentEmoji(person).filter((other) => other !== glyph)];
  localStorage.setItem(
    personalKey(person, RECENT_EMOJI_NAME),
    JSON.stringify(recent.slice(0, MAX_RECENT_EMOJI)),
  );
}

export function rememberItem(person: string, id: string): void {
  const recent = [id, ...readRecentItems(person).filter((other) => other !== id)];
  localStorage.setItem(
    personalKey(person, RECENT_ITEMS_NAME),
    JSON.stringify(recent.slice(0, MAX_RECENT_ITEMS)),
  );
}

interface StoredDraft {
  saved: number;
  body: Json;
}

function parseDraft(stored: string | null): StoredDraft | null {
  try {
    return stored ? (JSON.parse(stored) as StoredDraft) : null;
  } catch {
    // An unreadable draft is no draft: the box simply starts empty.
    return null;
  }
}

const isFresh = (draft: StoredDraft | null, now: number): draft is StoredDraft =>
  draft !== null && now - draft.saved < DRAFT_KEEP_MS;

export function keepDraft(person: string, name: string, body: Json, now = Date.now()): void {
  localStorage.setItem(draftKey(person, name), JSON.stringify({ saved: now, body }));
}

export function dropDraft(person: string, name: string): void {
  localStorage.removeItem(draftKey(person, name));
}

/** A draft holds words of a page on a device, so it only stays for a short time. */
export function readDraft(person: string, name: string, now = Date.now()): Json | undefined {
  const draft = parseDraft(localStorage.getItem(draftKey(person, name)));
  if (isFresh(draft, now)) return draft.body;
  dropDraft(person, name);
  return undefined;
}

/** Drafts nobody came back for, of anyone. */
export function dropOldDrafts(now = Date.now()): void {
  storedKeys()
    .filter(
      (key) => key.startsWith(PERSONAL_PREFIX) && (key.includes(DRAFT_PART) || key.includes(UNSAVED_PART)),
    )
    .filter((key) => !isFresh(parseDraft(localStorage.getItem(key)), now))
    .forEach((key) => localStorage.removeItem(key));
}
