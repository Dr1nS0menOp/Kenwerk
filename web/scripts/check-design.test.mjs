// SPDX-License-Identifier: Apache-2.0
// A check nobody has seen fail proves nothing: every rule of the design standard
// is shown here to catch a violation, and to leave correct code alone.
import { describe, expect, it } from 'vitest';
import {
  checkApply,
  checkCollisions,
  checkContrast,
  checkCss,
  checkLegacyColours,
  checkScreenPictures,
  checkSource,
  checkUnusedTokens,
  checkUtility,
  classNamesIn,
  CONTRAST_PAIRS,
  contrastRatio,
  legacySheets,
  parseContrastPairs,
  parseTokens,
  SEMANTIC_COLOURS,
} from './check-design.mjs';

const tokens = new Map([
  ['--color-ink', '#000000'],
  ['--space-2', '8px'],
  ['--text-ui', '1rem'],
  ['--font-sans', 'sans-serif'],
  ['--weight-strong', '600'],
  ['--leading-ui', '1.5'],
  ['--radius', '4px'],
  ['--shadow-menu', 'none'],
  ['--layer-menu', '10'],
]);

const inRule = (declaration) => `.thing {\n  ${declaration};\n}\n`;
const messages = (problems) => problems.map((p) => p.message).join('\n');

describe('style sheets', () => {
  it.each([
    ['a hexadecimal colour', 'color: #ff0000', /colour outside/],
    ['a short hexadecimal colour in a border', 'border: 1px solid #f00', /colour outside/],
    ['an rgb colour', 'background: rgb(0 0 0)', /colour outside/],
    ['a named colour', 'background: white', /colour outside/],
    ['a font size of its own', 'font-size: 14px', /--text-/],
    ['a font family of its own', 'font-family: Arial', /--font-/],
    ['a font shorthand', 'font: 12px Arial', /shorthand/],
    ['a weight of its own', 'font-weight: 500', /--weight-/],
    ['a line height of its own', 'line-height: 1.3', /--leading-/],
    ['a shadow of its own', 'box-shadow: 0 0 4px var(--color-ink)', /--shadow-/],
    ['a layer of its own', 'z-index: 99', /--layer-/],
    ['a corner of its own', 'border-radius: 3px', /--radius/],
    ['a margin of its own', 'margin-block: 13px', /--space-/],
    ['a padding of its own', 'padding: 1rem var(--space-2)', /--space-/],
    ['a gap of its own', 'gap: 5px', /--space-/],
    ['a physical margin', 'margin-left: var(--space-2)', /logical/],
    ['a physical width', 'width: 10rem', /logical/],
    ['a physical position', 'left: 0', /logical/],
    ['physical alignment', 'text-align: left', /start or end/],
    ['an unknown token', 'color: var(--color-nope)', /unknown token/],
    ['important', 'color: var(--color-ink) !important', /!important/],
    [
      'a colour the browser mixes',
      'color: color-mix(in oklab, var(--color-ink) 80%, transparent)',
      /color-mix/,
    ],
  ])('refuses %s', (_name, declaration, expected) => {
    expect(messages(checkCss(inRule(declaration), tokens))).toMatch(expected);
  });

  it('accepts what the standard asks for', () => {
    const css = `.thing:hover {
      color: var(--color-ink);
      margin-block: 0 var(--space-2);
      padding: var(--space-2);
      inset-block-start: calc(100% + var(--space-2));
      border: 1px solid transparent;
      border-radius: var(--radius);
      font: inherit;
      font-size: var(--text-ui);
      text-align: start;
      box-shadow: none;
    }
    @media (max-width: 50rem) { .thing { gap: 0; } }`;
    expect(checkCss(css, tokens)).toEqual([]);
  });

  it('accepts the room Base UI measures on a positioner, and nothing else outside the tokens', () => {
    expect(checkCss(inRule('max-block-size: var(--available-height)'), tokens)).toEqual([]);
    expect(messages(checkCss(inRule('max-block-size: var(--available-room)'), tokens))).toMatch(
      /unknown token/,
    );
  });

  it('reports the line of a violation', () => {
    expect(checkCss(`/* one\n two */\n${inRule('color: #123456')}`, tokens)[0].line).toBe(4);
  });

  it('does not count a token named only in the theme of Tailwind as used', () => {
    const unused = checkUnusedTokens(new Map([['--color-ink', '#000000']]), [
      '@theme inline reference {\n  --color-ink: var(--color-ink);\n}',
    ]);
    expect(messages(unused)).toBe('unused token: --color-ink');
  });

  it('counts a token as used when a utility in the code was generated from it', () => {
    const generated = '.text-ink { color: var(--color-ink); }';
    expect(checkUnusedTokens(new Map([['--color-ink', '#000000']]), [generated])).toEqual([]);
  });

  it('finds tokens nothing uses', () => {
    const unused = checkUnusedTokens(
      new Map([
        ['--space-1', '4px'],
        ['--space-2', '8px'],
      ]),
      ['.a { gap: var(--space-1); }'],
    );
    expect(messages(unused)).toBe('unused token: --space-2');
  });

  it('reads class names from selectors, not from values', () => {
    const names = classNamesIn('.a.b:hover, .c > .d { margin: 0.5rem; background: url(x.png); }');
    expect([...names].sort()).toEqual(['a', 'b', 'c', 'd']);
  });
});

