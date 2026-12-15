// SPDX-License-Identifier: Apache-2.0
// The library of templates of the Templates tab (PLT-121 to PLT-124): which there are, which an
// installation may offer, how the search and filters narrow them, and what a card shows.
import type { Capabilities } from '../../capabilities';
import { RULE_TEMPLATES } from '../rule-definition';

/** The sections of the library, in the order they stand (PLT-122). */
export const CATEGORIES = ['order', 'people'] as const;
export type TemplateCategory = (typeof CATEGORIES)[number];

export interface LibraryTemplate {
  /** The key of a template of `RULE_TEMPLATES`, which the chain editor starts from. */
  key: string;
  category: TemplateCategory;
  trigger: string;
  actions: string[];
  /** The helper of the installation it cannot work without: left out while that is off (PLT-124). */
  needs?: keyof Capabilities;
}

const CATEGORY_OF: Record<string, TemplateCategory> = {
  remindOwner: 'order',
  labelNew: 'order',
  askReview: 'order',
  tellOnPost: 'people',
  manyComments: 'people',
  newOwner: 'people',
  archiveInactive: 'order',
  replaceLabel: 'order',
  ownerOnMove: 'people',
  restrictOnMove: 'order',
  labelByPeople: 'people',
};

export const LIBRARY: LibraryTemplate[] = RULE_TEMPLATES.map((template) => ({
  key: template.key,
  category: CATEGORY_OF[template.key] ?? 'order',
  trigger: template.definition.trigger.kind,
  actions: template.definition.actions.map((action) => action.type),
}));

/** The templates this installation may offer: those whose helper is not off (NAV-004). */
export function availableTemplates(list: LibraryTemplate[], capabilities: Capabilities): LibraryTemplate[] {
  return list.filter((template) => !template.needs || capabilities[template.needs]);
}

export interface TemplateFilter {
  q?: string;
  category?: string;
  trigger?: string;
}

/** The templates that hold the search in their words and match the category and trigger asked. */
export function narrowTemplates(
  list: LibraryTemplate[],
  filter: TemplateFilter,
  nameOf: (key: string) => string,
): LibraryTemplate[] {
  const words = (filter.q ?? '').trim().toLowerCase();
  return list.filter(
    (template) =>
      (!words || nameOf(template.key).toLowerCase().includes(words)) &&
      (!filter.category || template.category === filter.category) &&
      (!filter.trigger || template.trigger === filter.trigger),
  );
}

export interface TemplateSection {
  category: TemplateCategory;
  templates: LibraryTemplate[];
}

/** One section per category that has a template, in the fixed order of the categories. */
export function sectionsOf(list: LibraryTemplate[]): TemplateSection[] {
  return CATEGORIES.map((category) => ({
    category,
    templates: list.filter((template) => template.category === category),
  })).filter((section) => section.templates.length > 0);
}

export interface CardTile {
  kind: 'trigger' | 'action';
  type: string;
}

/** A card holds at most this many tiles: the trigger, and up to three actions (PLT-123). */
const MAX_CARD_TILES = 4;

/** The tiles of a card: the trigger first, then the actions; conditions are left out. */
export function cardTiles(template: LibraryTemplate): CardTile[] {
  const tiles: CardTile[] = [
    { kind: 'trigger', type: template.trigger },
    ...template.actions.map((type): CardTile => ({ kind: 'action', type })),
  ];
  return tiles.slice(0, MAX_CARD_TILES);
}

/** Where a card leads: the chain editor with the template chosen, for the screen at this address. */
export function templateLink(base: string, key: string): string {
  return `${base}/new?template=${key}`;
}
