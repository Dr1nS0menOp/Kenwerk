#!/usr/bin/env node
// SPDX-License-Identifier: Apache-2.0
// The design standard (docs/design/README.md) as a check, so that it holds for
// every change and does not depend on anyone remembering it. Run from web/:
//   npm run design
// check-design.test.mjs proves that each rule really fails on a violation.
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import ts from 'typescript';

const DESIGN_DIRECTORY = 'src/design';
const TOKENS_FILE = 'src/design/tokens.css';
// The one style sheet that imports Tailwind, from wave UI1 (spec 123).
const TAILWIND_ENTRY = 'src/design/app.css';
const ICONS_FILE = 'src/components/icons.tsx';
// The only other files that may draw: charts and drawings need shapes of their own (ADR-026).
const DRAWING_FILES = [ICONS_FILE, 'src/components/chart.tsx', 'src/components/drawing.tsx'];
const VIEWS_DIRECTORY = 'src/views';
const PICTURES_FILE = 'e2e/0-design.spec.ts';

// Every pair of colours the interface puts on top of each other for reading. The list lives in
// contrast-pairs.json beside the tokens, so that the Go check of admin colours (spec 123, UI5)
// reads the same pairs.
const PAIRS_FILE = new URL('../src/design/contrast-pairs.json', import.meta.url);
const TOKEN_NAME = /^--[\w-]+$/;

/** Reads the pairs file, and refuses one whose shape the check could misread. */
export function parseContrastPairs(text) {
  const refuse = (why) => {
    throw new Error(`contrast-pairs.json: ${why}`);
  };
  const { pairs } = JSON.parse(text);
  if (!Array.isArray(pairs)) refuse('no list "pairs"');
  for (const pair of pairs) {
    const where = JSON.stringify(pair);
    if (!TOKEN_NAME.test(pair.foreground) || !TOKEN_NAME.test(pair.background)) {
      refuse(`a pair must name two tokens: ${where}`);
    }
    if (typeof pair.minimum !== 'number' || pair.minimum < 1)
      refuse(`a pair needs a minimum ratio: ${where}`);
  }
  return pairs.map(({ foreground, background, minimum }) => ({ foreground, background, minimum }));
}

export const CONTRAST_PAIRS = parseContrastPairs(readFileSync(PAIRS_FILE, 'utf8'));

const NAMED_COLOURS =
  /(?<![\w-])(white|black|red|green|blue|gray|grey|yellow|orange|purple|pink|brown|silver|navy|teal)(?![\w-])/i;
const COLOUR_LITERAL = /#[0-9a-f]{3,8}\b|\b(rgba?|hsla?|hwb|lab|lch|oklab|oklch)\(/i;
const LITERAL_LENGTH = /(?<![\w.-])-?\d*\.?\d+(px|rem|em)\b/;
const SPACING_PROPERTY = /^(margin|padding|gap|row-gap|column-gap|inset)(-|$)/;
const PHYSICAL_PROPERTY =
  /^((margin|padding|border)-(left|right|top|bottom)(-|$)|left$|right$|top$|bottom$|(min-|max-)?(width|height)$)/;
const PICTOGRAPH = /[\p{Extended_Pictographic}←-⇿■-◿☀-➿]/u;
const BROWSER_DIALOGS = new Set(['alert', 'confirm', 'prompt']);

// A property that may only take a token of the given prefix, or one of the words.
const TOKEN_ONLY = new Map([
  ['font-size', { prefix: '--text-', words: ['inherit'] }],
  ['font-family', { prefix: '--font-', words: ['inherit'] }],
  ['font-weight', { prefix: '--weight-', words: ['inherit'] }],
  ['line-height', { prefix: '--leading-', words: ['inherit'] }],
  ['box-shadow', { prefix: '--shadow-', words: ['none'] }],
  ['z-index', { prefix: '--layer-', words: ['auto'] }],
  ['transition-duration', { prefix: '--motion-', words: [] }],
  ['animation-duration', { prefix: '--motion-', words: [] }],
]);