describe('contrast', () => {
  it('computes the WCAG ratio', () => {
    expect(contrastRatio('#000000', '#ffffff')).toBeCloseTo(21, 1);
    expect(contrastRatio('#ffffff', '#ffffff')).toBeCloseTo(1, 5);
    expect(contrastRatio('#777777', '#ffffff')).toBeCloseTo(4.48, 1);
  });

  const css = `:root { --color-a: light-dark(#777777, #333333); --color-b: light-dark(#ffffff, #000000); }`;

  it('reads a colour with commas inside light-dark', () => {
    const { light, dark } = parseTokens(
      ':root { --color-a: light-dark(rgb(1, 2, 3), rgb(4, 5, 6)); --size: 1px; }',
    );
    expect(light.get('--color-a')).toBe('rgb(1, 2, 3)');
    expect(dark.get('--color-a')).toBe('rgb(4, 5, 6)');
    expect(dark.get('--size')).toBe('1px');
  });

  const pair = (foreground, background, minimum) => ({ foreground, background, minimum });

  it('checks the light and the dark theme separately', () => {
    const problems = messages(checkContrast(parseTokens(css), [pair('--color-a', '--color-b', 4.5)]));
    expect(problems).toMatch(/light: --color-a on --color-b is 4\.48:1/);
    expect(problems).toMatch(/dark: --color-a on --color-b is 1\.66:1/);
  });

  it('accepts a pair that passes', () => {
    expect(checkContrast(parseTokens(css), [pair('--color-a', '--color-b', 1.5)])).toEqual([]);
  });

  it('refuses a pair without a token', () => {
    expect(messages(checkContrast(parseTokens(css), [pair('--color-nope', '--color-b', 3)]))).toMatch(
      /no such token/,
    );
  });

  it('follows a token that names another one, in each theme', () => {
    const aliased = `:root { --color-a: var(--color-grey); --color-grey: light-dark(#777777, #333333);
      --color-b: var(--color-page); --color-page: light-dark(#ffffff, #000000); }`;
    const problems = messages(checkContrast(parseTokens(aliased), [pair('--color-a', '--color-b', 4.5)]));
    expect(problems).toMatch(/light: --color-a on --color-b is 4\.48:1/);
    expect(problems).toMatch(/dark: --color-a on --color-b is 1\.66:1/);
  });

  it('refuses a token that names a missing token or itself, instead of passing it', () => {
    const broken = `:root { --color-a: var(--color-gone); --color-b: var(--color-c); --color-c: var(--color-b);
      --color-d: #ffffff; }`;
    const tokens = parseTokens(broken);
    expect(messages(checkContrast(tokens, [pair('--color-a', '--color-d', 1)]))).toMatch(/no such token/);
    expect(messages(checkContrast(tokens, [pair('--color-b', '--color-d', 1)]))).toMatch(/no such token/);
  });

  it('refuses a value that is no hexadecimal colour, instead of passing it', () => {
    const named = ':root { --color-a: rgb(0 0 0); --color-b: #ffffff; }';
    expect(messages(checkContrast(parseTokens(named), [pair('--color-a', '--color-b', 1)]))).toMatch(
      /not a hexadecimal colour: --color-a/,
    );
  });
});

