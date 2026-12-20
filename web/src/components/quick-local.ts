// SPDX-License-Identifier: Apache-2.0
// What the search box answers before the server does (BW2, study 3.5 and 3.10): the titles of
// pages the browser already holds, which the server gave to this person. The server still
// decides every answer; a click on a row goes through its checks like any other.
import type { ListedPage, TreeNode } from '../api';

/**
 * Where the marked row stands now, or -1. The mark follows the row by its id: while the person
 * arrows down, the first local rows give way to the rows of the server, and an index would then
 * point at another page (spec 124, BW2).
 */
export function markedIndex(rows: { id: string }[], markedId: string | null): number {
  return markedId === null ? -1 : rows.findIndex((row) => row.id === markedId);
}

/** The id an arrow key marks next, going round at both ends; null when there are no rows. */
export function stepMark(rows: { id: string }[], markedId: string | null, step: 1 | -1): string | null {
  if (rows.length === 0) return null;
  const at = markedIndex(rows, markedId);
  // From nothing marked, down marks the first row and up the last.
  const next = at < 0 ? (step > 0 ? 0 : rows.length - 1) : (at + step + rows.length) % rows.length;
  return rows[next]?.id ?? null;
}

/** The server is asked from this many characters on: one letter matches a quarter of all names. */
export const MIN_SERVER_CHARS = 2;
/** The pause after the last key before the server is asked; people type a key every 200 to 300 ms. */
export const QUICK_PAUSE_MS = 350;

const MAX_LOCAL_ROWS = 5;
/** Letters, digits and spaces only: the operators of the search language belong to the server. */
const PLAIN_WORDS = /^[\p{L}\p{N}\s]+$/u;

/** A page the browser holds, reduced to what a row of the box shows. */
export interface LocalPage {
  id: string;
  title: string;
  emoji: string;
  spaceName: string;
}

/** Whether the text is long enough to ask the server; a character outside the basic plane counts once. */
export function asksServer(text: string): boolean {
  return [...text.trim()].length >= MIN_SERVER_CHARS;
}

/** What the quick query holds, as far as the choice of rows needs it. */
export interface ServerState {
  /** The text the query was asked for; it trails the text in the box by the pause. */
  typed: string;
  isSuccess: boolean;
  isPlaceholderData: boolean;
  hasData: boolean;
}

/**
 * Which rows the box shows. The server's, once they are for the text as it stands (`settled`);
 * until then the local ones, and older server rows only when nothing local matches, so the list
 * never goes blank in between. A single letter never shows server rows.
 */
export function chooseAnswer(
  here: string,
  server: ServerState,
  localCount: number,
): { fromServer: boolean; settled: boolean } {
  const long = asksServer(here);
  const settled = long && here === server.typed && server.isSuccess && !server.isPlaceholderData;
  return { settled, fromServer: long && server.hasData && (settled || localCount === 0) };
}

/** The pages of the recent list that a search would also give: a page never published is not one. */
export function fromRecent(recent: ListedPage[]): LocalPage[] {
  return recent
    .filter((p) => !p.unpublished)
    .map((p) => ({ id: p.id, title: p.title, emoji: p.emoji, spaceName: p.space_name }));
}

/** The rows of a loaded tree that a search would also give: published pages, not folders or links. */
export function fromTree(nodes: TreeNode[], spaceName: string): LocalPage[] {
  return nodes
    .filter((n) => n.kind === 'page' && n.status === 'published')
    .map((n) => ({ id: n.id, title: n.title, emoji: n.emoji, spaceName }));
}

/**
 * The pages whose title holds every typed word, at most five, titles that start with the first
 * word first. Each page once, the first source that holds it winning. Text that uses the search
 * language gives nothing, since only the server reads that.
 */
export function localPages(text: string, ...sources: LocalPage[][]): LocalPage[] {
  const typed = text.trim().toLowerCase();
  if (typed === '' || !PLAIN_WORDS.test(typed)) return [];
  const words = typed.split(/\s+/);
  const seen = new Set<string>();
  const found: { page: LocalPage; starts: boolean }[] = [];
  for (const page of sources.flat()) {
    const title = page.title.toLowerCase();
    if (seen.has(page.id) || !words.every((word) => title.includes(word))) continue;
    seen.add(page.id);
    found.push({ page, starts: title.startsWith(words[0] ?? '') });
  }
  return found
    .sort((a, b) => Number(b.starts) - Number(a.starts))
    .slice(0, MAX_LOCAL_ROWS)
    .map((f) => f.page);
}