const blankComments = (css) => css.replace(/\/\*[\s\S]*?\*\//g, (comment) => comment.replace(/[^\n]/g, ' '));

const lineOf = (text, index) => text.slice(0, index).split('\n').length;

/** Splits light-dark(a, b) at its own comma, not at the commas inside a colour. */
function themeValues(value) {
  const inner = value.match(/^light-dark\((.*)\)$/s)?.[1];
  if (inner === undefined) return [value, value];
  let depth = 0;
  for (let i = 0; i < inner.length; i++) {
    if (inner[i] === '(') depth++;
    if (inner[i] === ')') depth--;
    if (inner[i] === ',' && depth === 0) return [inner.slice(0, i).trim(), inner.slice(i + 1).trim()];
  }
  return [value, value];
}

/** The custom properties of the light theme and the dark theme. */
export function parseTokens(css) {
  const clean = blankComments(css);
  const found = [...clean.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map((m) => [m[1], themeValues(m[2].trim())]);
  return {
    light: new Map(found.map(([name, values]) => [name, values[0]])),
    dark: new Map(found.map(([name, values]) => [name, values[1]])),
  };
}

function relativeLuminance(hex) {
  const value = hex.replace('#', '');
  const full = value.length === 3 ? [...value].map((c) => c + c).join('') : value;
  const channel = (start) => {
    const c = parseInt(full.slice(start, start + 2), 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(0) + 0.7152 * channel(2) + 0.0722 * channel(4);
}

/** The WCAG contrast ratio of two hexadecimal colours. */
export function contrastRatio(first, second) {
  const [lighter, darker] = [relativeLuminance(first), relativeLuminance(second)].sort((a, b) => b - a);
  return (lighter + 0.05) / (darker + 0.05);
}

// Eight digits carry an alpha, which the ratio leaves out, as it always has.
const HEX_COLOUR = /^#([0-9a-f]{3}|[0-9a-f]{6}|[0-9a-f]{8})$/i;

/**
 * The value of a token in one theme, following a token that only names another one
 * (`--color-surface: var(--color-background)`), or undefined when the chain ends nowhere.
 */
function resolveToken(values, name) {
  const seen = new Set();
  let value = values.get(name);
  for (let alias = value?.match(/^var\((--[\w-]+)\)$/); alias; alias = value?.match(/^var\((--[\w-]+)\)$/)) {
    if (seen.has(alias[1])) return undefined;
    seen.add(alias[1]);
    value = values.get(alias[1]);
  }
  return value;
}

export function checkContrast(tokens, pairs = CONTRAST_PAIRS) {
  const problems = [];
  for (const [theme, values] of Object.entries(tokens)) {
    for (const { foreground, background, minimum } of pairs) {
      const a = resolveToken(values, foreground);
      const b = resolveToken(values, background);
      if (!a || !b) {
        problems.push({
          line: 1,
          message: `${theme}: contrast pair ${foreground} on ${background} has no such token`,
        });
        continue;
      }
      // Anything else would make the ratio NaN, and NaN passes every comparison.
      const notHex = [
        [foreground, a],
        [background, b],
      ].find(([, value]) => !HEX_COLOUR.test(value));
      if (notHex) {
        problems.push({ line: 1, message: `${theme}: not a hexadecimal colour: ${notHex[0]}: ${notHex[1]}` });
        continue;
      }
      const ratio = contrastRatio(a, b);
      if (ratio < minimum) {
        problems.push({
          line: 1,
          message: `${theme}: ${foreground} on ${background} is ${ratio.toFixed(2)}:1, needs ${minimum}:1`,
        });
      }
    }
  }
  return problems;
}

// The room Base UI measures for a menu or popover and sets on its positioner: sizes of the
// screen at run time, not design values (spec 123).
const POSITIONER_VARIABLES = new Set([
  '--available-height',
  '--available-width',
  '--anchor-height',
  '--anchor-width',
  '--transform-origin',
]);

// What Tailwind writes around a utility: its own custom properties, read with or without a fallback.
const TAILWIND_VARIABLE = /var\(--tw-[\w-]+(?:,(?:[^()]|\([^()]*\))*)?\)/g;

function declarationProblem(property, value, tokens) {
  const bareValue = value.replace(/var\(--[\w-]+\)/g, '');
  if (/\bcolor-mix\(/i.test(value)) return `colour the browser mixes, make it a token: ${property}: ${value}`;
  if (COLOUR_LITERAL.test(value) || NAMED_COLOURS.test(bareValue))
    return `colour outside the tokens: ${property}: ${value}`;
  if (value.includes('!important')) return `!important: ${property}: ${value}`;
  if (PHYSICAL_PROPERTY.test(property)) return `physical property, use the logical one: ${property}`;
  if (/^(text-align|float|clear)$/.test(property) && /^(left|right)$/.test(value)) {
    return `physical value, use start or end: ${property}: ${value}`;
  }
  if (property === 'font' && value !== 'inherit') return `font shorthand outside the tokens: ${value}`;
  const rule = TOKEN_ONLY.get(property);
  if (rule && !rule.words.includes(value) && !new RegExp(`^var\\(${rule.prefix}[\\w-]+\\)$`).test(value)) {
    return `${property} must use a ${rule.prefix}* token: ${value}`;
  }
  if (/radius$/.test(property) && value !== '0' && !/^var\(--radius[\w-]*\)$/.test(value)) {
    return `${property} must use a --radius token: ${value}`;
  }
  if (SPACING_PROPERTY.test(property) && LITERAL_LENGTH.test(bareValue)) {
    return `spacing must use a --space-* token: ${property}: ${value}`;
  }
  const unknown = [...value.matchAll(/var\((--[\w-]+)/g)].find(
    (m) => !tokens.has(m[1]) && !POSITIONER_VARIABLES.has(m[1]),
  );
  return unknown ? `unknown token: ${unknown[1]}` : null;
}

/** Checks one style sheet against the tokens of the light theme. */
export function checkCss(css, tokens) {
  const clean = blankComments(css);
  const problems = [];
  for (const m of clean.matchAll(/(?<=[{;}\s])([a-z-]+)\s*:\s*([^;{}]+?)\s*(?=[;}])/g)) {
    const message = declarationProblem(m[1], m[2], tokens);
    if (message) problems.push({ line: lineOf(clean, m.index), message });
  }
  return problems;
}

/**
 * Checks the CSS that Tailwind generated for one utility by the rules of our own style sheets.
 * Tailwind's own custom properties (`--tw-*`) and its `@property` registrations are its
 * machinery, not values of the design, so they are left out.
 */
function checkGeneratedCss(css, tokens) {
  const clean = blankComments(css).replace(/@property[^{]*\{[^{}]*\}/g, '');
  const problems = [];
  for (const m of clean.matchAll(/(?<=[{;}\s])([a-z-]+)\s*:\s*([^;{}]+?)\s*(?=[;}])/g)) {
    if (m[1].startsWith('--')) continue;
    const value = m[2].replace(TAILWIND_VARIABLE, '').trim();
    if (!/[\w#]/.test(value.replace(/^[\s,]+|[\s,]+$/g, ''))) continue;
    const message = declarationProblem(m[1], value, tokens);
    if (message) problems.push(message);
  }
  return problems;
}

/** Splits a class into its variants and the utility, at the colons outside brackets. */
function variantsAndUtility(className) {
  const parts = [];
  let depth = 0;
  let start = 0;
  for (let i = 0; i < className.length; i++) {
    if ('[('.includes(className[i])) depth++;
    if ('])'.includes(className[i])) depth--;
    if (className[i] === ':' && depth === 0) {
      parts.push(className.slice(start, i));
      start = i + 1;
    }
  }
  return { variants: parts, utility: className.slice(start) };
}

// A variant with brackets may only name a state or a part, never a value (spec 123, D8).
const STRUCTURAL_VARIANT = /^(?:(?:group|peer)-)?(?:data|aria)-\[[^\]]+\]$|^\[&[^\]]*\]$/;
const PHYSICAL_UTILITY =
  /^(?:[mp][lrtb]|scroll-[mp][lrtb]|left|right|top|bottom|w|h|min-w|max-w|min-h|max-h|size|rounded-(?:[lrtb]|tl|tr|bl|br)|border-[lrtb])(?:-|$)|^(?:text|float|clear)-(?:left|right)$/;
const SPACING_FAMILIES = [
  'p',
  'px',
  'py',
  'ps',
  'pe',
  'pbs',
  'pbe',
  'm',
  'mx',
  'my',
  'ms',
  'me',
  'mbs',
  'mbe',
  'gap',
  'gap-x',
  'gap-y',
  'space-x',
  'space-y',
  'inset',
  'inset-x',
  'inset-y',
  'start',
  'end',
  'inline',
  'block',
  'min-inline',
  'max-inline',
  'min-block',
  'max-block',
  'scroll-p',
  'scroll-ps',
  'scroll-pe',
  'scroll-m',
  'scroll-ms',
  'scroll-me',
];
const SPACING_UTILITY = new RegExp(
  `^-?(${[...SPACING_FAMILIES].sort((a, b) => b.length - a.length).join('|')})-(.+)$`,
);
const COLOUR_KEYWORDS = new Set(['black', 'white', 'current', 'transparent', 'inherit']);

/** The spacing steps that are tokens: --space-2-5 is the step 2.5 of p-2.5. */
function spacingSteps(tokens) {
  const steps = [...tokens.keys()]
    .filter((name) => /^--space-\d/.test(name))
    .map((name) => name.slice('--space-'.length).replace('-', '.'));
  return new Set(['0', ...steps]);
}

/** The rules a utility breaks by how it is written, before Tailwind is asked about it. */
function utilitySyntaxProblems(className, tokens) {
  const { variants, utility } = variantsAndUtility(className);
  const problems = [];
  if (utility.startsWith('!') || utility.endsWith('!')) problems.push(`important flag: ${className}`);
  const bare = utility.replace(/^!|!$/g, '');
  if (variants.includes('dark')) problems.push(`dark variant, the tokens hold both themes: ${className}`);
  const valueVariant = variants.find((v) => /[[(]/.test(v) && !STRUCTURAL_VARIANT.test(v));
  if (valueVariant) problems.push(`variant with a value of its own: ${className}`);
  if (bare.includes('[')) problems.push(`value in square brackets, outside the tokens: ${className}`);
  if (bare.includes('(')) problems.push(`value in parentheses, outside the tokens: ${className}`);
  const slash = bare.indexOf('/');
  if (slash > 0) {
    const base = bare.slice(0, slash);
    const names = [...base.matchAll(/-/g)].map((m) => base.slice(m.index + 1));
    if (names.some((name) => tokens.has(`--color-${name}`) || COLOUR_KEYWORDS.has(name)))
      problems.push(`opacity modifier on a colour, make the shade a token: ${className}`);
  }
  const unsigned = bare.replace(/^-/, '');
  if (PHYSICAL_UTILITY.test(unsigned)) problems.push(`physical utility, use the logical one: ${className}`);
  const spacing = bare.match(SPACING_UTILITY);
  if (spacing && /^(\d|px$)/.test(spacing[2]) && !spacingSteps(tokens).has(spacing[2])) {
    problems.push(`spacing must be a --space-* step: ${className}`);
  }
  return problems;
}

/**
 * The problems of one class that no style sheet of ours defines, which makes it a Tailwind
 * utility: the rules of how it is written, then whether Tailwind generates anything for it from
 * our theme, then the CSS it generates, by the rules of our own style sheets. `utilities.generate`
 * answers as Tailwind's compiler does: the CSS of each class, or null.
 */
export function checkUtility(className, utilities) {
  const syntax = utilitySyntaxProblems(className, utilities.tokens);
  if (syntax.length > 0) return syntax;
  const [css] = utilities.generate([className]);
  if (css === null) return [`class without a style: ${className}`];
  utilities.used?.push(css);
  return checkGeneratedCss(css, utilities.tokens).map((message) => `${className}: ${message}`);
}

/** Checks the classes a style sheet applies with @apply, which must all be utilities. */
export function checkApply(css, utilities) {
  const clean = blankComments(css);
  return [...clean.matchAll(/@apply\s+([^;}]+)/g)].flatMap((m) =>
    m[1]
      .trim()
      .split(/\s+/)
      .flatMap((className) => checkUtility(className, utilities))
      .map((message) => ({ line: lineOf(clean, m.index), message })),
  );
}

/**
 * A class of our style sheets that Tailwind can also generate would get a second rule in the
 * utilities layer, which beats ours wherever the word appears in a source file.
 */
export function checkCollisions(classNames, utilities) {
  const names = [...classNames];
  const generated = utilities.generate(names);
  return names
    .filter((_, i) => generated[i] !== null)
    .map((name) => ({ line: 1, message: `class that Tailwind also generates, rename it: ${name}` }));
}

/** Without Tailwind installed, nothing is a utility: every class needs a style of ours. */
const NO_UTILITIES = { tokens: new Map(), generate: (names) => names.map(() => null) };

/** The theme of Tailwind only names tokens for it; naming a token there is no use of it. */
const withoutThemeBlocks = (css) => blankComments(css).replace(/@theme[^{]*\{[^{}]*\}/g, '');

/** Every token must be used, so the list stays the truth about the design. */
export function checkUnusedTokens(tokens, styleSheets) {
  const everything = styleSheets.map(withoutThemeBlocks).join('\n');
  return [...tokens.keys()]
    .filter((name) => !everything.includes(`var(${name})`))
    .map((name) => ({ line: 1, message: `unused token: ${name}` }));
}

export function classNamesIn(css) {
  const clean = blankComments(css).replace(/\{[^{}]*\}/g, '{}');
  return new Set([...clean.matchAll(/\.(-?[_a-zA-Z][\w-]*)/g)].map((m) => m[1]));
}

function classesInLiteral(node) {
  if (ts.isStringLiteralLike(node)) return node.text.split(/\s+/);
  const text = node.text ?? '';
  const words = text.split(/\s+/);
  // A word touching a ${} is only half a class name.
  if (!ts.isTemplateHead(node) && !/^\s/.test(text)) words.shift();
  if (!ts.isTemplateTail(node) && !/\s$/.test(text)) words.pop();
  return words;
}

function collectClasses(node, found) {
  if (ts.isConditionalExpression(node)) {
    collectClasses(node.whenTrue, found);
    collectClasses(node.whenFalse, found);
    return;
  }
  // The names of a variant table (`size: { sm: '…' }`) are keys, not classes.
  if (ts.isPropertyAssignment(node)) {
    collectClasses(node.initializer, found);
    return;
  }
  if (
    ts.isStringLiteralLike(node) ||
    ts.isTemplateHead(node) ||
    ts.isTemplateMiddle(node) ||
    ts.isTemplateTail(node)
  ) {
    found.push(...classesInLiteral(node).filter(Boolean));
  }
  ts.forEachChild(node, (child) => collectClasses(child, found));
}

// The helpers that join class names (components/ui/cn.ts and variants.ts, spec 123).
const CLASS_HELPERS = new Set(['cn', 'variants']);

/** Whether a node lies in a className attribute, whose classes are checked there already. */
function insideClassName(node) {
  for (let at = node.parent; at; at = at.parent) {
    if (ts.isJsxAttribute(at)) return at.name.getText() === 'className';
  }
  return false;
}

/**
 * The semantic colours of tokens.css (spec 123, D10). The legacy sheets keep the older names,
 * so a semantic name there is most likely an older name that wave UI1 gave a new meaning.
 */
export const SEMANTIC_COLOURS = [
  '--color-background',
  '--color-foreground',
  '--color-foreground-strong',
  '--color-muted-foreground',
  '--color-muted',
  '--color-accent',
  '--color-sidebar',
  '--color-border',
  '--color-input',
  '--color-primary',
  '--color-primary-hover',
  '--color-primary-tint',
  '--color-primary-foreground',
  '--color-destructive',
  '--color-destructive-tint',
  '--color-success-tint',
];

/** The sheets that app.css imports into the legacy layer, by file name. */
export function legacySheets(entryCss) {
  const imports = blankComments(entryCss).matchAll(/@import\s+['"]\.\/([\w-]+\.css)['"]\s+layer\(legacy\)/g);
  return [...imports].map((m) => m[1]);
}

/** Refuses a semantic colour in a legacy sheet (spec 123, D14). */
export function checkLegacyColours(css) {
  const clean = blankComments(css);
  return [...clean.matchAll(/var\((--color-[\w-]+)/g)]
    .filter((m) => SEMANTIC_COLOURS.includes(m[1]))
    .map((m) => ({
      line: lineOf(clean, m.index),
      message: `semantic colour in a legacy sheet: ${m[1]}; use its older name, or move the rule out of the legacy layer`,
    }));
}

/** The classes wave UI1 renamed because Tailwind generates a utility of the same name (D14). */
const RETIRED_CLASSES = new Map([
  ['grow', 'spread'],
  ['grid', 'tiled'],
  ['table-cell', 'cell-corner'],
]);

function retiredClassProblem(className) {
  const zoom = /^zoom-(\d+)$/.exec(className);
  const renamed = zoom ? `zoom-step-${zoom[1]}` : RETIRED_CLASSES.get(className);
  return renamed && `class renamed in wave UI1 (spec 123, D14): ${className}, use ${renamed}`;
}

/**
 * Checks one source file: no colours, glyphs or browser dialogs of its own, and every class
 * either defined in src/design or a utility that Tailwind generates from our theme.
 */
export function checkSource(file, source, classNames, utilities = NO_UTILITIES) {
  const tree = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  const problems = [];
  const report = (node, message) => {
    problems.push({ line: tree.getLineAndCharacterOfPosition(node.getStart()).line + 1, message });
  };
  const checkClasses = (node, holder) => {
    const found = [];
    collectClasses(holder, found);
    for (const className of found) {
      const retired = retiredClassProblem(className);
      if (retired) {
        report(node, retired);
        continue;
      }
      if (classNames.has(className)) continue;
      for (const message of checkUtility(className, utilities)) report(node, message);
    }
  };
  const visit = (node) => {
    if (ts.isJsxAttribute(node)) {
      const name = node.name.getText();
      if (name === 'style') report(node, 'inline style: use a class from src/design');
      if (name === 'className' && node.initializer) checkClasses(node, node.initializer);
    }
    if (ts.isCallExpression(node) && CLASS_HELPERS.has(node.expression.getText()) && !insideClassName(node)) {
      for (const argument of node.arguments) checkClasses(node, argument);
    }
    if (
      (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) &&
      node.tagName.getText() === 'svg'
    ) {
      const path = file.replaceAll('\\', '/');
      if (!DRAWING_FILES.some((name) => path.endsWith(name))) report(node, `svg outside ${ICONS_FILE}`);
    }
    if (
      ts.isCallExpression(node) &&
      BROWSER_DIALOGS.has(node.expression.getText().replace(/^window\./, ''))
    ) {
      report(node, `browser dialog: use ConfirmDialog or Dialog instead of ${node.expression.getText()}`);
    }
    if (ts.isJsxText(node) || ts.isStringLiteralLike(node)) {
      if (PICTOGRAPH.test(node.text)) report(node, `glyph used as an icon: ${node.text.trim()}`);
      if (/^(#[0-9a-f]{3,8}|(rgb|hsl)a?\(.*)$/i.test(node.text.trim()))
        report(node, `colour outside the tokens: ${node.text}`);
    }
    ts.forEachChild(node, visit);
  };
  visit(tree);
  return problems;
}

/** A screen without an approved picture could drift without anyone noticing. */
export function checkScreenPictures(viewSources, pictureTests) {
  const screens = viewSources.flatMap((source) =>
    [...source.matchAll(/export function (\w+View)\(/g)].map((m) => m[1]),
  );
  return screens
    .filter((screen) => !pictureTests.includes(`${screen}:`))
    .map((screen) => ({ line: 1, message: `screen without a picture: add a test named '${screen}: ...'` }));
}

function filesBelow(directory) {
  return readdirSync(directory).flatMap((name) => {
    const path = join(directory, name);
    return statSync(path).isDirectory() ? filesBelow(path) : [path];
  });
}

/**
 * Tailwind's compiler with our theme, when Tailwind is installed and the style sheets import it
 * (from wave UI1; the spike of UI0 proved it). Without it, nothing counts as a utility.
 */
async function loadUtilities(tokens) {
  if (!existsSync(TAILWIND_ENTRY)) return NO_UTILITIES;
  const entry = readFileSync(TAILWIND_ENTRY, 'utf8');
  // Either quote: a formatter that swapped them must not turn the compiler off unnoticed.
  if (!/['"]tailwindcss\//.test(entry)) return NO_UTILITIES;
  const tailwind = await import('@tailwindcss/node');
  const system = await tailwind.__unstable__loadDesignSystem(entry, { base: resolve(DESIGN_DIRECTORY) });
  return { tokens, generate: (names) => system.candidatesToCss(names) };
}

async function checkProject() {
  const report = (file, problems) => problems.map((p) => `${file}:${p.line}: ${p.message}`);
  const tokenCss = readFileSync(TOKENS_FILE, 'utf8');
  const tokens = parseTokens(tokenCss);
  // `used` collects the CSS of every utility the code uses: a token is used when one was generated from it.
  const utilities = { ...(await loadUtilities(tokens.light)), used: [] };
  const styleFiles = filesBelow(DESIGN_DIRECTORY).filter((f) => f.endsWith('.css'));
  const sheets = new Map(styleFiles.map((file) => [file, readFileSync(file, 'utf8')]));
  const classNames = new Set([...sheets.values()].flatMap((css) => [...classNamesIn(css)]));
  const outsideDesign = filesBelow('src').filter((f) => f.endsWith('.css') && !styleFiles.includes(f));
  const sources = filesBelow('src').filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f));
  const views = filesBelow(VIEWS_DIRECTORY).map((file) => readFileSync(file, 'utf8'));
  const sheetProblems = styleFiles
    .filter((file) => file.replaceAll('\\', '/') !== TOKENS_FILE)
    .flatMap((file) => [
      ...report(file, checkCss(sheets.get(file), tokens.light)),
      ...report(file, checkApply(sheets.get(file), utilities)),
    ]);
  const legacyProblems = legacySheets(readFileSync(TAILWIND_ENTRY, 'utf8')).flatMap((name) => {
    const file = join(DESIGN_DIRECTORY, name);
    return report(file, checkLegacyColours(readFileSync(file, 'utf8')));
  });
  const sourceProblems = sources.flatMap((file) =>
    report(file, checkSource(file, readFileSync(file, 'utf8'), classNames, utilities)),
  );
  return [
    ...report(PICTURES_FILE, checkScreenPictures(views, readFileSync(PICTURES_FILE, 'utf8'))),
    ...report(TOKENS_FILE, checkContrast(tokens)),
    ...report(TOKENS_FILE, checkUnusedTokens(tokens.light, [...sheets.values(), ...utilities.used])),
    ...report(DESIGN_DIRECTORY, checkCollisions(classNames, utilities)),
    ...outsideDesign.map((file) => `${file}: style sheet outside ${DESIGN_DIRECTORY}`),
    ...sheetProblems,
    ...legacyProblems,
    ...sourceProblems,
  ];
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const problems = await checkProject();
  for (const problem of problems) console.error(problem);
  if (problems.length > 0) {
    console.error(`${problems.length} design problem(s). The standard is docs/design/README.md.`);
    process.exit(1);
  }
  console.log('Design OK');
}