describe('the contrast pairs file', () => {
  it('holds the pairs as token names and minimum ratios', () => {
    const pairs = parseContrastPairs(
      '{"pairs": [{"foreground": "--color-a", "background": "--color-b", "minimum": 4.5}]}',
    );
    expect(pairs).toEqual([{ foreground: '--color-a', background: '--color-b', minimum: 4.5 }]);
  });

  it.each([
    ['no list of pairs', '{}'],
    ['a pair without a minimum', '{"pairs": [{"foreground": "--color-a", "background": "--color-b"}]}'],
    [
      'a minimum below 1',
      '{"pairs": [{"foreground": "--color-a", "background": "--color-b", "minimum": 0}]}',
    ],
    [
      'a name that is no token',
      '{"pairs": [{"foreground": "ink", "background": "--color-b", "minimum": 3}]}',
    ],
  ])('refuses %s', (_name, text) => {
    expect(() => parseContrastPairs(text)).toThrow(/contrast-pairs\.json/);
  });

  it('is the list the project is checked against, and names only colour tokens', () => {
    expect(CONTRAST_PAIRS.length).toBeGreaterThan(50);
    expect(CONTRAST_PAIRS.every((p) => p.foreground.startsWith('--color-'))).toBe(true);
  });
});

describe('pictures of screens', () => {
  const views = [
    'export function HomeView({ me }) {}\nfunction Helper() {}',
    'export function TrashView() {}',
  ];

  it('refuses a screen without a picture', () => {
    const problems = messages(checkScreenPictures(views, "test('HomeView: the start screen', ...)"));
    expect(problems).toMatch(/TrashView/);
    expect(problems).not.toMatch(/HomeView/);
  });

  it('accepts screens that all have one', () => {
    expect(checkScreenPictures(views, "test('HomeView: a', ...); test(`TrashView: b`, ...)")).toEqual([]);
  });
});

describe('source files', () => {
  const known = new Set(['row', 'primary', 'menu-list']);
  const check = (source, file = 'src/views/x.tsx') => messages(checkSource(file, source, known));

  it.each([
    ['an inline style', '<p style={{ margin: 0 }} />', /inline style/],
    ['a class without a style', '<p className="nope" />', /class without a style: nope/],
    ['such a class in an expression', '<p className={on ? "row" : "nope"} />', /nope/],
    ['such a class in a template', '<p className={`nope ${x}`} />', /nope/],
    ['an svg outside the icon set', '<svg viewBox="0 0 1 1" />', /svg outside/],
    ['window.confirm', 'window.confirm("x")', /browser dialog/],
    ['window.prompt', 'window.prompt("x")', /browser dialog/],
    ['alert', 'alert("x")', /browser dialog/],
    ['an emoji in text', '<p>🔗</p>', /glyph/],
    ['an arrow in text', '<p>a → b</p>', /glyph/],
    ['a glyph in a string', 'const icon = "☑";', /glyph/],
    ['a colour in code', 'const colour = "#1d5fbf";', /colour outside/],
  ])('refuses %s', (_name, source, expected) => {
    expect(check(source)).toMatch(expected);
  });

  it('accepts correct code, and half a class name in a template', () => {
    const source = '<a href="#main" className={`row tint-${n} primary`}>{t("x")} · {y}</a>';
    expect(check(source)).toBe('');
  });

  it('does not take the string a condition compares for a class', () => {
    expect(check('<p className={target === "in:" + id ? "row" : "primary"} />')).toBe('');
  });

  it('allows svg in the icon set only', () => {
    expect(check('<svg viewBox="0 0 1 1" />', 'src/components/icons.tsx')).toBe('');
  });
});

