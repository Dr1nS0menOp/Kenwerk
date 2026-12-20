// SPDX-License-Identifier: Apache-2.0
// The tree filter and the flat views of a space, worked out from the rows the browser already
// holds (spec 124, BW2). When every row is held, nothing is asked. In a large space the held rows
// answer at once and the server's answer replaces them. Which rows a person may see was decided
// by the server when it sent them (SEC-203); nothing here widens that.
import type { TreeFound, TreeNode } from '../api';
import type { MoreRows } from './tree-data';
import type { TreeView } from './tree-model';

/** What the server shows of a filter or a flat view at most, so a bigger answer is the server's. */
export const MOST_FOUND = 200;

/**
 * Whether the browser holds every row of the space: no level goes on, and every row that says it
 * has rows below it shows them. A row's children come from the parts of the tree, so a branch
 * nobody opened is missing until then.
 */
export function treeIsWhole(nodes: TreeNode[], more: MoreRows[]): boolean {
  if (more.length > 0) return false;
  const parents = new Set(nodes.flatMap((n) => (n.parent_id ? [n.parent_id] : [])));
  return nodes.every((n) => !n.has_children || parents.has(n.id));
}

/** The rows above a set of rows, up to the top of what is held. A parent not held ends the climb. */
function withAncestors(all: TreeNode[], rows: TreeNode[]): TreeNode[] {
  const byId = new Map(all.map((n) => [n.id, n]));
  const kept = new Map(rows.map((n) => [n.id, n]));
  for (const row of rows) {
    let above = row.parent_id ? byId.get(row.parent_id) : undefined;
    while (above && !kept.has(above.id)) {
      kept.set(above.id, above);
      above = above.parent_id ? byId.get(above.parent_id) : undefined;
    }
  }
  return [...kept.values()];
}

const byTitleThenId = (a: TreeNode, b: TreeNode) =>
  a.title.localeCompare(b.title) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);

/** Newest change first; rows changed at the same moment follow the order of titles. */
const byUpdateThenTitle = (a: TreeNode, b: TreeNode) =>
  Date.parse(b.updated_at) - Date.parse(a.updated_at) || byTitleThenId(a, b);

/**
 * What a filter or the A to Z and Updated views give, from the rows held, or null when the server
 * has to say: Visited depends on what this person opened, Changed on a release, and an answer
 * past what the server shows (it says so when it is capped) is the server's to give.
 */
export function findLocally(nodes: TreeNode[], text: string, view: TreeView): TreeFound | null {
  if (view === 'visited' || view === 'changed') return null;
  const needle = text.trim().toLowerCase();
  const matching = nodes.filter((n) => needle === '' || n.title.toLowerCase().includes(needle));
  if (matching.length > MOST_FOUND) return null;
  const sorted = [...matching].sort(view === 'updated' ? byUpdateThenTitle : byTitleThenId);
  return {
    pages: withAncestors(nodes, sorted),
    matches: sorted.map((n) => n.id),
    capped: false,
  };
}

/** What `chooseFound` weighs. */
export interface FoundChoice {
  text: string;
  /** The browser holds every row of the space. */
  whole: boolean;
  local: TreeFound | null;
  /** The last answer of the server, which may be for text typed before. */
  server: TreeFound | undefined;
  /** The server is asked about what is typed now. */
  asksServer: boolean;
  /** The server's answer is for exactly what is typed now. */
  serverSettled: boolean;
}

/**
 * Which rows the tree shows for the filter. A whole space is answered from the rows held. In a
 * larger one the server's answer wins once it is about what is typed. Before that the held rows
 * that fit show at once, but only for a typed filter: held rows of a flat view would pass for the
 * whole list. With nothing to show, the last answer of the server stays, while it is asked.
 */
export function chooseFound(choice: FoundChoice): TreeFound | undefined {
  const { text, whole, local, server, asksServer, serverSettled } = choice;
  if (whole && local) return local;
  if (asksServer && serverSettled && server) return server;
  if (text !== '' && local && local.matches.length > 0) return local;
  return asksServer ? server : undefined;
}
