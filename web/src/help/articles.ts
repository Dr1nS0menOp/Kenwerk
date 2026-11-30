// SPDX-License-Identifier: Apache-2.0
// The help that ships with the instance (spec 107, D15, NAV-116): the order of the articles and
// the parts of each. Their words live in the translation files under `helpArticles.<id>`, and each
// names its full article in our documentation, which the help panel opens at the documentation
// address the administrator set. Nothing here is fetched.

/** One part of an article: a paragraph, a sub-heading, or a list of examples in fixed-width type. */
export type HelpBlock =
  | { kind: 'paragraph'; key: string }
  | { kind: 'heading'; key: string }
  | { kind: 'examples'; keys: string[] };

export interface HelpArticle {
  id: string;
  /** The full article, relative to the root of the documentation. */
  doc: string;
  blocks: HelpBlock[];
}

export const HELP_ARTICLES: HelpArticle[] = [
  {
    id: 'searching',
    doc: 'guide/searching.md',
    blocks: [
      { kind: 'paragraph', key: 'intro' },
      { kind: 'heading', key: 'wordsTitle' },
      { kind: 'paragraph', key: 'words' },
      { kind: 'examples', keys: ['phrase', 'either', 'without', 'wildcard'] },
      { kind: 'heading', key: 'filtersTitle' },
      { kind: 'paragraph', key: 'filters' },
      { kind: 'examples', keys: ['space', 'label', 'author', 'title'] },
      { kind: 'paragraph', key: 'access' },
    ],
  },
  {
    id: 'gettingHelp',
    doc: 'guide/getting-help.md',
    blocks: [
      { kind: 'paragraph', key: 'intro' },
      { kind: 'heading', key: 'contactTitle' },
      { kind: 'paragraph', key: 'contact' },
      { kind: 'paragraph', key: 'what' },
      { kind: 'heading', key: 'missingTitle' },
      { kind: 'paragraph', key: 'missing' },
    ],
  },
];

/** The article with an id, or nothing for an id that is no article. */
export function helpArticle(id: string): HelpArticle | undefined {
  return HELP_ARTICLES.find((article) => article.id === id);
}

/** The translation key of a part of an article. */
export const helpKey = (article: string, part: string) => `helpArticles.${article}.${part}`;

/** The translation keys of one example: its text in fixed-width type, and what it does. */
export const exampleKeys = (article: string, example: string) => ({
  code: helpKey(article, `examples.${example}.code`),
  means: helpKey(article, `examples.${example}.means`),
});