// Tailwind's utilities (ADR-059, spec 123). The check does not load Tailwind here: a stand-in
// compiler answers with the CSS Tailwind writes for our theme, so every rule is seen to fail
// without the packages installed. The spike of UI0 ran the same rules on the real compiler.
const themeTokens = new Map([
  ...tokens,
  ['--color-accent', '#1d5fbf'],
  ['--space-0-5', '2px'],
  ['--space-2-5', '10px'],
  ['--space-4', '16px'],
]);
const GENERATED = new Map([
  ['flex', '.flex { display: flex; }'],
  ['grid', '.grid { display: grid; }'],
  ['text-ink', '.text-ink { color: var(--color-ink); }'],
  ['bg-accent', '.bg-accent { background-color: var(--color-accent); }'],
  ['p-2', '.p-2 { padding: var(--space-2); }'],
  ['ms-2', '.ms-2 { margin-inline-start: var(--space-2); }'],
  ['z-10', '.z-10 { z-index: 10; }'],
  ['duration-120', '.duration-120 { --tw-duration: 120ms; transition-duration: 120ms; }'],
  ['sr-only', '.sr-only { position: absolute; width: 1px; height: 1px; }'],
  [
    'shadow-menu',
    '.shadow-menu { --tw-shadow: var(--shadow-menu); box-shadow: var(--tw-inset-shadow), var(--tw-ring-shadow, ), var(--tw-shadow); }\n@property --tw-shadow { syntax: "*"; inherits: false; initial-value: 0 0 #0000; }',
  ],
  [
    'border',
    '.border { border-style: var(--tw-border-style); border-width: 1px; }\n@property --tw-border-style { syntax: "*"; inherits: false; initial-value: solid; }',
  ],
]);
const utilities = {
  tokens: themeTokens,
  generate: (names) => names.map((name) => GENERATED.get(name.split(':').pop()) ?? null),
};
const noCompiler = { tokens: themeTokens, generate: (names) => names.map(() => null) };

describe('utilities', () => {
  const problems = (className, with_ = utilities) => checkUtility(className, with_).join('\n');

  it.each([
    ['the important flag at the end', 'text-ink!', /important/],
    ['the important flag in front', '!text-ink', /important/],
    ['a dark variant', 'dark:text-ink', /dark/],
    ['a dark variant behind another', 'hover:dark:text-ink', /dark/],
    ['an arbitrary length', 'w-[13px]', /square brackets/],
    ['an arbitrary colour', 'bg-[#fff]', /square brackets/],
    ['an arbitrary property', '[mask-type:luminance]', /square brackets/],
    ['a variable in parentheses', 'p-(--space-2)', /parentheses/],
    ['an arbitrary breakpoint', 'min-[600px]:flex', /variant/],
    ['an opacity modifier on a colour token', 'bg-accent/50', /opacity/],
    ['an opacity modifier on a colour keyword', 'text-black/50', /opacity/],
    ['a physical margin', 'ml-2', /logical/],
    ['a physical padding at the top', 'pt-2', /logical/],
    ['a physical position', 'left-2', /logical/],
    ['a physical width', 'w-4', /logical/],
    ['a physical height', 'h-4', /logical/],
    ['physical alignment', 'text-left', /logical/],
    ['a physical corner', 'rounded-l-card', /logical/],
    ['a physical border', 'border-r', /logical/],
    ['a physical float', 'float-right', /logical/],
    ['a spacing step that is no token', 'p-7', /--space-/],
    ['a spacing of one pixel', 'p-px', /--space-/],
    ['a gap that is no token', 'gap-13', /--space-/],
    ['a class Tailwind does not generate', 'text-gray-500', /class without a style/],
    ['a layer of its own, in what Tailwind generates', 'z-10', /--layer-/],
    ['a duration of its own, in what Tailwind generates', 'duration-120', /--motion-/],
    ['a physical property, in what Tailwind generates', 'sr-only', /logical/],
  ])('refuses %s', (_name, className, expected) => {
    expect(problems(className)).toMatch(expected);
  });

  it.each([
    ['a layout utility', 'flex'],
    ['a colour token', 'text-ink'],
    ['a spacing token', 'p-2'],
    ['a logical spacing token', 'ms-2'],
    ['a state variant', 'hover:text-ink'],
    ['a structural data variant', 'data-[open]:text-ink'],
    ['a structural aria variant', 'aria-[expanded=true]:text-ink'],
    ['a structural group variant', 'group-data-[open]:flex'],
    ['a structural selector variant', '[&_svg]:flex'],
    ['a shadow token, with what Tailwind adds around it', 'shadow-menu'],
    ['a border, with what Tailwind adds around it', 'border'],
  ])('accepts %s', (_name, className) => {
    expect(problems(className)).toBe('');
  });

  it('judges the syntax without the compiler, and refuses what it cannot generate', () => {
    expect(problems('ml-2', noCompiler)).toMatch(/logical/);
    expect(problems('flex', noCompiler)).toMatch(/class without a style/);
  });

  it('accepts spacing steps that are tokens, zero and auto', () => {
    for (const className of ['p-2.5', '-m-0.5', 'p-0', 'm-auto', 'inline-4', 'inline-flex']) {
      expect(checkUtility(className, noCompiler).join('\n')).not.toMatch(/--space-/);
    }
  });

  it('checks the classes of a source file as utilities when no style sheet defines them', () => {
    const known = new Set(['menu-list']);
    const check = (source) => messages(checkSource('src/views/x.tsx', source, known, utilities));
    expect(check('<p className="menu-list flex ms-2" />')).toBe('');
    expect(check('<p className="menu-list ml-2" />')).toMatch(/logical/);
  });

  it('checks the class names given to cn and variants, not only className', () => {
    const known = new Set(['cn-button']);
    const check = (source) => messages(checkSource('src/components/ui/x.tsx', source, known, utilities));
    expect(check("const a = cn('cn-button', on && 'ml-2');")).toMatch(/logical/);
    expect(
      check("const b = variants({ base: 'cn-button', variants: { size: { 'sm-x': 'nope' } } });"),
    ).toMatch(/class without a style: nope/);
    expect(
      check("const c = variants({ base: 'cn-button flex', variants: { size: { 'sm-x': 'p-2' } } });"),
    ).toBe('');
  });

  it('checks what a style sheet applies with @apply', () => {
    expect(messages(checkApply('.cn-button {\n  @apply flex ml-2;\n}', utilities))).toMatch(/logical/);
    expect(checkApply('.cn-button {\n  @apply flex ms-2;\n}', utilities)).toEqual([]);
    expect(messages(checkApply('.cn-button { @apply flex; }', noCompiler))).toMatch(
      /class without a style: flex/,
    );
  });

  it('refuses a semantic class that Tailwind would also generate, in a layer above it', () => {
    expect(messages(checkCollisions(new Set(['grid', 'menu-list']), utilities))).toBe(
      'class that Tailwind also generates, rename it: grid',
    );
  });
});

