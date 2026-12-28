// SPDX-License-Identifier: Apache-2.0
// What the create menus offer, in what order (spec 127, SPC-163, SPC-164). One catalogue feeds
// the plus of the Content heading and the arrow of the top bar, so they never disagree. The
// server decides what a person may make (spec 045); this only keeps the menus from offering what
// it would refuse, and an entry the person may not use is absent, never greyed out (NAV-004).
import type { AIMenu, Me } from './api';
import { mayCreate } from './create-permission';

/**
 * What the menus show of the AI. A node of the release before says nothing of it, also while an
 * upgrade runs beside it, and then there is none.
 */
export const aiMenuOf = (me: Pick<Me, 'ai'> | undefined): AIMenu => me?.ai ?? { state: 'none' };

/** Where a system administrator connects an AI. */
export const AI_SECTION_PATH = '/admin/ai-model';

/** What a space says a person may do. */
type Can = Record<string, boolean> | undefined;

/** An entry that makes an item of the space's tree, or starts one from a template or with the AI. */
export type ItemEntry =
  | 'writeAI'
  | 'connectAI'
  | 'template'
  | 'live'
  | 'page'
  | 'database'
  | 'whiteboard'
  | 'smartLink'
  | 'folder'
  | 'link';

/** Every entry of a create menu: the items, then what only the top bar's arrow adds. */
export type CreateEntry = ItemEntry | 'post' | 'space';

/** What decides whether the items are offered in one space. */
export interface ItemScope {
  can: Can;
  /** The experimental part Databases is on (ADR-043). */
  databasesOn: boolean;
  /** What the server offers this person of the AI (D95). */
  ai: AIMenu['state'];
}

/** What decides the entries only the top bar adds after the items. */
export interface BarExtras {
  /** The space has a blog. */
  blog: boolean;
  canCreateSpace: boolean;
}

/** The items in the order of SPC-163: the help to start, the kinds, then the structure. */
const ITEM_GROUPS: ItemEntry[][] = [
  ['writeAI', 'connectAI', 'template'],
  ['live', 'page', 'database', 'whiteboard', 'smartLink'],
  ['folder', 'link'],
];

/**
 * A template, a page, a smart link, a folder and a link entry are made with page.create (a template
 * starts a page), a database with its own permission and only while its part is on.
 */
function isOffered(entry: ItemEntry, scope: ItemScope): boolean {
  if (entry === 'database') return scope.databasesOn && mayCreate(scope.can, 'database');
  // The space says whether it takes live documents: it needs the editing service and no
  // document control.
  if (entry === 'live' && !scope.can?.['page.live']) return false;
  // The same for whiteboards: the part, the drawing service and no document control.
  if (entry === 'whiteboard' && !scope.can?.['page.whiteboard']) return false;
  // At most one of the two shows: Connect an AI stands in the place of Write with it (D19).
  if (entry === 'writeAI' && scope.ai !== 'write') return false;
  if (entry === 'connectAI' && scope.ai !== 'connect') return false;
  return mayCreate(scope.can, 'page');
}

/** Groups that still hold an entry: a line between a group and nothing is never drawn. */
function withoutEmptyGroups<T>(groups: T[][]): T[][] {
  return groups.filter((group) => group.length > 0);
}

/** The groups of entries that make an item, for the plus of the Content heading. */
export function itemGroups(scope: ItemScope): ItemEntry[][] {
  return withoutEmptyGroups(ITEM_GROUPS.map((group) => group.filter((entry) => isOffered(entry, scope))));
}

/** The groups of the top bar's arrow: the same items, then Blog post and New space (SPC-164). */
export function topBarGroups(scope: ItemScope, extras: BarExtras): CreateEntry[][] {
  const added: CreateEntry[] = [];
  if (extras.blog && mayCreate(scope.can, 'post')) added.push('post');
  if (extras.canCreateSpace) added.push('space');
  return withoutEmptyGroups<CreateEntry>([...itemGroups(scope), added]);
}
