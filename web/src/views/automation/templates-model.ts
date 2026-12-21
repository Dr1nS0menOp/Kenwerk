// SPDX-License-Identifier: Apache-2.0
// The library of templates of the Templates tab (PLT-121 to PLT-124, PLT-191 to PLT-193): which an
// installation may offer, how the word search and the filters narrow them, and what a card shows.
import type { Capabilities } from '../../capabilities';
import type { RuleTemplate } from './rule-templates';

export interface LibraryTemplate {
  /** The key of a template of the catalogue, which the chain editor starts from. */
  key: string;
  /** The section of the gallery it stands in. */
  category: string;
  trigger: string;
  /** The steps at the top of the rule, which a card draws as tiles. */
  actions: string[];
  /** Every step, inside a For each step too, which the search reads. */
  steps: string[];
  /** Whether a step is hard to undo: the card says so in words (PLT-194). */
  dangerous: boolean;
  /** What it works with, for the Tool filter (PLT-193). */
  tools: string[];
  /** The helper of the installation it cannot work without: left out while that is off (PLT-124). */
  needs?: keyof Capabilities;
}

/** The templates of the catalogue as the library holds them. */
export function libraryOf(templates: RuleTemplate[]): LibraryTemplate[] {
  return templates.map((template) => ({
    key: template.key,
    category: template.section,
    trigger: template.trigger,
    actions: template.definition.actions.map((action) => action.type),
    steps: template.steps,
    dangerous: template.dangerous,
    tools: template.tools,
    needs: template.needs ? (template.needs as keyof Capabilities) : undefined,
  }));
}

/** The templates this installation may offer: those whose helper is not off (NAV-004). */
export function availableTemplates(list: LibraryTemplate[], capabilities: Capabilities): LibraryTemplate[] {
  return list.filter((template) => !template.needs || capabilities[template.needs]);
}

export interface TemplateFilter {
  q?: string;
  category?: string;
  trigger?: string;
  tool?: string;
}

/** The words of a text: runs of letters and digits, in small letters. */
function wordsOf(text: string): string[] {
  return text.toLowerCase().match(/[\p{L}\p{N}]+/gu) ?? [];
}

/**
 * Whether every word of the search starts a word of the text, so `archive` finds a template whose
 * words hold archive or archives, and `chat` one that posts to a chat room (PLT-192).
 */
export function holdsWords(text: string, search: string): boolean {
  const have = wordsOf(text);
  return wordsOf(search).every((word) => have.some((candidate) => candidate.startsWith(word)));
}

/**
 * The templates whose words hold the search and that match the section, trigger and tool asked.
 * `textOf` gives the words of a template: its title, its line, and the names of its trigger and steps.
 */
export function narrowTemplates(
  list: LibraryTemplate[],
  filter: TemplateFilter,
  textOf: (template: LibraryTemplate) => string,
): LibraryTemplate[] {
  const search = filter.q?.trim() ?? '';
  return list.filter(
    (template) =>
      (!search || holdsWords(textOf(template), search)) &&
      (!filter.category || template.category === filter.category) &&
      (!filter.trigger || template.trigger === filter.trigger) &&
      (!filter.tool || template.tools.includes(filter.tool)),
  );
}

export interface TemplateSection {
  category: string;
  templates: LibraryTemplate[];
}

/** One section per section that has a template, in the order the server gives; an empty one is not drawn. */
export function sectionsOf(list: LibraryTemplate[], order: string[]): TemplateSection[] {
  return order
    .map((category) => ({ category, templates: list.filter((template) => template.category === category) }))
    .filter((section) => section.templates.length > 0);
}

/** The tools some template of the list works with, in the order they first appear. */
export function toolsOf(list: LibraryTemplate[]): string[] {
  return [...new Set(list.flatMap((template) => template.tools))];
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