describe('the names wave UI1 retired or gave a new meaning', () => {
  it.each([
    ['grow', /renamed in wave UI1.*spread/],
    ['grid', /renamed in wave UI1.*tiled/],
    ['table-cell', /renamed in wave UI1.*cell-corner/],
    ['zoom-120', /renamed in wave UI1.*zoom-step-120/],
  ])('refuses the class %s in markup, though Tailwind would generate it', (className, expected) => {
    const generating = { tokens: themeTokens, generate: (names) => names.map((n) => `.${n} { order: 1; }`) };
    const source = `<p className="menu-list ${className}" />`;
    expect(messages(checkSource('src/views/x.tsx', source, new Set(['menu-list']), generating))).toMatch(
      expected,
    );
  });

  it('accepts the new names', () => {
    const known = new Set(['spread', 'tiled', 'cell-corner', 'zoom-step-120']);
    const source = '<p className="spread tiled cell-corner zoom-step-120" />';
    expect(checkSource('src/views/x.tsx', source, known, utilities)).toEqual([]);
  });

  it('finds the legacy sheets from the layer app.css imports them into', () => {
    const entry = `@import './tokens.css' layer(theme);\n@import './base.css' layer(legacy);
      @import "./layout.css" layer(legacy);\n@import './kenwerk-style.css' layer(components);`;
    expect(legacySheets(entry)).toEqual(['base.css', 'layout.css']);
  });

  it('refuses a semantic colour in a legacy sheet, whose rules use the older names', () => {
    const css = '.thing {\n  color: var(--color-muted);\n  background: var(--color-accent);\n}';
    const problems = messages(checkLegacyColours(css));
    expect(problems).toMatch(/semantic colour in a legacy sheet: --color-muted/);
    expect(problems).toMatch(/semantic colour in a legacy sheet: --color-accent/);
  });

  it('accepts the older names in a legacy sheet', () => {
    const css = '.thing {\n  color: var(--color-ink-muted);\n  background: var(--color-subtle-hover);\n}';
    expect(checkLegacyColours(css)).toEqual([]);
  });

  it('knows every semantic colour of tokens.css', () => {
    expect(SEMANTIC_COLOURS).toEqual(
      expect.arrayContaining(['--color-primary', '--color-muted', '--color-accent', '--color-background']),
    );
  });
});
