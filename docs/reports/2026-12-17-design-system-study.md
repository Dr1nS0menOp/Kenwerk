# Study: a component foundation, a design system and admin colours

Status: study, written on 2026-12-17 for the product owner. Nothing in it is built, and nothing in it is decided until the product owner answers the questions in section 8. It is meant to be committed as `docs/design/design-system-study.md`, beside the design standard (`docs/design/README.md`), and it leads to a new ADR (section 7, wave UI0).

Written for: the product owner, who decides on the look and on new dependencies, and the build sessions that will carry it out.

## What the product owner asked (2026-12-17)

- shadcn/ui may become the base, because the interface is not good enough today.
- The colours of the interface must be adjustable in the administration.
- A special library may be used for the statistics of the administration, such as BoardUI, and such libraries may be used for other things too, but the foundation comes first.
- Work it out as a concept and a design system first; the building comes later, on instructions.
- Keep the style of the familiar wiki, but revise it properly. With these UI parts it can become better than the reference app.

The product owner also sent a guide to UI libraries. Its main points: three layers (fundamentals, features, flair); avoid the recognisable default look of shadcn by theming it; Vaul is unmaintained, so use the Base UI drawer; cmdk has had no release since March 2025; mind the licences (React Bits and Animate UI are MIT with the Commons Clause, and BoardUI and affectUI have paid Pro tiers); every library adds weight; write the picks into `CLAUDE.md`. This study treats the guide as a pointer. Every claim about a library below was checked again at its own site, repository, the npm registry or the OpenSSF Scorecard service on 2026-12-17, and the source of each fact is named in the appendix.

## The short answer

1. **Foundation: shadcn/ui on Base UI, with Tailwind CSS v4 held to our tokens.** Base UI is shadcn's default primitive library since July 2026. It is one package with five direct dependencies, of which only three packages are new to Kenwerk, an OpenSSF Scorecard of 7.6 and an organisation behind it (MUI). It also brings a drawer, toasts, an autocomplete and a number field of its own, so Vaul, Sonner and cmdk are not needed. Tailwind's default theme is switched off and replaced by our tokens, so a utility class can only produce a value the design standard allows. The visual decisions of every component live in our own style sheet, in the same shape shadcn's own styles use (`cn-button-variant-default` and so on), so our design checks keep working.
2. **The migration is gradual.** The new engine first goes in under the existing screens with **no change to any of the 382 design pictures**, which proves that old and new can live side by side. Only then does the look change, in waves the product owner approves with before and after pictures.
3. **shadcn does not fit everywhere.** The document surface of the editor, the page tree, the charts, the icons and the animals stay our own. shadcn supplies the controls around them: menus, dialogs, popovers, the toolbar, forms and the rest.
4. **Admin colours build on what exists.** An administrator already picks an accent pair (ADM-014), which the server checks for contrast. That grows into a small theme: one brand colour (an optional separate colour for dark), the temperature of the greys, and a plain or a brand-coloured top bar, with presets, a live preview and a reset. The server derives every shade in OKLCH, checks the same pairs as `check-design.mjs`, offers the nearest colour that passes when one fails, and serves the result as a same-origin style sheet, which the CSP already allows. Everything is in the API; a change through an assistant goes through a pending action that the person approves (ADR-053).
5. **Feature layer:** Base UI's own toast, drawer and autocomplete; no number-animation library; our own `Chart` for the administration, with Recharts only as a measured fallback; no BoardUI; no date picker or table library before a real need. **Flair layer:** none in the product.
6. **Dependencies added by the foundation:** one runtime package (`@base-ui/react`, which brings three packages Kenwerk does not have yet: `@base-ui/utils`, `@floating-ui/react-dom` and `reselect`) and two build tools (`tailwindcss`, `@tailwindcss/vite`). That reverses ADR-021's "no new dependency: menus and dialogs are our own" and the "No Radix or other component library" line of `docs/dependencies.md`, so it needs the product owner's agreement and a new ADR.

---

## 1. Where we stand

### 1.1 The stack

| Part | Today | Where |
|---|---|---|
| Framework | React 19.3, TypeScript 6, Vite 8, TanStack Query, i18next | `web/package.json` |
| Editor | TipTap 3.35 on ProseMirror, Yjs for editing together, TipTap's BubbleMenu for the floating bars | `web/src/components/editor/` |
| Components | All our own: `Dialog`, `ConfirmDialog`, `Menu` (442 lines), `ContextMenu`, `Tabs`, `Switch`, `ChoiceTiles`, `SplitButton`, `Explain`, `useToast`, `SortTable`, `TableBox`, `ToolRow`, the tree (915 lines), `Chart` (371 lines) and about 110 more files in `components/` | `web/src/components/` |
| Styles | Ten hand-written style sheets, 152 kB raw and 25 kB gzip, the largest `layout.css` at 66 kB. No Tailwind, no CSS modules, no CSS-in-JS | `web/src/design/` |
| Tokens | One file, `tokens.css`: 13 type sizes, 14 spacing steps, 40 fixed sizes, 2 radii, 2 shadows, 5 layers, 1 motion duration and about 75 colours, each written once with `light-dark()` | `web/src/design/tokens.css` |
| Dark mode | `color-scheme: light dark` and `light-dark()` on every colour; a person's choice sets `data-theme` on the root (spec 009) | `tokens.css`, `preferences.ts` |
| Icons | Our own line drawings on a 24 by 24 grid, in one file; SVG is allowed only there, in `chart.tsx` and in `drawing.tsx` (ADR-026) | `components/icons.tsx` |
| Admin colour | An accent pair, typed as two hex codes. The server derives hover and tint by mixing in sRGB and refuses a pair whose ten contrast pairs fail (`settings.CheckAccent`). `appearance.ts` applies it with `setProperty` once `/appearance` has answered | `internal/settings/sections.go`, `web/src/appearance.ts`, `views/admin-look.tsx` |
| Font | System font; an imported WOFF or WOFF2 replaces `--font-sans` at run time, the system stack stays behind it (ADM-015) | `appearance.ts` |
| Bundle | One JavaScript chunk of 2.7 MB raw, **764 kB gzip**, plus a lazy 240 kB gzip chunk of code languages. The administration is not split off. 764 kB is the size with gzip: an installation set up as the guide says sends the assets uncompressed today, about 2.7 MB (see the client-side study, BW1) | `internal/webui/dist/assets`, measured 2026-12-17 |
| CSP | `style-src 'self'; style-src-attr 'unsafe-inline'`, `script-src 'self'`, Trusted Types for scripts (`require-trusted-types-for 'script'`) | `internal/webui/webui.go` |

### 1.2 What holds the look together today

The design standard is checks, not memory (ADR-021). `npm run design` (`web/scripts/check-design.mjs`) enforces, among other things:

- every colour, size, weight, line height, corner, shadow, layer and spacing value comes from `tokens.css`;
- every token is used;
- about 55 colour pairs pass WCAG AA in light and in dark;
- only logical properties, for right-to-left;
- no inline styles, no `!important`, no style sheet outside `web/src/design/`;
- **every class in the code has a style** in `web/src/design/`;
- no emoji or glyph as an icon, and SVG only in the three drawing files;
- every `…View` has an approved picture.

Then the 251 tests of `web/e2e/0-design.spec.ts` compare 382 pictures in all, in light, dark, narrow and right-to-left, with a colour tolerance of 0.02. axe runs in the browser tests.

This is the strongest part of the frontend and the study keeps it. Every choice below is measured against whether these checks can still hold.

### 1.3 What is weak, and why

The function is right; the look and the feel fall short. The pictures in `web/e2e/design-baselines/` show it screen by screen.

| Screen family | What is weak | Why |
|---|---|---|
| **Top bar** | The search box, Create and the round icons share no common height or corner, and Create's split arrow is a second heavy box glued to it. | Each part was styled where it was built (spec 078) against a small token set: two corners, one control height. |
| **Sidebar and tree** | Entries of the global part are about 37 px apart and tree rows about 32 px, so a long tree shows few pages under a tall global part. The current row shows its buttons at rest, which SPC-110 (status new, not built yet) will change. Headings of the space block, its buttons and the filter field all have the same weight, so the eye has nothing to hold on to. | No density scale, and no rule for hierarchy by weight and size: every heading is `--text-ui` in `--weight-strong`. |
| **Page** | Edit and Share are grey filled blocks that weigh more than the title. Links after a file tile ("Open in …", Preview) sit loose on the baseline beside it. The header of a code block is an empty strip when it has no title. | Buttons have one look (`button`, a grey fill), with only `primary`, `quiet`, `ghost` and `danger` as variants, and no size scale. |
| **Editor** | The row of tools is a long run of equal icons with thin dividers; the text-style button is the only one with words. Close is quiet words beside a strong Publish, which is right, but the strip and the row have different heights and paddings. | The toolbar is our own roving-focus code; its look was tuned per button. |
| **Administration** | The summary's "Needs attention" list gives every item the same pink danger tint, whether it is a missing backup or a missing passkey. The Users table at 1,150 px wraps names into three centred lines, breaks e-mail addresses in the middle of a word, wraps its tool row into two lines, and splits "Last login" over two lines. The Look section is two empty hex fields with no swatch, picker or preview in view. | Notices have three kinds but no severity scale; tables have no column sizing rules, truncation or overflow menu; forms are plain native inputs with a label above. |
| **Space settings** | Sound arrangement (spec 083), but the tool row is four bordered buttons and a field with a near-black border, which reads harsher than the top bar's search. | Field borders use `--color-field`, chosen for 3:1 against white, everywhere; there is no quieter rest state with a stronger focus state. |
| **Your account** | One narrow column with tabs; consistent, but the same plain forms as the administration. | As above. |
| **Menus, dialogs, popovers** | They work well from the keyboard and pass axe. They look plain: one shadow, one corner, no motion on open or close. | Our own code, styled once; one motion token (120 ms) and no easing. |
| **States** | Loading boxes, empty states and errors exist (`LoadingBox`, `EmptyState`, `Notice`), but focus rings, pressed, selected, invalid and read-only states are styled per component. | No shared state model in the tokens. |
| **Performance** | Everything loads on the first visit, the administration included. | No route-level code splitting. |

Underneath, three causes repeat:

1. **Too few design decisions are tokens.** Two radii, one control height, one motion duration and no density or elevation scale leave every screen to decide on its own, within the rules.
2. **Every control is our own.** That kept dependencies at zero and gave good keyboard behaviour, but each control needs its own care, and the look of each was tuned in isolation. Native `<select>` and `<input type="date">` look different in each browser.
3. **The style sheets grew per screen.** 66 kB of `layout.css` with one-off classes is hard to keep consistent, even with the checks; the checks say a value is allowed, not that two screens chose the same one.

### 1.4 What is good and must stay

- The arrangement of ADR-045 and its waves (SC1 to SC6): three groups in the top bar, the global part and the space block in the sidebar, the page header row, the Rail editor, the Settings frame in two tiers, Your account with its own bar.
- The checks of 1.2 and the habit of looking at every picture.
- Our own icons, logo and animals (ADR-026, ADR-031).
- Colours in documents as names, never values (blueprint 03, "Where we deliberately differ", 10), and the twelve text colours and six mark tints that pass in both themes.
- Logical properties and right-to-left.
- Keyboard behaviour: the tree pattern, roving focus in the toolbar, Escape everywhere.

---

## 2. The foundation decision

### 2.1 Three ways to get there

| | A. shadcn/ui on Base UI, with Tailwind v4 | B. Base UI with our own CSS, no Tailwind | C. Keep our own components, only revise the tokens |
|---|---|---|---|
| What it is | shadcn's components copied into `web/src/components/ui/`, on Base UI primitives, styled with Tailwind utilities for structure and our own semantic classes for the look | Base UI's unstyled primitives, wrapped in our components, styled only with classes in `web/src/design/` | Today's components, better tokens and CSS |
| Runtime packages added | `@base-ui/react` | `@base-ui/react` | none |
| Build tools added | `tailwindcss`, `@tailwindcss/vite` | none | none |
| Fit with the checks | Needs the check extended for utility classes (2.4) | Fits as it is | Fits as it is |
| Fit with the product owner's ask ("shadcn may become the base") | Yes | Partly: shadcn's anatomy and variants are used as a reference, not its code | No |
| Using shadcn's registry, its CLI and its updates | Yes, and with them blocks and components others publish for Base UI | No: every component is ported by hand | No |
| Effort for agents that build | Low: shadcn's code is what agents know best, and its MCP server can add parts | Medium | Medium to high |
| Risk | The check must be rewritten carefully; a second way of styling during the migration | More hand work per component | The same weaknesses stay; no new primitives |

**Recommendation: A**, for three reasons:

- The product owner asked for shadcn as the base, and shadcn's real value is its code in our repository plus its registry, which only works with Tailwind.
- shadcn's newest components already separate structure from look. The Base UI button, for example, has structural utilities (`inline-flex`, `shrink-0`, `items-center`) and semantic classes (`cn-button`, `cn-button-variant-default`, `cn-button-size-sm`) that a *style* defines with `@apply`; shadcn ships eight such styles (`style-vega.css` and others). Our design system becomes a ninth style, "Kenwerk", written in `web/src/design/` with our tokens. "Every class has a style" then still holds for every semantic class.
- Option B remains the fallback. If wave UI0's spike shows that the extended check cannot keep Tailwind to the tokens, the project drops Tailwind and keeps Base UI with our own CSS, and nothing built on Base UI is lost.

### 2.2 Base UI or Radix

shadcn supports Base UI, Radix and, since July 2026, React Aria. Measured on 2026-12-17:

| | Base UI (`@base-ui/react`) | Radix (`radix-ui`) | React Aria (`react-aria-components`) |
|---|---|---|---|
| Owner | MUI (organisation, `mui/base-ui`) | an organisation (`radix-ui/primitives`) | Adobe (organisation, `adobe/react-spectrum`) |
| Licence | MIT | MIT | Apache-2.0 |
| Latest release | 1.9.0, 2026-10-09 | 1.9.0, 2026-12-16 | 1.23.0, 2026-12-02 |
| Releases in the last 12 months | 10 | 16 | not counted |
| npm maintainers | 8 | 2 | 2 |
| Weekly downloads | 35.9 million | 30.9 million | 9.1 million |
| Direct dependencies | 5 (`@base-ui/utils`, `@floating-ui/react-dom`, `@floating-ui/utils`, `@babel/runtime`, `use-sync-external-store`; through `@base-ui/utils` also `reselect`). Of these, `@floating-ui/utils`, `@floating-ui/dom` (under `react-dom`), `@babel/runtime` and `use-sync-external-store` are already in Kenwerk through TipTap and react-i18next (`docs/dependency-inventory.md`), so three packages are new | 55 | 8 |
| Whole package, min / gzip (bundlephobia, an upper bound: each part is imported on its own) | 511 / 163 kB | 260 / 76 kB | 985 / 277 kB |
| OpenSSF Scorecard | **7.6** | 4.6 | 8.5 (`adobe/react-spectrum`) |
| shadcn's default | **yes, since July 2026** ("New projects now use Base UI by default. Radix is still fully supported.") | supported, "not being deprecated" | supported |
| Drawer of its own | yes (`Drawer`, swipe and snap points) | no (shadcn used Vaul, now unmaintained) | no |
| Toast of its own | yes (`Toast`, which shadcn's Base UI toast builds on) | yes | yes |
| Autocomplete and combobox | yes (`Autocomplete`, `Combobox`, with groups, async results and an inline list) | no (shadcn's Command uses cmdk) | yes |
| Number field, meter, toolbar | yes | toolbar only | yes |
| Strict CSP | `CSPProvider` with `disableStyleElements`: the few parts that insert a `<style>` (the scroll area, a select aligned to its trigger) stop doing so | not checked | not checked |

**Recommendation: Base UI.** It is shadcn's default, so new components and fixes arrive there first; it has the fewest dependencies; its Scorecard is far above Radix's; and it covers the drawer, the toast and the command menu, which would otherwise be three more packages (Vaul, Sonner, cmdk), one of them unmaintained and one with no release in 21 months. Its `CSPProvider` makes it work under our CSP without a nonce. React Aria has the best Scorecard and very strong accessibility, but it is the heaviest and is not shadcn's default; it stays the fallback if Base UI stalls.

Base UI is not on the list of security-relevant dependencies (it parses no untrusted input and holds no secrets), but it is hard to replace once built in, so the inventory marks it `architecture`. It meets the base rule of 2026-11-23 anyway: a release within two months, an organisation with eight maintainers, a Scorecard of 7.6, MIT.

### 2.3 Tailwind v4: what adopting it means here

Tailwind v4.3.5 (MIT, released 2026-11-06, Scorecard 6.7) is configured in CSS, not in JavaScript, and needs Chrome 111, Safari 16.4 or Firefox 128, which `light-dark()` already demands. It enters as two development packages, `tailwindcss` and `@tailwindcss/vite`. Through `@tailwindcss/node` they bring `lightningcss` (MPL-2.0), `jiti`, `enhanced-resolve`, `magic-string`, `source-map-js`, `@jridgewell/remapping` and the native `@tailwindcss/oxide` builds. None of them ships: Tailwind's output is plain CSS. `scripts/check-licenses.mjs` allows MPL-2.0 for tools only, so `lightningcss` passes, and the study names it so nobody is surprised.

How it is set up, so that it cannot break the standard:

1. **No preflight.** Only Tailwind's theme and utilities layers are imported, as its preflight page describes; our `base.css` stays the reset. Preflight would change every screen at once.
2. **No default theme.** `@theme { --*: initial; }` removes every default colour, size and font, and our tokens are the only theme. A class such as `bg-red-500` or `p-7` then produces nothing, and the check fails on it (2.4).
3. **Spacing on our scale.** `--spacing: 4px` makes `p-2` 8 px and `p-2.5` 10 px, which are our `--space-2` and `--space-2-5`. Tailwind allows any multiple, so the check allows only the steps that exist as tokens: 0.5, 1, 1.5, 2, 2.5, 3, 3.5, 4, 4.5, 5, 6, 8, 10, 12.
4. **Cascade layers.** Tailwind's utilities live in `@layer utilities`. Our style sheets today are not in a layer, and CSS gives unlayered rules priority over every layer, so a global rule such as `button { … }` in `controls.css` would beat a utility on a new component. The fix: order the layers as `@layer theme, base, legacy, components, utilities;` and import today's sheets into `legacy`. Within the layers the cascade is then predictable: the Kenwerk style in `components`, utilities on top.
5. **Name collisions.** Tailwind's theme variables share our prefixes, and the meaning matches for `--font-*`, `--text-*` (font sizes), `--leading-*`, `--radius-*` and `--shadow-*`. It differs for two colour names: in shadcn's vocabulary `accent` is the quiet hover fill and `muted` is a background, while ours are the brand colour and secondary text. Wave UI1 renames ours mechanically before Tailwind arrives (`--color-accent*` becomes `--color-brand*`, `--color-muted` becomes `--color-ink-muted`), which changes no pixel and which the checks and pictures prove.
6. **Dark mode through tokens only.** Every token already holds both themes in `light-dark()`, so a `dark:` variant is never needed and the check refuses it. That keeps one source of truth for dark, and admin colours (section 4) reach both themes without touching any component.
7. **Logical utilities only.** shadcn's CLI converts physical classes to logical ones when `rtl: true` is set in `components.json` (shadcn, "RTL Support", January 2026): `ml-4` becomes `ms-4`, `left-2` becomes `start-2`, `text-left` becomes `text-start`. The check refuses the physical forms.
8. **No arbitrary values.** `w-[13px]`, `bg-[#fff]` and `[color-mix(...)]` escape the tokens; the check refuses square-bracket values, with a short allow-list for structural selectors that carry no value (`[&_svg]:shrink-0`, `data-[state=open]:…`).
9. **No opacity modifiers on colour tokens.** `bg-primary/80` mixes in the browser, where the server's contrast check (section 4.5) cannot see it. Hover and pressed shades are tokens of their own.
10. **No class merging needed.** shadcn now imports `cn` from the `cn` package (MIT, no dependencies, 10.5 kB gzip, one npm maintainer, shadcn's organisation), a drop-in for `twMerge(clsx(...))`. Because the look lives in semantic classes and callers may only add layout utilities (margins, grid placement), conflicting utilities do not arise, and a five-line `cn` that joins class names is enough. It lives in `components/ui/cn.ts` and adds no dependency. If the spike finds real conflicts, the `cn` package is the answer.
11. **Variants without cva.** shadcn uses `class-variance-authority` (Apache-2.0, last release 2024-11-26, one maintainer) for its variant tables. It is 0.6 kB of non-critical code, so by the repository's rule ("small non-critical code: write it") a `variants()` helper of about thirty lines in `components/ui/variants.ts` takes its place, with the same call shape, and copied components change one import.

### 2.4 How the design check changes

| Rule today | With Tailwind |
|---|---|
| Values only from `tokens.css` | Holds through the theme: with `--*: initial` a utility can only use a token. The check adds: no arbitrary values, spacing utilities only on token steps, no opacity modifiers on colours. |
| Every token is used | Holds; a token counts as used when a style sheet references it or a utility generated from it appears in the code. |
| Contrast pairs | Unchanged, and grows with the new semantic tokens (3.2). The list moves to `web/src/design/contrast-pairs.json`, read by both `check-design.mjs` and the Go check of section 4, so the two cannot drift. |
| Logical properties | Holds in CSS; the check also refuses physical utilities (`ml-`, `mr-`, `pl-`, `pr-`, `left-`, `right-`, `text-left`, `text-right`, `rounded-l-`, `border-l-` and their kin). |
| No inline styles, no `!important`, no style sheet outside `web/src/design/` | Unchanged. The `important` flag of Tailwind (`!`) is refused like `!important`. |
| Every class has a style | Split in two: a semantic class (`cn-*`, `menu-list`, …) must be defined in `web/src/design/`; a utility must be one Tailwind can generate from our theme. The check asks Tailwind's compiler (`@tailwindcss/node`, already present as a build tool) whether each candidate produces CSS, so a typo or a default class such as `text-gray-500` still fails. |
| SVG only in the three drawing files | Unchanged, which rules out `lucide-react`: copied shadcn components get our icons from `icons.tsx`. |
| No `dark:` variant | New. |
| Every screen has a picture | Unchanged. |

`check-design.test.mjs` proves each new rule fails on a violation, as it does for the old ones.

### 2.5 Migrating without a big bang

**Coexistence.** Old and new live together for months. Today's classes stay in the `legacy` layer, new components go to `web/src/components/ui/` with their look in `web/src/design/kenwerk-style.css` (or one sheet per component family), and the existing component names (`Dialog`, `Menu`, `Tabs`, `Switch`, …) keep their APIs while their insides move to Base UI. A screen therefore does not change when its components change underneath it.

**Order.**

1. Engine first, look unchanged: Tailwind and Base UI in place, tokens renamed, check extended, and then the primitives swapped under today's component names (waves UI1 and UI2). **Acceptance: all 382 pictures unchanged**, or each change explained and accepted as a bug fix.
2. Then the look, from the bottom up: the token revision (UI3) changes every screen at once in a controlled way, because it changes values, not structure.
3. Then screen families one at a time, frame and page, then settings, then the editor's chrome (UI4 to UI7).
4. Features on top: admin colours (UI5), the command menu, the dashboards (UI8, UI9).
5. Each family that has moved deletes its legacy CSS in the same wave. The `legacy` layer shrinks to nothing; the last wave removes it.

**The design pictures.** Two kinds of wave:

- *Engine waves* (UI1, UI2): the pictures are the acceptance test. A change means the swap was not neutral.
- *Look waves* (UI3, UI4, UI6, UI7): the pictures change on purpose. The product owner sees before and after pictures first, as the standard requires, and the wave commits them with a list of what changed and why. UI3 changes nearly all of them at once, so it shows the product owner a set of about twenty representative screens in light, dark, narrow and right-to-left before the full update.

### 2.6 Where shadcn is not the right fit

| Part | Verdict | Why |
|---|---|---|
| **The document surface of the editor** (the ProseMirror content, `document.css`, `blocks.css`) | **Stays our own CSS** | It renders a document, not controls. Its styles answer to the document format, to exports and to public sites, and must stay identical for readers and writers. Tailwind utilities do not belong inside `contenteditable` content. |
| The editor's chrome (strip, row of tools, publish step, insert dialog, cell menu, table bar) | shadcn on Base UI | Toolbar, Dialog, Menu, Popover, Tabs, Tooltip. |
| The floating text bar | Stays TipTap's `BubbleMenu` | The product owner chose it (ADR-040); only its contents move to shadcn's toolbar buttons. |
| **The page tree** | **Stays our own**, restyled | Base UI has no tree, and shadcn's Sidebar is not a tree with the WAI-ARIA tree keys, lazy branches (SPC-031) and drag to move. The tree keeps its logic and takes the new tokens. |
| shadcn's `Sidebar` block | Not used whole | Our frame is fixed by ADR-045 and spec 078 (global part, space block, panels beside it). We use its parts' look, not its structure. |
| **Charts** | **Stay our own** (`components/chart.tsx`) | They meet our rules already (series differ by shape, numbers one press away), cost no bytes, and shadcn's chart wrapper writes a `<style>` element (`ChartStyle`), which our CSP refuses. See section 5.5. |
| Icons, logo, animals | Stay our own | Design standard and ADR-026, ADR-031. |
| Diff view, drawings, viewers (PdfCraft, GridCraft) | Stay as they are | Specialised, and outside the component layer. |
| Login page | shadcn's card and fields | A good, small first screen for the new look. |

### 2.7 Risks

| Risk | Likelihood | Effect | What limits it |
|---|---|---|---|
| The extended check lets Tailwind drift from the tokens | Medium | The look falls apart slowly | `--*: initial`, refusal of arbitrary values and modifiers, the compiler test for every class, and the failing tests in `check-design.test.mjs`. The UI0 spike must show each rule failing before UI1 starts. |
| Engine swap changes behaviour (focus, Escape, scroll lock) | Medium | Regressions in keyboard use | Existing browser tests and axe; UI2 adds a test per primitive for focus return, Escape and outside press; pictures must not change. |
| Base UI stalls or changes course | Low | Primitives without updates | Our components wrap Base UI, so a move to Radix or React Aria changes `components/ui/`, not the screens; quarterly re-check like other architecture dependencies. |
| Bundle grows | Medium | Slower first load | A budget per wave (section 7), the administration split into its own chunk in UI5, each Base UI part imported on its own. |
| The "vibe-coded" default look creeps in through copied components | Medium | Kenwerk looks like every other shadcn app | Copied components never keep shadcn's style classes; the Kenwerk style defines every `cn-*` class; reviews compare pictures. |
| Two ways of styling during the migration confuse builders | High during the migration | Inconsistent new code | `CLAUDE.md` says which way is current (section 7.3); each family deletes its legacy CSS in the same wave. |
| Copied code escapes the licence gate | Certain if nothing is done | Missing attribution | Each copied file starts with `SPDX-License-Identifier: Apache-2.0 AND MIT` and a line naming shadcn/ui (MIT, its copyright line); `THIRD_PARTY_LICENSES` gains shadcn/ui's licence text. Base UI's licence arrives with the npm package as usual. |
| shadcn's CLI adds packages we refused (lucide, cva, `cn`, `tw-animate-css`, Sonner) | Certain | Dependencies slip in | Components are added with the CLI into a scratch folder, then adapted by hand; `npm ls` in the licence gate and a check of `package.json` against `docs/dependencies.md` catch the rest. |
| CSP breaks a component | Low | A part shows unstyled | `CSPProvider disableStyleElements` at the root; the browser tests run under the real CSP and fail on a CSP report. |

---

## 3. The design system

This section is written as the specification a build session follows, in the manner of a `DESIGN.md`. When it is accepted it replaces the "Tokens" and "Components" parts of `docs/design/README.md`; the arrangement rules of that document (ADR-045 and the frames) stay. Values marked *proposed* change the look and are shown to the product owner as pictures in wave UI3 before they land; everything else describes a structure.

### 3.1 Principles

1. **Content first.** A wiki is read far more than it is configured. The page and the tree get the calm; chrome steps back. Hierarchy comes from type size, weight and space, and only then from lines and fills.
2. **Familiar, not copied.** The arrangement of a familiar wiki (ADR-045) is kept, because people already know where things are. The look, words and icons are ours (blueprint 02).
3. **Dense, not cramped.** People keep many pages in view. Controls are compact (32 px), rows in lists and the tree shorter than today, and every target still at least 24 by 24 px (WCAG 2.5.8).
4. **One meaning, one look.** A state (current, selected, pressed, invalid, read-only, busy) looks the same in every component, and never rests on colour alone.
5. **Tokens decide, components obey.** No component chooses a colour, size or duration; it names a token. Admin colours and dark mode then reach every screen without touching a component.
6. **Calm motion.** Motion explains a change of place (a panel arrives, a menu unfolds) and stops when the person asks for less.
7. **Accessible by construction.** WCAG 2.2 AA is the floor: contrast is checked in code, focus is always visible, everything works from the keyboard, and forced-colours mode keeps borders and focus.
8. **Light by default.** A new part earns its bytes. Nothing decorative ships in the main bundle.

### 3.2 Colour

**Two layers of tokens.** The *semantic* layer is what components use; it follows shadcn's vocabulary so copied components work, plus a few names a wiki needs. The *palette* layer holds the values the semantic layer points to; it is the only part admin colours change (section 4). Today's token names stay as aliases of the semantic ones during the migration, and each disappears when the last legacy rule using it is gone.

Semantic tokens (light and dark default values are today's colours, so wave UI1 changes no pixel; UI3 may refine them):

| Token | Role | Light | Dark | Today's name |
|---|---|---|---|---|
| `--background` | Page, editor sheet, dialogs | `#ffffff` | `#11161f` | `--color-surface` |
| `--foreground` | Body text | `#1e2a3b` | `#dce3ee` | `--color-ink` |
| `--foreground-strong` | Headings | `#131c2b` | `#f2f5fa` | `--color-strong` |
| `--muted-foreground` | Secondary text, captions | `#566278` | `#a3afc2` | `--color-muted` (renamed `--color-ink-muted` in UI1) |
| `--muted` | Quiet fills: code, inputs at rest in toolbars | `#eef1f5` | `#242c3a` | `--color-subtle` |
| `--accent` | Hover fill of rows, menu items and quiet buttons (shadcn's meaning) | `#e2e7ee` | `#2e3848` | `--color-subtle-hover` |
| `--accent-foreground` | Text on `--accent` | `#1e2a3b` | `#dce3ee` | `--color-ink` |
| `--card`, `--popover` | Cards, menus, popovers | `#ffffff` | `#11161f` today; *proposed* `#171d27` for `--popover`, one step lighter than the page, so a menu lifts in dark without a heavy shadow | `--color-surface` |
| `--sidebar` | Sidebar, toolbar band, header cells | `#f5f7fa` | `#171d27` | `--color-side` |
| `--border` | Dividers and card edges (decorative, no contrast duty) | `#dde2ea` | `#2e3848` | `--color-line` |
| `--input` | Field borders at rest, 3:1 on `--background` (WCAG 1.4.11) | `#8591a5` | `#66748a` | `--color-field` |
| `--ring` | Focus ring, 3:1 on `--background` and `--sidebar` | = `--primary` | = `--primary` | none |
| `--primary` | Brand: links, primary buttons, current item text | `#1d5fbf` | `#7fb0f5` | `--color-accent` (renamed `--color-brand` in UI1) |
| `--primary-hover` | Pressed and hovered primary | `#174c99` | `#a2c6f8` | `--color-accent-hover` |
| `--primary-foreground` | Text on primary | `#ffffff` | `#0b1420` | `--color-on-accent` |
| `--primary-tint` | Current item, selected row, active tool | `#e4edfa` | `#1e3150` | `--color-accent-tint` |
| `--destructive` | Danger words and buttons | `#b3261e` | `#ff9d94` | `--color-danger` |
| `--destructive-tint` | Error notice fill | `#fbe9e7` | `#452019` | `--color-danger-tint` |
| `--success`, `--success-tint` | Success words, OK notice *(proposed: `--success` new)* | `#1b7a3d`, `#e4f4ee` | `#7fd69a`, `#17372c` | `--color-ok-tint` (fill only today) |
| `--warning`, `--warning-tint` | Warning words and notice *(proposed: new names over today's lozenge pair)* | `#7a4b00`, `#fbefd5` | `#f5d9a0`, `#4a3513` | `--color-on-lozenge`, `--color-lozenge` |
| `--info-tint` | Information notice | = `--primary-tint` | = `--primary-tint` | none |
| `--link-visited` | Followed links (NAV-159) *(proposed)* | `#6a3fb5` | `#c4a8f5` | none |
| `--topbar`, `--topbar-foreground` | Top bar fill and its icons and words | `#ffffff`, `#1e2a3b` | `#11161f`, `#dce3ee` | none (section 4 can set them) |
| `--chart-1` … `--chart-5` | Chart series | `--primary`, then four fixed colours from the tint set | same, dark values | `--color-tint-*` |
| `--backdrop`, `--float`, shadow colours | As today | as today | as today | unchanged names |

Unchanged and outside admin control: the twelve `--color-text-*` and six `--color-mark-*` colours a writer chooses (decision 10 of blueprint 03), the syntax colours, `--color-table-line`, `--color-added` and `--color-removed`, and the four user tints.

**How the brand colour feeds them.** `--primary` is the brand. `--primary-hover`, `--primary-tint` and `--ring` are derived from it; `--chart-1` is it; `--topbar` may be it (section 4.2). Nothing else derives from the brand, so a brand change can never move the danger, success or warning colours, the document palette or the greys. The derivation is in section 4.4.

**Rules.**

- A component never uses a palette value or a hex code, only a semantic token.
- No `color-mix()`, no opacity modifier and no `filter` on a brand token in component CSS: the server cannot check a colour the browser invents. A shade that is needed becomes a token.
- Meaning never rests on colour: errors have an icon and words, the current item a bar, selected rows a checkbox, statuses a word.
- Every pair a component draws for reading is in `contrast-pairs.json`, at 4.5:1 for text and 3:1 for large text, icons, borders of fields and focus rings.

### 3.3 Typography

**Family.** The system font stack stays (`--font-system`), with an imported font in front of it when an administrator sets one (ADM-015, section 4.9). Monospace stays `--font-mono`.

**Scale (proposed).** Today's interface text is 15 px and prose 17 px. For a denser wiki the interface steps down one size and prose keeps its comfortable measure:

| Token | Today | Proposed | Use |
|---|---|---|---|
| `--text-caption` | 13 | 12 | Captions, counts, key caps |
| `--text-label` | 13.5 | 13 | Labels above fields, group headings in sidebars, table headings |
| `--text-small` | 14 | 13 | Secondary lines, bylines, hints |
| `--text-ui` | 15 | **14** | All interface text: menus, buttons, tree, tables |
| `--text-code` | 14.5 | 14 | Code |
| `--text-prose` | 17 | **16** | Document body, at `--leading-prose` 1.65 and a measure of 64 to 75 characters |
| `--text-section` | 19 | 18 | Section headings in settings; `h3` in documents |
| `--text-heading` | 23 | 22 | Screen titles in settings; `h2` in documents |
| `--text-greeting` | 32 | 28 | `h1` in documents |
| `--text-title` | 36 | 32 | Page title |
| `--text-edit-title` | 38 | 32 | The title in the editor matches the page title, so nothing jumps when editing starts |

Weights: 400, 600 and 700, as today. Line heights: 1.2 for titles, 1.45 for interface text *(proposed, from 1.5)*, 1.65 for prose. Sizes stay in `rem`, so a person's browser setting scales everything, and nothing breaks at 200 percent zoom (WCAG 1.4.4) or with text spacing raised (1.4.12).

Hierarchy rules: one screen title per screen; section headings are size, not colour; group headings in sidebars are `--text-label` in `--weight-strong` and `--muted-foreground`, so they stay quieter than the entries under them; numbers in tables use tabular figures (`font-variant-numeric: tabular-nums`).

### 3.4 Spacing, size, radius, elevation and borders

**Spacing.** The 4 px grid and today's 14 steps stay. Rhythm: 4 inside a control, 8 between related controls, 12 to 16 between groups, 24 between sections, 32 to 48 between regions.

**Control sizes (proposed).**

| Token | Today | Proposed | Use |
|---|---|---|---|
| `--size-control` | 34 | 32 | Buttons, fields, selects |
| `--size-control-small` | none | 28 | Tool rows, table actions, compact menus, the tree's rows |
| `--size-control-large` | none | 36 | The search box in the top bar, the login form |
| `--size-tool` | 32 | 32 | Buttons in the editor's row |
| `--size-topbar` | 56 | 52 | Top bar |
| `--size-row` | none | 28 | A row of the tree and of sidebar lists (today about 32 in the tree and 37 in the global part) |
| `--size-row-table` | none | 40 | A table row of one line (two-line rows grow) |

**Radius (proposed).** Today 4 px everywhere and 6 px on cards and dialogs. Proposed: `--radius-sm` 4 px (badges, key caps, checkboxes), `--radius` 6 px (controls, rows, menu items), `--radius-card` 8 px (cards, menus, popovers), `--radius-dialog` 12 px (dialogs, the insert dialog, drawers), and `--radius-pill` and `--radius-round` as today. A slightly larger corner reads friendlier without looking like a consumer app.

**Elevation.** Four levels, each a token:

| Level | Light | Dark | Use |
|---|---|---|---|
| 0 | flat | flat | The page, the sidebar |
| 1 | 1 px `--border` | 1 px `--border` | Cards, tiles, tables in a box |
| 2 | `--shadow-menu` and 1 px `--border` | a lighter surface (`--popover`) and 1 px `--border`; the shadow is barely seen on dark | Menus, popovers, the slash menu, panels beside the sidebar |
| 3 | `--shadow-dialog` | lighter surface and border | Dialogs, drawers, the insert dialog |

**Borders and lines.** Lines mark regions of the frame only (ADR-045: under the top bar, beside the sidebar, between the global part and the space block); a card has an edge; a table has a line under its heading and after its last row. Field borders use `--input` (3:1); dividers use `--border`, which carries no contrast duty because nothing depends on seeing it.

### 3.5 Iconography

- Our own icons stay: line drawings on a 24 by 24 grid, stroke 1.8, round ends, `currentColor`, in `components/icons.tsx` only.
- Sizes: 16 px inside controls of 28 to 32 px, 20 px in the top bar and the editor's row, 24 px in empty states and tiles.
- Copied shadcn components import from `icons.tsx`, never from `lucide-react`. Wave UI1 adds the handful shadcn parts need (check, chevrons, close, circle, more) where we lack them.
- An icon without words has an accessible name and a tooltip, as today.
- Directional icons mirror in right-to-left (`layout.css` today; a `rtl:` rule or the mirrored class later).

### 3.6 Motion

| Token | Value *(proposed)* | Use |
|---|---|---|
| `--motion-fast` | 120 ms | Hover and pressed colours, tooltips |
| `--motion-base` | 180 ms | Menus, popovers, the slash menu |
| `--motion-slow` | 240 ms | Dialogs, drawers, panels beside the sidebar |
| `--ease-out` | `cubic-bezier(0.2, 0, 0, 1)` | Things that arrive |
| `--ease-in` | `cubic-bezier(0.4, 0, 1, 1)` | Things that leave (and leave faster: 0.7 times the duration) |

Rules:

- Base UI marks entering and leaving parts with `data-starting-style` and `data-ending-style`; transitions in our CSS use those, so no animation library is needed.
- Only opacity and transform animate; layout does not.
- Under `prefers-reduced-motion: reduce` every transition and animation is off, except a fade of at most `--motion-fast` where a sudden change would confuse (a toast arriving). `base.css` already has the media query; it becomes the one place.
- Nothing moves by itself for more than five seconds, and nothing flashes (WCAG 2.2.2, 2.3.1).
- Figures do not count up; they appear (section 5.4).

### 3.7 Density

One density for everyone, chosen for a dense wiki: 32 px controls, 28 px rows in the tree and sidebar lists, 40 px table rows. The administration's tables use the compact row (NAV-157 already asks for compact rows there). A per-person compact or comfortable choice is not proposed now (see question 6); the tokens make it a later change of values, not of components.

### 3.8 Focus and states

| State | How it looks | How it is said |
|---|---|---|
| Focus (`:focus-visible`) | A 2 px `outline` in `--ring` with a 2 px offset, so forced-colours mode keeps it; never removed, never only a colour change | Native |
| Hover | `--accent` fill on rows, menu items and quiet buttons; `--primary-hover` on primary buttons | none |
| Pressed or on (`aria-pressed`, toggles, active tools) | `--primary` icon on `--primary-tint` (EDT-171) | `aria-pressed` |
| Current (`aria-current`) | `--primary-tint` across the row, rounded, `--primary` text in normal weight, a short `--primary` bar on the start edge (NAV-144) | `aria-current` |
| Selected (`aria-selected`, checked rows) | `--primary-tint` and a real checkbox | `aria-selected` or the checkbox |
| Open (a button whose menu is open) | A 1 px `--input` frame and `--accent` fill (NAV-094) | `aria-expanded` |
| Disabled | `--muted-foreground` text on the normal fill, no pointer events; a button that waits for a complete form also shows a line saying what is missing (ADM-094) | `aria-disabled` where the reason must stay reachable, `disabled` otherwise |
| Read-only | The control stays visible and muted; its hint keeps normal text (ADM-102) | `aria-readonly` |
| Invalid | `--destructive` border, an error icon and the message under the field | `aria-invalid` and `aria-describedby` |
| Busy | A spinner inside the button, its width kept; the button inactive | `aria-busy`, and a `role="status"` line |
| Loading | A framed box with a sentence and a pale placeholder shaped like the result (NAV-177) | `role="status"` |
| Empty | A centred block: bold heading, a few lines, the primary button and a guide link (NAV-173) | Headings |
| No permission | The control is absent, not disabled | none |

### 3.9 Component inventory

Each row names our component, the shadcn part it becomes, the Base UI primitive underneath, and our variants. "Ours" means it stays our own code, restyled with the new tokens.

| Need | Ours today | shadcn part | Base UI primitive | Our variants and notes |
|---|---|---|---|---|
| Button | `button`, `.primary`, `.quiet`, `.ghost`, `.danger`, `.icon` | Button | Button | `primary`, `secondary` (today's plain), `quiet`, `ghost`, `destructive`, `link`; sizes `sm` 28, `md` 32, `lg` 36, `icon-sm`, `icon`; one primary per unit |
| Split button | `SplitButton` | Button Group + Menu | Menu | As today: unavailable with its reason in words |
| Icon button with tooltip | `.icon` with `title` | Button + Tooltip | Tooltip | The tooltip replaces `title`, opens on focus too, and can be hovered (WCAG 1.4.13) |
| Toggle and toggle group | `aria-pressed` buttons, pills | Toggle, Toggle Group | Toggle, Toggle Group | Pills on the start screen; match all or any (PLT-150) |
| Dialog | `Dialog` | Dialog | Dialog | Sizes `sm`, `md`, `lg`, `full` (the insert dialog); actions at the end, a destructive action apart at the start |
| Confirm | `ConfirmDialog`, `ConfirmButton` | Alert Dialog | Alert Dialog | The button repeats the action; never OK |
| Drawer | Comments as a bottom sheet on narrow screens, the sidebar on phones | Drawer | Drawer | Bottom on narrow screens, start side for the sidebar on phones |
| Menu | `Menu`, `MenuItem`, `MenuLink`, `MenuDownload`, `MenuSeparator`, `MenuSub` | Dropdown Menu | Menu | Group headings, key caps at the end (NAV-112), ticks for options (NAV-146) |
| Context menu | `ContextMenu` | Context Menu | Context Menu | Right click, menu key, Shift F10, long press |
| Popover | panels in `ToolRow`, `ValueCard`, the bell's panel | Popover | Popover | Arrow off; elevation 2 |
| Explanation | `Explain` | Tooltip or Popover | Popover (opens on hover, focus and press) | One look everywhere (NAV-152) |
| Tabs | `Tabs`, `AccountBar` tabs | Tabs | Tabs | `line` (text tabs with a bar, ACC-103, ADM-083), `vertical` (insert dialog categories) |
| Switch | `Switch` | Switch | Switch | Applies at once; its name before it (NAV-166) |
| Checkbox, radio | native | Checkbox, Radio Group | Checkbox, Radio Group | Indeterminate for select-all |
| Choice tiles | `ChoiceTiles` | Radio Group with cards | Radio Group | As today |
| Field | `Field` | Field, Label, Input, Textarea | Field, Input | Label above, hint under, error with icon, required marker (NAV-165) |
| Select | native `<select>` | Select | Select | Without `alignItemWithTrigger`, so Base UI inserts no `<style>`; native select stays on phones if it tests better |
| Combobox | `SubjectPicker`, the space chooser of search | Combobox | Combobox | People show their picture; groups as tiles (NAV-154) |
| Number | native number inputs | Number Field | Number Field | Steppers, units in words |
| Slider | none | Slider | Slider | A number on a scale (NAV-160) |
| OTP | the second-factor field | Input OTP | OTP Field | Paste always works |
| Toast | `useToast`, `useCopy` | Toast | Toast | Undo action; `role="status"`; pauses on hover and focus |
| Notice | `Notice`, `ErrorNote` | Alert | none | `info`, `warning` (always a title), `error`, `success`; *proposed*: a severity order for the administration's summary, so a missing backup does not look like a missing passkey |
| Badge, lozenge | `.lozenge`, `PersonMark`, Experimental, New | Badge | none | `neutral`, `info`, `success`, `warning`, `danger`, `experimental`, `new`; always words |
| Card | `.settings-card`, `.template-card`, `SecurityStep` | Card | none | Elevation 1 |
| Table | `TableBox`, `SortTable`, `SortHeading`, `TableEmpty` | Table | none | Ours stays; shadcn's table look; column widths, truncation with the full text in a tooltip, and a sticky first column for wide tables (*proposed*, see the Users table in 1.3) |
| Tool row | `ToolRow` | Input + Button + Popover | Popover, Menu | Ours stays; one line, with More filters taking what does not fit (*proposed*) |
| Breadcrumbs | in `page-header.tsx` | Breadcrumb | none | Middle parts fold into a menu when long |
| Avatar | `Avatar`, `PersonPicture` | Avatar | Avatar | Initials fallback; four tints |
| Space badge | `SpaceBadge` | Ours | none | The animals |
| Skeleton | `.pale-bar`, `LoadingBox` | Skeleton | none | Hidden from screen readers; one status line |
| Separator | lines in CSS | Separator | Separator | Decorative unless it separates groups in a menu |
| Scroll area | the sidebar's own scrolling | Scroll Area | Scroll Area | Only where a custom bar is needed; with `disableStyleElements` |
| Collapsible | `<details>`, fold controls (NAV-169) | Collapsible | Collapsible | Chevron that points sideways shut and down open |
| Accordion | groups of the settings sidebar | Accordion | Accordion | Several open at once; state kept per person |
| Kbd | `ShortcutBox`, key names | Kbd | none | One cap per key, named to screen readers |
| Command menu | `QuickSearch` (search only) | Command (re-built on Autocomplete, section 5.2) | Autocomplete in Dialog | New: `Ctrl K` |
| Toolbar | the editor's row (roving focus, our code) | Toolbar | Toolbar | One Tab stop, arrows inside, groups fold into More |
| Progress, meter | upload progress, storage bars | Progress, Meter | Progress, Meter | Storage use and quotas |
| Chart | `Chart`, `TimelineChart` | Ours | none | Section 5.5 |
| Tree | `tree.tsx` | Ours | none | Section 2.6 |
| Empty state | `EmptyState` | Empty | none | As today |
| Calendar, date | native `<input type="date">` | none for now | none | Section 5.6 |

### 3.10 The frame

The arrangement of every frame stays as ADR-045 and specs 078 to 084 built it. What changes is the look, the density and a few behaviours.

**Top bar.** 52 px, `--topbar` fill (white by default; brand-coloured when an administrator chooses, section 4.2), a 1 px `--border` under it. Start: sidebar button, logo and name. Middle: the search box at `--size-control-large` with `--radius`, a `--muted` fill at rest that turns `--background` with a `--ring` edge on focus, a key cap for `Ctrl K` at its end; Create directly after it as one primary button with a joined arrow of the same height and corner. End: the bell, help, settings and the account as 32 px round icon buttons with an `--accent` square on hover (NAV-094). Below 50rem the search shrinks to an icon that opens the command menu full screen.

**Sidebar with tree.** `--sidebar` fill, a 1 px line beside it, the width a preference as today. The global part and the space block keep their order (NAV-125, SPC-097). Rows are 28 px with a 16 px icon; group headings are quieter than entries; buttons of a row appear on hover and focus only (SPC-110, status new, built in this wave). The tree keeps the tree pattern, lazy branches and what each person folds; indentation `--tree-indent` stays 13 px; a drag shows a 2 px `--primary` line where the page will land. Below 50rem the sidebar is a Drawer from the start side.

**Page.** The header row keeps breadcrumbs at the start and, outside the reading column at the end, the state, readers, Edit, Share joined to Copy link and More (PAG-140). Edit and Share become `secondary` buttons at 32 px with an icon, lighter than today's grey blocks, so the title leads. The title is `--text-title`; the byline is one line of `--text-small` in `--muted-foreground`; the reading column scales as ADR-030 says. Contents, comments and Details open from the small vertical group in the bottom end corner (PAG-147) as panels at elevation 2, and as a Drawer from the bottom on narrow screens.

**Editor.** The Rail stays: the strip (title, save status, people, Publish and Close), the row of tools, the open sheet. The strip and the row share one height scale (52 and 44 px *(proposed)*), the row becomes a Base UI Toolbar with the groups of EDT-168 set apart by 12 px of space instead of thin lines, and the text-style button shows its words. The insert dialog, slash menu, cell menu, table bar and publish step take the Dialog, Popover and Menu looks. The sheet itself is untouched (2.6).

**Administration.** The two-tier sidebar (ADR-048) uses the sidebar row look; the section head (`SettingsSection`) gets `--text-heading`; forms are one column of reading width with 32 px fields of one width (NAV-160); `SaveReset` sits under its fields; tables follow 3.9 and fit 1,150 px without wrapping a name into three lines. The summary's cards (ADM-122) get a figure in `--text-greeting`, a caption and the chart; "Needs attention" sorts by severity, with an icon and a word per level.

**Space settings.** As the administration, with the head (way back, badge and name, jump field) and the four pinned entries (ADR-050). The tool row is one line, with a field border that is quieter at rest (`--border`) and `--input` plus the ring on hover and focus, while still showing a 3:1 boundary through its fill against the page *(proposed; contrast checked as a pair)*.

**Your account.** Its own bar (ADR-051) on the `--topbar` tokens, text tabs with the `line` variant, one centred column, and fields that edit in place (ACC-116).

### 3.11 The revised wiki style

**What we keep from the familiar arrangement** (ADR-045, because people know it):

- three groups in a thin top bar, with search in the middle and Create beside it;
- a sidebar that is nearly always there: a global part, then the space with its tree;
- a page that reads in one centred column, with its actions at the end of the header row and rarely used ones in More;
- an editor that keeps the navigation, with a strip, one row of tools and an open sheet;
- settings in a sidebar of sections with a large area beside it, in groups that fold.

**What we improve, and why that beats the reference app.** The claims below are about our own goals and measures, not a judgement of another product's screens.

| Improvement | Why it is better |
|---|---|
| Hierarchy by type and space, with lines only around regions | The page and the tree are calmer; the eye lands on the title and the content, not on boxes. |
| A denser tree and sidebar (28 px rows) with large enough targets | About an eighth more tree rows and a quarter more global entries in the same height, without losing the 24 px target size. |
| A command menu (`Ctrl K`) that reaches pages, spaces, people, settings and actions in one place | Search stays the main element (ADR-035), and the keyboard reaches everything without leaving the page. |
| Every colour checked for contrast in light and dark, admin colours included | A brand colour can never make the product unreadable, which no amount of care in a theme editor guarantees on its own. |
| Dark mode as an equal, from one set of tokens | No screen looks unfinished in dark, because no screen has a dark style of its own. |
| One state model (3.8) | Current, selected and pressed look the same everywhere and never rest on colour. |
| Real narrow screens: drawers for the sidebar and panels | The same arrangement works on a phone instead of being squeezed. |
| Motion that explains, and stops on request | Panels and menus show where they come from; people who ask for less motion get none. |
| A severity order in the administration | What needs attention first is seen first. |
| Fast first load, with the administration and charts in their own chunks | Readers do not pay for screens they never open. |
| Every feature in the API (the product owner's rule of 2026-11-17, written down by the ADR of UI0), the look included | An assistant can set the colours as a person can, with the same checks. |

---

## 4. Admin-adjustable colours

### 4.1 What exists today

This is an extension of a built feature, not a new one:

- **ADM-014** (built): an administrator chooses an accent colour; the app checks contrast in light and dark and refuses a colour that fails. Spec 013 D6 made it a pair, because no single colour reaches 4.5:1 on both `#ffffff` and `#11161f`.
- `settings.Look` holds `accent_light` and `accent_dark` beside the instance name, the welcome text and the banner; `PUT /api/v1/admin/settings/look` saves the section and writes `settings.updated` to the audit log in the same transaction.
- `settings.CheckAccent` derives hover (15 percent towards black in light, towards white in dark) and tint (14 percent of the accent into the surface) by mixing in sRGB, and checks ten pairs against surfaces copied from `tokens.css` (a test keeps them equal).
- `GET /api/v1/appearance` (public, the login page needs it) returns the derived accent for both themes; `useAccent` in `appearance.ts` writes it onto the root with `setProperty` once that answer arrives, so the first paint shows the default blue and then switches.
- The form is two empty text fields (picture `admin-look.png`): no swatch, no picker, no preview in view, no presets.
- `POST /api/v1/admin/appearance/reset` returns everything to the defaults (ADM-018).

What stays: the server is the only judge of contrast, admin changes are session-only (ADR-052), and every change is audited. What changes: more than one colour can be set, the derivation moves to OKLCH, failing colours get a suggestion instead of only a refusal, the result arrives as a style sheet before the first paint, and the form gets presets and a live preview.

### 4.2 What an administrator can set

| Setting | Values | Why it is settable | Why it is limited |
|---|---|---|---|
| **Brand colour** | Any colour, through a picker or a hex code, or a preset | It is what makes the instance feel like the organisation's | It feeds only `--primary` and its derived shades (3.2) |
| **Brand colour for dark** | Empty (derived), or any colour | Some brands have a dark-mode variant of their own | Optional; checked like the light one |
| **Grey temperature** | Cool (today, a faint blue), neutral, warm | It changes the whole feel at almost no risk | Three fixed ladders, not a free colour, because every grey carries text |
| **Top bar** | Plain (today) or brand | A bar in the organisation's colour makes the instance recognisable at a glance, on its own grounds; it is a look, not an arrangement, so ADR-045 gives it no support and the choice is the product owner's (question 5) | Two choices; in dark mode a brand top bar becomes the dark surface with a 3 px brand line under it, because a large saturated bar in dark mode glares |

Not settable, on purpose: the danger, warning and success colours (they carry meaning, not brand), the document palette (decision 10 of blueprint 03), the syntax colours, the chart colours after the first, the fonts' sizes, the radii and the density. Each setting added multiplies the pairs to check and the ways an instance can look broken; the four above cover what organisations ask for.

**Presets.** Eight starting points, each a brand colour with its dark partner, all passing every pair: Kenwerk blue (today), teal, green, indigo, purple, crimson, amber-brown and slate. Choosing one fills the fields; changing a field makes it "Custom". Presets are colours within the one look, not whole themes, so ADM-074 ("no choice of whole themes, because there is one look") still holds; the ADR of wave UI0 says so in words.

**Warnings that do not refuse.** A brand hue within about 25 degrees of the danger red (OKLCH hue near 27) with real chroma makes every primary button look destructive; one near the success green confuses success with the brand. The form then shows a warning notice with a title, and saving stays allowed.

### 4.3 How it looks to the administrator

Under **Administration, Look, Look** (ADM-074), as a unit of its own between the logo and the font:

1. **Presets** as a row of `ChoiceTiles` with a swatch pair each.
2. **Brand colour**: a swatch button that opens the browser's colour picker (`<input type="color">`), and a hex field beside it; then **Brand colour for dark** with "Derive it for me" checked by default.
3. **Grey temperature** as three tiles, and **Top bar** as two tiles, each with a small drawn sample.
4. **Preview** beside the form (NAV-160 asks for "a preview beside the form"): the same small scene twice, light and dark side by side: a top bar with search and Create, three sidebar rows with the current one marked, a page title and a link, a primary and a secondary button, an information notice, a table row with a selected checkbox, and a focus ring. It updates about 250 ms after typing stops.
5. **The contrast verdict** under the preview, in words: "All 31 pairs pass", or, for a failing colour, a warning notice: "This colour is too light for text on white. The nearest shade that passes is #1a56b0." with the two swatches side by side and a button **Use #1a56b0**. Each failing pair is listed by name in a collapsible part, for those who want to know.
6. **Save** and **Reset changes** under the unit (NAV-162), inactive until something changes. Save is unavailable while a pair fails and no suggestion has been taken, with a line that says why (ADM-094).
7. **Back to the default colours** as a quiet action with a confirmation; the existing **Reset** of the whole Look section stays below.

Keyboard and screen readers: every control is a real form control with a label; the swatches are buttons with the colour's name and hex in words; the preview is `aria-hidden` (it repeats what the verdict says in words) and the verdict is a `role="status"` region that speaks only when the result changes.

### 4.4 How the tokens are generated

**Where:** on the server, in Go, in `internal/settings` (or a small `internal/theme` package used by it). The browser never derives a colour: the preview asks the server (4.7). One implementation means the preview, the saved result and the check cannot disagree.

**Colour space:** OKLCH, defined in CSS Color Module Level 4 (W3C), with its conversion from sRGB through linear sRGB and OKLab, and its gamut mapping (reduce chroma until the colour fits sRGB within a just-noticeable difference of 0.02 in OKLab). OKLCH is used because equal steps of its lightness look equal across hues, so a shade derived for blue behaves like one for green. The maths is about 150 lines of standard-library Go, not security-relevant, and is tested against the sample values of the specification; by the dependency rule it is our own code (no Go colour module is needed for it).

**Steps, per theme:**

1. Parse the brand colour (sRGB hex, as today) and convert it to OKLCH (L, C, h).
2. **Light `--primary`:** if the brand passes all its pairs as it is, use it exactly, so an organisation's colour is shown as given. Otherwise find the lightness nearest to L, keeping C and h (C reduced only to stay in gamut), at which every pair passes; that is the *suggestion*.
3. **Dark `--primary`:** from "Brand colour for dark" if given, otherwise the same hue at the lightness nearest to 0.75 that passes on the dark surfaces with the dark foreground; chroma is capped at 0.14 so it does not glare.
4. **`--primary-hover`:** L lowered by 0.06 in light, raised by 0.06 in dark, then checked.
5. **`--primary-tint`:** L 0.95 and C at most 0.035 in light; L 0.30 and C at most 0.06 in dark; same hue.
6. **`--ring`:** equal to `--primary`; checked at 3:1 against `--background` and `--sidebar`.
7. **`--primary-foreground`:** white or the near-black of today, whichever gives the higher ratio on `--primary`; both themes are checked.
8. **Greys:** one of three fixed ladders. Each step has a fixed OKLCH lightness (for example, light: background 1.0, sidebar 0.975, muted 0.955, accent 0.925, border 0.905, input 0.66, muted text 0.51, text 0.28, strong 0.22), a hue (cool 255, neutral none, warm 70) and a small chroma (at most 0.015). Because lightness is fixed, contrast barely moves between ladders; the check still runs on every pair.
9. **Top bar, brand mode:** in light, `--topbar` is `--primary`, `--topbar-foreground` is `--primary-foreground`, the search box keeps a `--background` fill, and Create turns into its inverse (`--background` fill, `--primary` words) so it stays visible; in dark, `--topbar` is the dark surface and a 3 px `--primary` line runs under it.

The resolved values of both themes are stored with the setting (4.6), together with the version of the algorithm, so an upgrade that refines the steps never changes the colours of a running instance until an administrator saves again. An upgrade does re-check stored colours against the current pairs and shows a notice in the administration if one no longer passes.

### 4.5 Contrast enforcement

**The pairs.** One list, `web/src/design/contrast-pairs.json`, read by `check-design.mjs` for the default tokens and embedded in the Go binary for admin colours. Each pair names a foreground, a background, a minimum ratio and the themes it applies to. The pairs that hold a value the administrator influences:

| Pair | Minimum |
|---|---|
| `--primary` on `--background`, on `--sidebar`, on `--primary-tint`, on `--card` | 4.5 |
| `--primary-hover` on `--background` | 4.5 |
| `--primary-foreground` on `--primary` and on `--primary-hover` | 4.5 |
| `--ring` on `--background` and on `--sidebar` | 3 |
| `--primary` on `--muted` (active tool, EDT-171) | 3 |
| `--topbar-foreground` on `--topbar`, and the top bar's icons | 4.5 and 3 |
| The search box's edge on `--topbar`, and inverted Create on `--topbar` | 3 and 4.5 |
| With a grey temperature: every neutral pair of today's list, the twelve `--color-text-*` on `--background` and `--foreground` on the six `--color-mark-*` | as today |

With the brand and both themes that is about 31 pairs for a brand change and about 60 with a grey temperature change. Ratios follow WCAG 2.2 (relative luminance), as `CheckAccent` and `check-design.mjs` compute them today.

**Refuse, suggest, never surprise.** The server never saves a failing colour and never changes a colour silently:

- the preview returns the verdict and, for a failing brand, the nearest passing shade (step 2 of 4.4);
- `PUT` with a failing colour is refused with `422` and the same verdict and suggestion, so a script learns what to send;
- the administrator takes the suggestion by pressing **Use #…**, which puts it into the field; what is saved is always what was in the field.

**In the code base.** A component cannot weaken this: the check forbids `color-mix()`, opacity modifiers and filters on brand tokens (3.2), and every new pair a component draws must be added to the list, which the default tokens must also pass.

### 4.6 The data model

An instance setting, in the existing key-value `settings` table, as a new section **`theme`** (key `section:theme`), so no database migration is needed:

```json
{
  "preset": "custom",
  "brand": "#1d5fbf",
  "brand_dark": "",
  "greys": "cool",
  "top_bar": "plain",
  "algorithm": 1,
  "resolved": {
    "light": { "primary": "#1d5fbf", "primary_hover": "#174c99", "primary_tint": "#e4edfa", "primary_foreground": "#ffffff", "...": "..." },
    "dark":  { "primary": "#7fb0f5", "...": "..." }
  }
}
```

- `brand_dark` empty means derived.
- `resolved` is written by the server only; a `PUT` that sends it is refused.
- **Moving from today's accent pair (expand, then contract):** while the `theme` section is absent, the server reads `accent_light` as `brand` and `accent_dark` as `brand_dark`, and treats them as `algorithm: 0`: hover and tint are resolved with today's sRGB mix (15 and 14 percent), not the OKLCH steps of 4.4, so every colour an instance shows today stays exactly as it is. The pairs `CheckAccent` never checked (`--primary` on `--muted`, the focus ring, the top bar) are checked once at the upgrade; if one fails, the administration shows a notice with the suggestion, and nothing changes until an administrator saves, which moves the theme to the current algorithm. `PUT /admin/settings/look` stops accepting the two accent fields in the contract step, one release later. The API may change before 1.0 (decision of 2026-11-17), so this is about keeping instances' colours, not old clients.
- **Per space, later (SPC-156, SPC-157):** the section gains `looks`, a short list of named looks an instance offers (each a brand pair and a picture for the overview, checked the same way), and a space's settings gain the id of its chosen look. The style sheet (4.7) then also carries one block per offered look, scoped to `[data-look="<id>"]`, which the Space frame sets on its main region; the top bar keeps the instance's colours. Nothing of that is built in the first wave; the shape is chosen so it fits.

### 4.7 Delivery: CSS, caching and the CSP

**The CSP** of the app is `style-src 'self'; style-src-attr 'unsafe-inline'`. A `<style>` element is refused (which also rules out an inline block in `index.html`); a style sheet from our own origin is allowed, and so is setting a custom property through `element.style` from script.

**The style sheet.** `GET /api/v1/appearance/theme.css`, public like `/appearance` (the login page needs it):

- holds `:root:root { --primary: light-dark(#1d5fbf, #7fb0f5); … }` for every value that differs from the defaults (the doubled `:root` raises specificity, so the order of style sheets in the page does not matter), and, when a font is imported, its `@font-face` and the `--font-sans` override (4.9);
- is linked from `index.html` with a plain `<link rel="stylesheet">`, so it applies before the first paint and the flash of the default colour that `useAccent` causes today disappears;
- answers with an `ETag` built from the stored theme and the font version and `Cache-Control: no-cache`, so a browser revalidates and normally gets a `304` with no body;
- is the empty sheet (with an `ETag`) on an instance with no theme and no font;
- is built from values the server produced itself, never from text an administrator typed, and the colour values are re-validated as hex when written, so nothing can inject CSS.

`useAccent` goes; `appearance.ts` keeps only the font fallback until 4.9 moves it.

**The preview** sets the derived values on the preview's own container with `element.style.setProperty` from a ref (as `appearance.ts` does today on the root), and forces `color-scheme: light` on one half and `dark` on the other with two classes. Nothing outside the preview changes until Save.

**Other places.** None of them reads the instance's accent today, and none changes in the first wave:

- public sites (chapter 11) choose their own accent per site from a fixed list of named light and dark pairs (`sites.Accents`, stored in `public_sites.accent`) and write it into their own style sheet when they are built;
- the waiting page during a restore (`internal/app/waiting.go`) and the restore pages carry their own small inline styles under a policy of their own;
- PDF exports have their own design (EXC-056) and mail its own templates.

Whether a public site may also offer "the instance's colours" as a choice is a question for its own spec.

**Load budget (ARC-238).** The style sheet costs one read of one settings key per page load in the worst case (the same read `/appearance` already makes), and nothing on a `304` if the process keeps the last answer with its `ETag` (recommended, refreshed when the section changes). Saving is one write and one audit event, as today. Class: reading.

### 4.8 Audit, API and MCP

**Audit.** Saving writes `settings.updated` for section `theme` in the same transaction as the change, as `settings.Save` already does, with the inputs and resolved colours before and after, the preset and whether a suggested shade was taken. Colours are not personal data or secrets, so they may be logged. Reset writes the event it writes today.

**Routes.** Every part is reachable through the API, as the product owner asked of every feature on 2026-11-17:

| Route | Access | What it does |
|---|---|---|
| `GET /api/v1/admin/settings/theme` | Administrators; a token with the admin read scope | The stored theme, with the resolved colours |
| `PUT /api/v1/admin/settings/theme` | Administrators, signed-in session only (ADR-052: every non-`GET` route under `/admin/` is session-only) | Saves; `422` with the verdict and the suggestion when a pair fails |
| `GET /api/v1/admin/appearance/theme/preview?brand=…&brand_dark=…&greys=…&top_bar=…` | Administrators; a token with the admin read scope | Derives without saving: the tokens of both themes, every pair with its ratio, the suggestion and the warnings. A `GET`, because it changes nothing, so assistants may call it |
| `GET /api/v1/admin/appearance/theme/presets` | Administrators; tokens with admin read | The presets with their colours |
| `DELETE /api/v1/admin/settings/theme` | Administrators, session only | Back to the default colours; the logo, font and texts stay |
| `POST /api/v1/admin/appearance/reset` | As today | Resets the whole Look, the theme included (ADM-018) |
| `GET /api/v1/appearance` | Public | Gains `theme: { version, top_bar }` |
| `GET /api/v1/appearance/theme.css` | Public | The style sheet of 4.7 |

**MCP.** The tool catalogue (spec 096) gains `get_theme`, `preview_theme` and `list_theme_presets`, which call the `GET` routes, and `set_theme`, which does not change anything on its own: as ADR-053 decides for every change to the administration, it creates a pending action that the administrator approves in a signed-in session, with a fresh login and second factor. The approval screen shows the same preview and verdict as the form, so the person sees what they approve.

### 4.9 The font import

The imported font (ADM-015) and the colours are both parts of the look, and they meet in four places:

1. **One style sheet.** `theme.css` carries the font's `@font-face` (its `src` is today's `/api/v1/appearance/font?v=…`, allowed by `font-src 'self'`) with `font-display: swap`, and `--font-sans: 'Kenwerk Imported', var(--font-system)`. The `FontFace` code in `appearance.ts` then goes. The system stack stays behind the font, so a font that fails to load changes nothing, as the design standard says.
2. **The preview** uses the imported font, so an administrator judges colours with the letters people will see.
3. **The type scale stays in tokens.** An imported font with a very different x-height can look larger or smaller at the same size; a `size-adjust` per font is possible later, and not proposed now.
4. **Reset.** Back to the default colours leaves the font alone; the whole-Look reset clears both, as today.

The font keeps its own unit, routes and audit event (`settings.font_changed`); only its delivery moves into the shared sheet.

---

## 5. Feature-layer picks

For each need: the pick, then the facts that decided it. Figures are from the npm registry, the GitHub API, bundlephobia and the OpenSSF Scorecard API on 2026-12-17; bundle sizes are for the whole package, minified and gzipped, and are upper bounds where a package is imported in parts. "One maintainer" counts npm publishers.

### 5.1 Toasts: Base UI's toast (shadcn's Toast on Base UI)

| | Base UI `Toast` (in `@base-ui/react`) | Sonner 2.0.8 | Our `useToast` |
|---|---|---|---|
| Extra package | none: part of the foundation | one | none |
| Licence | MIT | MIT | ours |
| Last release | 2026-10-09 (the package) | 2026-08-09; **one** stable release in 12 months | n/a |
| Maintainers | 8, MUI | **1** | n/a |
| Weekly downloads | 35.9 million (the package) | 62.5 million | n/a |
| Size | inside Base UI | 9.2 kB gzip | 103 lines |
| CSP | Base UI's `CSPProvider` page names only the scroll area and a select aligned to its trigger as parts that insert a `<style>`; the toast is not among them (its build was not read; UI2 proves it under the real CSP) | **inserts a `<style>` element at run time** (`__insertCSS` in its build), which `style-src 'self'` refuses | fine |

**Pick: Base UI's toast**, through shadcn's Base UI Toast, behind today's `useToast` API so callers do not change. Sonner is rejected: it breaks under our CSP as shipped, has one maintainer and has slowed to one release a year, and the foundation already brings a toast.

### 5.2 Command menu: Base UI `Autocomplete` in a `Dialog`, not cmdk

| | Base UI `Autocomplete` + `Dialog` | cmdk 1.1.1 (shadcn's `Command`) |
|---|---|---|
| Extra package | none | one, plus **Radix** (`@radix-ui/react-dialog`, `-primitive`, `-id`, `-compose-refs`) |
| Last release | 2026-10-09 | **2025-03-14**, no release since; last push to its repository 2025-10-29 |
| Maintainers | 8 | 2 |
| Size | inside Base UI | 16.3 kB gzip with its dependencies |
| What it needs to do | groups with headings, async results, an inline always-open list, virtualisation for long lists, arrow keys and Enter: all documented on Base UI's Autocomplete page | the same |

**Pick: our own `CommandMenu`, built from Base UI's `Autocomplete` (inline mode) inside a `Dialog`**, opened by `Ctrl K` and from the search box. It searches pages and spaces through the existing search routes, and finds people, settings sections (the administration's own search, `admin-search.ts`), recent items and actions (Create page, Toggle theme, Go to Drafts) from local lists. cmdk is rejected: no release in 21 months, and it would bring Radix into a Base UI code base.

The search box itself (the combobox of ADR-035 with its filter buttons, `quick-search.tsx`) stays; the command menu is a second door, not a replacement.

### 5.3 Drawer: Base UI's `Drawer`

shadcn's own Drawer moved from Vaul to Base UI ("The drawer component now uses Base UI instead of Vaul"). Vaul's README says: "This repo is unmaintained." Base UI's Drawer has swipe to dismiss, snap points and the four directions, and extends its Dialog for focus and scroll lock. **Pick: Base UI's Drawer**, for the sidebar on phones and for comments and panels from the bottom on narrow screens. Vaul is rejected.

### 5.4 Number animation: no library

NumberFlow (`@number-flow/react` 0.6.2, MIT, released 2026-07-18, **one** maintainer, 6.1 kB gzip) animates digits through a custom element. It respects reduced motion by default, but it writes inline `<style>` elements, and the CSP would need their hashes added. A figure on a summary is read, not watched; counting digits are decoration. **Pick: no library**; a figure appears, and a figure that is loading is a pale bar (NAV-177, PLT-128). If the product owner wants motion on figures later, it can be a short opacity change in CSS.

### 5.5 Charts and statistics for the administration

The administration has a Summary with cards (ADM-122, ADM-123), Insights, Analytics, System health and the figures of automation. Today they draw with our own `Chart` and `TimelineChart` (`components/chart.tsx`, 371 lines): lines, bars and parts, series that differ by shape as well as colour, the numbers one press away, no dependency.

| | Our `Chart`, extended | shadcn Chart on Recharts 3 | BoardUI |
|---|---|---|---|
| What it is | Ours, SVG, already in the design check's allowed drawing files | shadcn's wrapper (`ChartContainer`, `ChartTooltip`, `ChartLegend`) around Recharts 3.11.3 | A design system of copy-in components on React Aria and Tailwind v4, with chart cards built on Recharts and data tables on TanStack Table (its own site) |
| Licence | ours | MIT (both) | free part MIT; Pro under "the BoardUI License", sold separately |
| Free part covers the need | yes | yes | **no**: of its chart cards, two are free (Orders and Revenue); the area, line, bar list, combo, funnel, heatmap, radar, radial, Sankey and scatter cards are Pro ($179, $249 or $449, one-time; the site does not say whether Pro code may be redistributed in an open-source product) |
| Maintenance | ours | Recharts: 12 stable releases in 12 months, 3 maintainers, organisation, 73.5 million weekly downloads, Scorecard 5.2 | The public repository says it is generated from BoardUI's source and takes no pull requests; no contributors or releases are visible; about 1,600 stars |
| Dependencies | none | Recharts has 10, among them Redux Toolkit, React Redux, Immer, reselect and `victory-vendor` (parts of d3) | React Aria (a third primitive library beside Base UI), TanStack Table, MapLibre for its map card; its `package.json` was not read |
| Size | 0 | Recharts 645 kB min, **173 kB gzip** for the whole package | not measured |
| CSP | fine | **shadcn's `ChartStyle` writes a `<style>` element with `dangerouslySetInnerHTML`**, which our CSP refuses; it would have to set its variables through `style` instead. Recharts itself only filters that prop out of its inputs and writes inline style attributes, which the CSP allows | not checked |
| Accessibility | numbers one press away, series by shape | Recharts' `accessibilityLayer` adds keyboard access and screen reader support | React Aria base; charts not checked |

**Pick: our own `Chart`, extended and restyled.** It already meets the standard ("series differ by shape as well as colour, and the numbers are one press away"), costs nothing and fits the CSP. Wave UI9 gives it the new tokens (`--chart-1` to `--chart-5`), a tooltip on Base UI's Popover, a stacked bar and an area form if the dashboards need them, and the card look of ADM-122. **Recharts is the measured fallback**: if UI9 finds a needed chart that would take more than about 300 lines of our own code (a brush for zooming a time range, for example), Recharts enters as a lazy chunk of the administration only, with shadcn's `ChartStyle` rewritten to set variables through `style`. **BoardUI is rejected:** its free part does not cover the charts, the rest is paid, it would bring React Aria beside Base UI, and its repository takes no outside work.

### 5.6 Dates, tables and other needs

| Need | Pick | Why |
|---|---|---|
| **Date picker** | **Native `<input type="date">` for now**; react-day-picker only if a calendar view is needed | Base UI has no calendar. react-day-picker 10.0.3 (MIT, released 2026-12-13, 9 releases in 12 months, 56.8 million weekly downloads, Scorecard 5.0) has **one** maintainer and needs date-fns (one maintainer); together about 37 kB gzip. The native field is accessible, localised and free. Revisit when a date range filter (audit log, analytics) needs a two-month view. |
| **Data tables** | **Our `TableBox`, `SortHeading`, `SortTable` and `ToolRow`**, restyled | Sorting, filtering and paging happen on the server, with their state in the address (spec 100). TanStack Table 9.3.1 (MIT, 11 releases in 12 months, organisation, 41.4 million weekly downloads, 31 kB gzip) is a good headless engine for client-side work; revisit for column resizing, pinning or a virtual list of thousands of rows in the browser. |
| **Resizable panels** | Our own edge on the sidebar, as today | It works; `react-resizable-panels` (one maintainer) adds nothing we need. |
| **Carousel** | none | No need. |
| **OTP field** | Base UI `OTP Field` | Part of the foundation; `input-otp` not needed. |
| **Icons** | Ours | `lucide-react` (ISC, one npm maintainer, latest release 2026-12-17) is rejected by the design standard. |
| **Animation** | CSS only (3.6) | `motion` 15 (70 kB gzip) and `tw-animate-css` are not needed: Base UI exposes `data-starting-style` and `data-ending-style` for CSS transitions. |
| **Class helpers** | Our own `cn` and `variants` (2.3) | `clsx` (last release 2024-04, one maintainer), `tailwind-merge` (one maintainer) and `class-variance-authority` (last release 2024-11, one maintainer) are small and replaceable with about 35 lines of our own; the `cn` package (MIT, shadcn's organisation, one maintainer, 10.5 kB gzip) is the fallback. |
| **Theme generation** | Our own OKLCH code in Go (4.4) | `culori` (60.7 kB min) and `colorjs.io` would put colour maths in the browser twice; the server is the single judge. tweakcn (Apache-2.0, a website and repository, not a dependency) is a fine tool for the designer of a preset, nothing more. |

---

## 6. Flair policy

The guide's third layer (React Bits, Magic UI, Aceternity, Animate UI and similar) is decoration: animated backgrounds, glowing borders, particle effects, typewriter text.

**Policy: no flair library in the product, and no flair in the screens where people work.**

1. **Licence.** React Bits and Animate UI are "MIT + Commons Clause" (their `LICENSE.md` files, read on 2026-12-17): commercial use is allowed, but the components may not be sold or redistributed "alone or in a bundle". Kenwerk is Apache-2.0 and anyone may redistribute it, in source and in builds; code under the Commons Clause cannot ride along, and `scripts/check-licenses.mjs` would refuse it as shipped code. The npm package of Animate UI says "SEE LICENSE IN LICENSE.md". Both are refused.
2. **Magic UI** is MIT (its repository) and has an organisation behind it, but its components serve landing pages; what each one depends on was not verified for this study (many animated components of this kind use `motion`, 70 kB gzip for the whole package). Aceternity's terms were **not verified** for this study; it is decoration either way. A product named "Beautiful UI" could not be identified; affectUI (75 of 314 items free under MIT, the rest from $249, aimed at agent interfaces) offers nothing the foundation lacks.
3. **Where flair may appear, if ever:** only on the login page, the start screen of a brand-new instance and the "Welcome to Kenwerk" showcase space; never in the tree, page, editor, settings or administration.
4. **Rules when it does:** our own CSS or a library that passes the licence gate and the dependency rule; loaded lazily, never in the main chunk; at most 15 kB gzip per effect; off under `prefers-reduced-motion`; nothing that moves for more than five seconds or flashes (WCAG 2.2.2, 2.3.1); no content that exists only inside an effect; and the product owner sees it as a picture first.

---

## 7. Waves

Every wave starts with its own study and spec, as `docs/blueprint/09-way-of-working.md` asks; this document is the study of the whole series and the spec of none. Every wave writes the routes it exposes, because the product owner asked on 2026-11-17 that every feature be reachable through the API. The numbers of new blueprint lines are given when each spec is written; no existing line disappears, as the product owner asked of every re-cut on 2026-12-06. The ADR of UI0 writes both rules down in the decision log, where they are not yet recorded as such.

Bundle figures are gzip, measured against the 764 kB main chunk and 25 kB of CSS of 2026-12-17. Each wave measures its own change and writes it in its report.

### UI0: Decision and spike

- **Scope:** the ADR for this study (it supersedes ADR-021's "no new dependency: menus and dialogs are our own" and the line "No Radix or other component library" of `docs/dependencies.md`, keeps ADR-034's one look and ADM-074's "no choice of whole themes", and records the picks of sections 2 and 5); a throwaway branch that sets up Tailwind v4 as 2.3 describes and rebuilds one component (`Menu`) on Base UI with the Kenwerk style; the extended check of 2.4 as a draft with failing tests for each new rule; dependency entries with licence, release, maintainers and Scorecard in `docs/dependencies.md`.
- **Acceptance:** the product owner agrees to the ADR; the spike passes the existing `Menu` browser tests and axe with no picture change; each new check rule fails on a planted violation; the CSP reports nothing. Two things the spike must settle and write down:
  - whether Tailwind's build (through Lightning CSS) leaves `light-dark()` in our tokens as written or rewrites it into a fallback; if it rewrites, the targets are set so it does not, because admin colours and `data-theme` rely on it;
  - how a component reaches tokens that have no Tailwind namespace (`--size-*`, `--layer-*`, `--weight-*`, `--motion-*`) while square-bracket values are refused: by declaring them in `@theme` under Tailwind's namespaces where one fits (`--spacing-*`, `--z-index` is not one, so layers stay in the Kenwerk style), or by keeping those properties in the semantic classes of the Kenwerk style only. The recommendation is the second: sizes, layers and motion belong to the look, so they live in `web/src/design/`.
- **Load budget:** none on the server; the spike reports its bundle change.
- **Tests and pictures:** no picture changes.
- **Risk:** low; the branch is thrown away. If the check cannot hold Tailwind to the tokens, the decision falls back to option B of 2.1 and UI1 drops Tailwind.

### UI1: Foundation, with no visible change

- **Scope:** `tailwindcss` and `@tailwindcss/vite` as development packages; `@base-ui/react` as the one runtime package; the layer order of 2.3 with today's sheets in `legacy`; the mechanical renames of colliding tokens; the semantic token layer (3.2) as aliases of today's values; `contrast-pairs.json` shared by the JavaScript and Go checks; the extended `check-design.mjs` and its tests; `components/ui/` with `cn.ts` and `variants.ts`; the Kenwerk style sheet; `CSPProvider disableStyleElements` at the root; `components.json` with `rtl: true`; the icons shadcn parts need; `docs/dependencies.md`, the inventory and `THIRD_PARTY_LICENSES` updated; the "UI stack" section of `CLAUDE.md` (7.3).
- **Acceptance:** all 382 pictures unchanged; `make check` and `scripts/e2e` green; the licence gate passes with `lightningcss` reported as a tool; no new runtime package beyond `@base-ui/react`, `@base-ui/utils`, `@floating-ui/react-dom` and `reselect`.
- **Load budget:** main chunk at most +5 kB (nothing uses Base UI yet); CSS at most +3 kB.
- **Tests and pictures:** none change; the new rules each have a failing test.
- **Risk:** medium: the renames touch every style sheet. They are mechanical and checked by the pictures.

### UI2: Primitives under the existing components

- **Scope:** move the insides of `Dialog`, `ConfirmDialog`, `Menu` and `MenuSub`, `ContextMenu`, `Tabs`, `Switch`, `Explain`, the popovers of `ToolRow` and `ValueCard`, `SplitButton` and `useToast` to Base UI, keeping their props; delete the replaced focus and positioning code.
- **Acceptance:** pictures unchanged, or each change listed and accepted as a fix; for each primitive a test of focus on open, focus return on close, Escape, outside press and scroll lock; axe clean.
- **Load budget:** main chunk at most +45 kB in total, offset by the code removed; the report states the net figure.
- **Tests and pictures:** existing tests stay green; new behaviour tests as above.
- **Risk:** medium: subtle changes of focus or of when menus close. The behaviour tests are written first.

### UI3: The token revision (the new look, all screens at once)

- **Scope:** the proposed values of 3.3 to 3.8: type scale, control sizes, row heights, radii, elevation, motion, focus ring; the success, warning and visited tokens; the severity order of notices; the Kenwerk style for every component already moved. No structure changes.
- **Acceptance:** the product owner approves about twenty representative screens as before and after pictures (light, dark, narrow, right-to-left) before the full update; every contrast pair passes; text at 200 percent zoom and with raised text spacing still fits; then all pictures are updated in one commit with the list of changes.
- **Load budget:** none on the server; CSS within ±5 kB.
- **Tests and pictures:** nearly all pictures change, on purpose.
- **Risk:** medium: a look the product owner does not like. Two directions are shown as pictures first (question 3).

### UI4: The frame and the page

- **Scope:** top bar, sidebar, tree look and density (28 px rows, buttons only on hover and focus, which builds SPC-110), page header buttons, byline, panels in the bottom end corner, file tiles and their links, code block header; Drawer for the sidebar and panels below 50rem; delete their legacy CSS.
- **Acceptance:** the arrangement rules of ADR-045 and specs 078 and 079 all still hold (a line-by-line table in the spec); pictures approved; the tree's keyboard tests green; targets at least 24 px.
- **Load budget:** none on the server; main chunk at most +10 kB.
- **Tests and pictures:** frame and page pictures change.
- **Risk:** low to medium.

### UI5: Admin colours

- **Scope:** section 4: the `theme` section, OKLCH derivation, the shared pairs in Go, preview and presets routes, `theme.css` with the font, the form with presets, picker, tiles and preview, the move from `accent_light` and `accent_dark`, the MCP tools, the audit details. Also the administration split into its own lazy chunk.
- **Acceptance:** no colour can be saved that fails a pair, through the form or the API; the suggestion is the nearest passing lightness; the stored resolved colours survive an upgrade; an instance with today's accent pair keeps exactly today's accent, hover and tint (algorithm 0) until an administrator saves; `theme.css` applies before the first paint (a browser test checks the first frame's colour); a token can preview but not save; `set_theme` through MCP creates a pending action; each change writes `settings.updated` in the same transaction; mutation tests for the contrast check and the session-only rule.
- **Load budget:** reading: one settings read per page load at most, `304` in steady state; saving: one write and one audit event. Main chunk at least 50 kB smaller after the administration moves to its own chunk.
- **Tests and pictures:** new pictures of the Look section, the preview with a failing colour, and three presets on the page and the frame; the default look unchanged.
- **Risk:** medium: colour maths. Tested against the CSS Color 4 sample values, and contrast against WCAG's formula, which `CheckAccent` already uses.

### UI6: Settings, administration and Your account

- **Scope:** `Field`, Select, Combobox, Number Field, Slider, OTP Field; `SettingsSection`, `SaveReset`, cards, badges, notices, empty and loading states; tables with column rules, truncation and a one-line tool row; the Summary cards; delete their legacy CSS.
- **Acceptance:** the rules of specs 081, 083 and 084 still hold; the Users table at 1,150 px wraps no name into more than two lines and breaks no address mid-word; pictures approved.
- **Load budget:** administration chunk at most +30 kB; main chunk at most +10 kB.
- **Tests and pictures:** settings, administration and account pictures change.
- **Risk:** medium: many screens.

### UI7: The editor's chrome

- **Scope:** strip, row of tools on Base UI's Toolbar, publish step, insert dialog, slash menu, cell menu, table bar, History panel, the contents of the floating bars; the document surface untouched.
- **Acceptance:** the rules of spec 082 still hold; every editor keyboard test green; the document surface's pictures unchanged (a picture of every block, as today).
- **Load budget:** main chunk at most +10 kB.
- **Tests and pictures:** editor chrome pictures change; document pictures do not.
- **Risk:** medium: the editor is the most used screen. Suggest mode (spec 105) adds tools here too, so the two waves agree on the order.

### UI8: Command menu

- **Scope:** `CommandMenu` (5.2), `Ctrl K`, the key cap in the search box, sources for pages, spaces, people, settings, recent items and actions; respects "shortcuts off" (ACC-025).
- **Acceptance:** everything it lists, the person may open (it uses the same routes, so permissions hold); screen readers hear the count of results; works below 50rem as a full-screen dialog.
- **Load budget:** search requests as the search box makes them, debounced; no new route.
- **Tests and pictures:** new pictures of the menu.
- **Risk:** low.

### UI9: Dashboards

- **Scope:** `Chart` with the new tokens, a Popover tooltip, stacked bars and areas as needed, the Summary, Insights, Analytics and System health cards; Recharts only by the rule of 5.5.
- **Acceptance:** every chart stands beside a sentence with its total and trend; series differ by shape; numbers one press away; empty says why.
- **Load budget:** reading: the same report routes; administration chunk at most +15 kB without Recharts (+175 kB if it enters, lazily, and only then).
- **Tests and pictures:** dashboard pictures change.
- **Risk:** low.

### 7.1 Order and dependencies

UI0 → UI1 → UI2 → UI3 → (UI4, UI5, UI6 in that order, UI5 may run beside UI4) → UI7 → UI8 → UI9. UI5 needs the semantic tokens of UI1 and the revised values of UI3, because the preview shows the new look. UI7 waits for suggest mode's tool decisions.

### 7.2 What this means for the design standard

Each look wave updates `docs/design/README.md` in the same change: UI1 its "Tokens" and "How the standard holds" parts, UI3 the values, UI4 to UI7 the "Components" table per family, and UI5 adds "Admin colours". The arrangement rules (ADR-045) do not change in any of these waves.

### 7.3 A "UI stack" section for `CLAUDE.md`

To add in wave UI1, under "Hard rules":

```markdown
## UI stack (ADR-0xx)
- **Foundation:** shadcn/ui components on **Base UI** (`@base-ui/react`), copied into
  `web/src/components/ui/` and adapted; Tailwind CSS v4 for structure only. Never Radix,
  React Aria, Vaul, Sonner, cmdk, lucide-react, class-variance-authority, clsx,
  tailwind-merge, tw-animate-css or motion without the product owner's approval.
- **Tokens decide:** Tailwind's default theme is off (`--*: initial`); the only theme is
  `web/src/design/tokens.css`. No arbitrary values (`[...]`), no opacity modifiers on
  colours, no `dark:` (tokens use `light-dark()`), logical utilities only (`ms-`, `ps-`,
  `start-`, `text-start`). `npm run design` enforces all of it.
- **The look lives in the Kenwerk style:** a component's visual classes (`cn-*`) are
  defined in `web/src/design/`; utilities in a component are layout only. Callers add
  layout utilities, never colours or sizes.
- **Adding a shadcn component:** run the shadcn CLI into a scratch folder with
  `rtl: true`, copy the component into `components/ui/`, replace icons with
  `components/icons.tsx`, replace `cva` and `cn` imports with ours, define its `cn-*`
  classes in the Kenwerk style, add the SPDX line `Apache-2.0 AND MIT` and the shadcn/ui
  credit, and never commit packages the CLI added.
- **Stays our own:** the document surface of the editor, the page tree, charts
  (`components/chart.tsx`), icons, logo and animals.
- **CSP:** no `<style>` elements and no `dangerouslySetInnerHTML`; Base UI runs under
  `CSPProvider disableStyleElements`. Run-time values go through `element.style` from a ref.
- **Feature layer:** Base UI's Toast, Drawer and Autocomplete (command menu); no
  number-animation, date-picker or table library before the product owner approves a need.
- **Flair:** none in the product (design study, section 6).
- **Admin colours:** components use semantic tokens only; never `color-mix()` or filters on
  `--primary`; every new colour pair a component draws goes into
  `web/src/design/contrast-pairs.json`.
```

---

## 8. Open questions for the product owner

Only the questions that are the product owner's to answer, each with a recommendation.

1. **The foundation.** shadcn/ui on Base UI with Tailwind v4 held to our tokens (option A of 2.1), which reverses ADR-021's "no new dependency" for menus and dialogs and adds one runtime package and two build tools? *Recommendation: yes, with the fallback to Base UI and our own CSS (option B) if the spike of UI0 shows the checks cannot hold Tailwind to the tokens.*
2. **Before or after 1.0.** The revision touches every screen, and 1.0 still has many waves to go. *Recommendation: UI0 to UI5 before 1.0, because people judge a product by its look first (spec 033 records the product owner's words: nobody takes the product if they do not like the design) and admin colours are a visible promise; UI6 to UI9 may follow 1.0 if time runs short.*
3. **How far the look moves.** Keep Stil (white and blue, quiet, ADR-034) and refine it with the values of section 3, or open a new direction? *Recommendation: refine Stil, and in UI3 show two variants of the refinement as pictures (one closer to today, one with the denser sizes and larger corners of section 3) before any picture is updated.*
4. **The colours an administrator may set.** Brand (with an optional dark variant), grey temperature and a plain or brand top bar, with eight presets, and nothing else? *Recommendation: yes; danger, warning and success stay fixed because they carry meaning.*
5. **A brand-coloured top bar.** Offer it as a choice (off by default), knowing it is the most visible change an administrator can make? It is a matter of look, so it stands on its own merit (recognising the instance at a glance), not on ADR-045, which covers arrangement only; the colour values remain ours and checked. *Recommendation: offer it; default plain.*
6. **Density.** One density for everyone (compact controls, 28 px rows), or also a per-person choice between compact and comfortable? *Recommendation: one density now; a personal choice after 1.0 if people ask, which the tokens make a change of values only.*
7. **Colours per space (SPC-156).** Should the first colour wave also let an instance offer several looks for spaces to choose from? *Recommendation: not in UI5; the data model leaves room, and SPC-156 says it needs its own study.*

---

## Answers (decided on the product owner's behalf on 2026-12-19)

Each answer takes the study's own recommendation.

1. **The foundation:** option A, shadcn/ui on Base UI with Tailwind v4 held to our tokens, with the fallback to Base UI and our own CSS (option B) if the spike of UI0 shows the checks cannot hold Tailwind to the tokens.
2. **Before or after 1.0:** UI0 to UI5 before 1.0; UI6 to UI9 may follow 1.0.
3. **How far the look moves:** refine the Stil look. UI3 first shows the refinement as two directions in pictures, and the product owner approves one before any picture is updated.
4. **The colours an administrator may set:** the four controls (brand, its optional dark variant, grey temperature, and a plain or brand top bar), with the presets. Danger, warning and success stay fixed.
5. **A brand-coloured top bar:** offered, off by default.
6. **Density:** one density for everyone.
7. **Colours per space (SPC-156):** not yet; it needs its own study.

---

## Appendix A: Verified facts

Measured on 2026-12-17. Sources: the npm registry (`registry.npmjs.org`, latest version, its publish date, licence field, publishers, direct dependencies), npm download counts (`api.npmjs.org`, last week), the GitHub API (stars, archived, last push, licence), bundlephobia (whole package, minified and gzip), and the OpenSSF Scorecard API (`api.securityscorecards.dev`). "n/a" means the service had no answer.

| Package | Version, released | Licence | npm maintainers | Weekly downloads | Direct deps | gzip (whole) | Scorecard | Verdict |
|---|---|---|---|---|---|---|---|---|
| `@base-ui/react` | 1.9.0, 2026-10-09 | MIT | 8 | 35.9 M | 5 | 162.5 kB | 7.6 | **Adopt** |
| `tailwindcss` | 4.3.5, 2026-11-06 | MIT | 3 | 202.7 M | 1 | build only | 6.7 | **Adopt** (dev) |
| `@tailwindcss/vite` | 4.3.5, 2026-11-06 | MIT | 3 | 78.9 M | 3 | build only | 6.7 | **Adopt** (dev) |
| `lightningcss` (through Tailwind) | 1.33.0, 2026-07-20 | MPL-2.0 | 1 | 280.5 M | 1 | build only | not checked | Accept as a tool only |
| shadcn/ui (copied code; `shadcn` CLI 4.24.1, 2026-12-04) | — | MIT | 2 | 19.3 M (CLI) | — | — | n/a | **Adopt** as copied code; the CLI is run, not installed |
| `radix-ui` | 1.9.0, 2026-12-16 | MIT | 2 | 30.9 M | 55 | 75.5 kB | 4.6 | Not chosen |
| `react-aria-components` | 1.23.0, 2026-12-02 | Apache-2.0 | 2 | 9.1 M | 8 | 276.6 kB | 8.5 | Not chosen; fallback |
| `sonner` | 2.0.8, 2026-08-09 | MIT | 1 | 62.5 M | 1 | 9.2 kB | n/a | **Reject** (CSP, one maintainer) |
| `cmdk` | 1.1.1, 2025-03-14 | MIT | 2 | 52.4 M | 4 (Radix) | 16.3 kB | n/a | **Reject** (no release in 21 months) |
| `vaul` | 1.1.2, 2024-12-14 | MIT | 1 | 33.0 M | 1 | — | — | **Reject** (README: unmaintained) |
| `@number-flow/react` | 0.6.2, 2026-07-18 | MIT | 1 | 3.3 M | 2 | 6.1 kB | n/a | **Reject** (not needed; inline styles) |
| `recharts` | 3.11.3, 2026-11-29 | MIT | 3 | 73.5 M | 10 | 173.4 kB | 5.2 | Fallback only, lazy |
| `@tanstack/react-table` | 9.3.1, 2026-10-12 | MIT | 3 | 41.4 M | 2 | 30.9 kB | n/a | Later, if needed |
| `react-day-picker` | 10.0.3, 2026-12-13 | MIT | 1 | 56.8 M | 2 | 19.5 kB | 5.0 | Later, if needed |
| `date-fns` | 4.4.0, 2026-05-29 | MIT | 1 | 132.5 M | 1 | 17.1 kB | not checked | Only with react-day-picker |
| `class-variance-authority` | 0.7.1, 2024-11-26 | Apache-2.0 | 1 | 93.4 M | 1 | 0.6 kB | not checked | **Reject**: write our own |
| `clsx` | 2.1.1, 2024-04-23 | MIT | 1 | 189.9 M | 1 | 0.3 kB | not checked | **Reject**: write our own |
| `tailwind-merge` | 3.7.3, 2026-12-01 | MIT | 1 | 126.6 M | 1 | 9.5 kB | not checked | Not needed |
| `cn` | 0.5.2, 2026-11-02 | MIT | 1 | 29.7 M | 0 | 10.5 kB | n/a | Fallback for class merging |
| `tw-animate-css` | 1.5.0, 2026-12-15 | MIT | 1 | 54.1 M | 1 | CSS | not checked | **Reject**: CSS transitions suffice |
| `lucide-react` | 1.94.0, 2026-12-17 | ISC | 1 | 152.5 M | 1 | — | not checked | **Reject**: our own icons |
| `motion` | 15.0.3, 2026-12-15 | MIT | 2 | 44.2 M | 1 | 70.1 kB | not checked | **Reject**: not needed |
| `culori` | 4.0.2, 2025-06-27 | MIT | 2 | 7.9 M | 1 | 21.7 kB | not checked | **Reject**: colour maths on the server |
| `@animate-ui/react` | 2.5.1, 2026-12-11 | "SEE LICENSE IN LICENSE.md" (MIT + Commons Clause) | 1 | 86 k | 1 | — | — | **Reject**: licence |
| React Bits (copy-in, `DavidHDev/react-bits`) | — | MIT + Commons Clause | — | — | — | — | — | **Reject**: licence |
| Magic UI (copy-in, `magicuidesign/magicui`) | — | MIT | organisation | — | not verified | — | — | Not in the product (section 6) |
| BoardUI (copy-in, `BoardUI/boardui`) | — | free part MIT; Pro paid | not visible | — | React Aria, TanStack Table, Recharts | — | — | **Reject** (5.5) |
| affectUI | — | 75 items MIT, the rest paid | — | — | none claimed | — | — | Not needed |
| Aceternity, "Beautiful UI" | — | not verified | — | — | — | — | — | Not considered further |
| `@tremor/react` | 3.18.7, 2025-01-13 | Apache-2.0 | 3 | 0.5 M | 7 | — | — | Not chosen (last push 2025-10) |

## Appendix B: Sources

Our own documents: `docs/design/README.md`; `docs/blueprint/02-clean-room-and-licensing.md`; `docs/blueprint/03-functional/` (NAV, PAG, SPC, ADM and ACC lines named above, and "Where we deliberately differ"); `docs/blueprint/10-decision-log.md` (ADR-021, ADR-026, ADR-030, ADR-031, ADR-034, ADR-035, ADR-036, ADR-045 to ADR-053); specs 013, 033 and 078 to 084; `docs/dependencies.md`; `docs/dependency-inventory.md`; `web/src/design/tokens.css`; `web/scripts/check-design.mjs`; `scripts/check-licenses.mjs`; `internal/settings/sections.go`; `internal/webui/webui.go`; `web/src/appearance.ts`; `web/src/views/admin-look.tsx`; the pictures in `web/e2e/design-baselines/`.

Outside sources, read on 2026-12-17:

- Base UI: quick start and component list, Drawer, Autocomplete and `CSPProvider` pages (`base-ui.com/react/...`).
- shadcn/ui: changelog ("Base UI as the Default", July 2026; "RTL Support", January 2026; "cn", September 2026), and the Base UI pages for Toast, Command, Drawer and Chart (`ui.shadcn.com/docs/...`); the source of `chart.tsx` and `button.tsx` for Base UI and `style-vega.css` in `shadcn-ui/ui`.
- Tailwind CSS v4: Theme variables, Preflight and Compatibility pages (`tailwindcss.com/docs/...`).
- CSS Color Module Level 4 (W3C): OKLab and OKLCH, conversion and gamut mapping.
- WCAG 2.2 (W3C): 1.4.3, 1.4.4, 1.4.11, 1.4.12, 1.4.13, 2.2.2, 2.3.1, 2.5.8.
- Sonner 2.0.8 build (`unpkg.com/sonner@2.0.8/dist/index.mjs`), Recharts 3.11.3 build, cmdk 1.1.1 build.
- Vaul README (`github.com/emilkowalski/vaul`); React Bits and Animate UI `LICENSE.md` files.
- BoardUI repository (`github.com/BoardUI/boardui`) and site (`boardui.com`); affectUI site (`affectui.com`); NumberFlow site (`number-flow.barvian.me`).
