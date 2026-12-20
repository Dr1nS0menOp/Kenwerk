# 123: The UI series (UI0 to UI9)

Status: UI0 built (the decision, this spec, the extended design check and the dependency entries); UI1 built (the foundation, with no visible change); UI2 to UI9 draft.
Phase: blueprint 08, the waves to 1.0 (`08-roadmap/05-waves-to-1-0.md`); UI0 to UI5 before 1.0, UI6 to UI9 after it if time runs short.

This spec carries the lines and the decisions of the series. The study behind it is `docs/reports/2026-12-17-design-system-study.md` (called "the study" below); this spec does not repeat its reasoning, and where the two differ, this spec and ADR-059 hold.

## Problem

The function of the interface is right, but its look and feel fall short: too few design decisions are tokens, every control is our own and was styled on its own, and the style sheets grew per screen (study, 1.3). The product owner asked on 2026-12-17 for shadcn/ui as the base, for colours an administrator can adjust, and for a concept and a design system before any building, keeping the familiar arrangement and revising it properly.

## Behaviour

Nothing changes for a person in UI0. The series changes the interface in two kinds of wave:

- **Engine waves** (UI1, UI2) swap what lies under the screens and leave every design picture unchanged. A changed picture means the swap was not neutral.
- **Look waves** (UI3, UI4, UI6, UI7) change pictures on purpose, after the product owner has seen before and after pictures.

The wave list, from the study's section 7; each wave starts with its own study and spec lines, as `docs/blueprint/09-way-of-working.md` asks, and writes the routes it exposes.

| Wave | Scope | Acceptance | Load budget | Pictures |
|---|---|---|---|---|
| **UI0** Decision and spike | ADR-059; this spec; a throwaway branch with Tailwind v4 set up as the study's 2.3 says and `Menu` rebuilt on Base UI; the extended design check of 2.4 with a failing test per rule; the dependency entries | The ADR recorded; each new rule of the check fails on a planted violation; the spike's results written down (below) | None on the server; the spike reports its bundle change | None change |
| **UI1** Foundation, with no visible change | `tailwindcss` and `@tailwindcss/vite` (development), `@base-ui/react` (runtime); the layers `theme, base, legacy, components, utilities` with today's sheets in `legacy`; the renames of the colliding tokens (`--color-accent*` to `--color-brand*`, `--color-muted` to `--color-ink-muted`) and of the 22 colliding classes (D14); the semantic token layer of the study's 3.2 as aliases; `contrast-pairs.json` shared by the JavaScript and Go checks; `components/ui/` with `cn.ts` and `variants.ts`; the Kenwerk style sheet; `CSPProvider disableStyleElements` at the root; `components.json` with `rtl: true`; the icons shadcn's parts need; the inventory and `THIRD_PARTY_LICENSES`; the "UI stack" section of `CLAUDE.md` (study, 7.3) | All pictures unchanged; `make check` and `scripts/e2e` green; the licence gate passes with `lightningcss` and `graceful-fs` as tools; no runtime package beyond `@base-ui/react`, `@base-ui/utils`, `@floating-ui/react-dom` and `reselect` | Main chunk at most +5 kB gzip; CSS at most +3 kB gzip | None change |
| **UI2** Primitives under the existing components | The insides of `Dialog`, `ConfirmDialog`, `Menu` and `MenuSub`, `ContextMenu`, `Tabs`, `Switch`, `Explain`, the popovers of `ToolRow` and `ValueCard`, `SplitButton` and `useToast` move to Base UI, keeping their props; the replaced focus and placement code goes. First the findings F1 to F4 of the spike (below) | Pictures unchanged, or each change listed and accepted as a fix; per primitive a test of focus on open, focus return, Escape, outside press and scroll lock; axe clean | Main chunk at most +45 kB gzip, net of what is removed | None change, or each listed |
| **UI3** The token revision | The values of the study's 3.3 to 3.8 (type scale, control sizes, rows, radii, elevation, motion, focus ring), the success, warning and visited tokens, the severity order of notices, the Kenwerk style for every moved component; no structure changes | The product owner approves about twenty screens as before and after pictures in two directions first (D3); every contrast pair passes; 200 percent zoom and raised text spacing fit; then all pictures in one commit with the list of changes | CSS within ±5 kB | Nearly all, on purpose |
| **UI4** The frame and the page | Top bar, sidebar, the tree's look and density (28 px rows, row buttons on hover and focus only, which builds SPC-110), page header buttons, byline, the panels in the bottom end corner, file tiles, code block header; a Drawer for the sidebar and panels below 50rem; their legacy CSS goes | Every arrangement rule of ADR-045 and specs 078 and 079 still holds (a table line by line); pictures approved; the tree's keyboard tests green; targets at least 24 px | Main chunk at most +10 kB | Frame and page |
| **UI5** Admin colours | The study's section 4: the `theme` section, OKLCH derivation, the shared pairs in Go, the preview and presets routes, `theme.css` with the font, the form, the move from `accent_light` and `accent_dark`, the MCP tools, the audit details; the administration in its own lazy chunk. The four controls of D4 and the top bar of D5; no colours per space (D7) | No failing colour can be saved through the form or the API; the suggestion is the nearest passing lightness; an instance with today's accent keeps exactly today's accent, hover and tint until an administrator saves; `theme.css` applies before the first paint; a token can preview but not save; `set_theme` through MCP makes a pending action; each change writes `settings.updated` in the same transaction | Reading: one settings read per page load at most, `304` when nothing changed; saving: one write and one audit event; main chunk at least 50 kB smaller | Look section, a failing colour, three presets |
| **UI6** Settings, administration and Your account | `Field`, Select, Combobox, Number Field, Slider, OTP Field; `SettingsSection`, `SaveReset`, cards, badges, notices, empty and loading states; table column rules and truncation; the Summary cards; their legacy CSS goes | The rules of specs 081, 083 and 084 hold; the Users table at 1,150 px wraps no name past two lines and breaks no address in a word; pictures approved | Administration chunk at most +30 kB, main at most +10 kB | Settings, administration, account |
| **UI7** The editor's chrome | Strip, row of tools on Base UI's Toolbar, publish step, insert dialog, slash menu, cell menu, table bar, History panel, the contents of the floating bars; the document surface untouched | The rules of spec 082 hold; every editor keyboard test green; the document pictures unchanged | Main chunk at most +10 kB | Editor chrome only |
| **UI8** Command menu | `CommandMenu` on Base UI's Autocomplete in a Dialog, `Ctrl K`, the key cap in the search box, sources for pages, spaces, people, settings, recent items and actions; respects "shortcuts off" (ACC-025) | It lists only what the person may open; screen readers hear the count; works below 50rem as a full-screen dialog | Search requests as the search box makes them; no new route | New pictures of the menu |
| **UI9** Dashboards | `Chart` with the new tokens, a Popover tooltip, stacked bars and areas as needed, the Summary, Insights, Analytics and System health cards; Recharts only by the study's 5.5 | Every chart stands beside a sentence with its total and trend; series differ by shape; numbers one press away | Administration chunk at most +15 kB without Recharts | Dashboards |

Order: UI0, UI1, UI2, UI3, then UI4, UI5 and UI6 (UI5 may run beside UI4), UI7, UI8, UI9. UI5 needs the semantic tokens of UI1 and the values of UI3; UI7 waits for the tool decisions of suggest mode (spec 105). Each look wave updates `docs/design/README.md` in the same change; the arrangement rules of ADR-045 change in none of them. No line of the blueprint disappears in any re-cut of these waves (ADR-059).

## Permissions and audit

None in UI0. UI5 is the only wave that adds routes and state; its rules are the study's 4.8 (session-only changes under `/admin/`, pending actions for assistants by ADR-053, `settings.updated` in the same transaction). Every wave writes the routes it exposes, because every feature is reachable through the API (ADR-059).

## Load budget

None on the server in UI0. The bundle budgets per wave are in the table above, measured in gzip against the build of the wave's base.

## Decisions

Decided on the product owner's behalf on 2026-12-19, and open to being overruled:

- **D1 (question 1 of the study).** Option A: shadcn/ui on Base UI with Tailwind v4 held to the tokens, with option B (Base UI and our own CSS, no Tailwind) as the fallback if the check cannot hold Tailwind to the tokens. The spike showed that it can (D10 to D15 and the spike's results), so option A stands.
- **D2 (question 2).** UI0 to UI5 before 1.0; UI6 to UI9 may follow 1.0 if time runs short.
- **D3 (question 3).** Stil is refined, not replaced; UI3 shows two directions as pictures first, one closer to today and one with the denser sizes and larger corners of the study's section 3.
- **D4 (question 4).** An administrator sets four things: the brand colour, an optional brand colour for dark, the temperature of the greys, and a plain or a brand top bar, with eight presets. Danger, warning and success stay fixed.
- **D5 (question 5).** The brand top bar is offered and off by default.
- **D6 (question 6).** One density for everyone.
- **D7 (question 7).** No colours per space in UI5; the data model of the study's 4.6 leaves room for SPC-156.

UI0's own decisions, made by the builder on the product owner's behalf on 2026-12-19:

- **D8. `light-dark()` is kept as written.** The spike settled the first open question. Tailwind's own pass through Lightning CSS never rewrites `light-dark()` (it excludes that feature). But Vite's CSS minifier, which is Lightning CSS too, already rewrites it on main today: the 49 `light-dark()` of `tokens.css` become 108 references to `--lightningcss-light` and `--lightningcss-dark`, switched by a `prefers-color-scheme` query and by every `color-scheme` declaration, which is why `data-theme` keeps working. Run-time values set through `element.style` (the admin accent today, `theme.css` in UI5) are never rewritten, so two mechanisms would decide the theme side by side. UI1 sets `build.cssTarget` in `web/vite.config.ts` to the browsers that have `light-dark()` (Chrome and Edge 123, Firefox 120, Safari 17.5); the spike showed the minifier then leaves all 49 as written and the CSS is 0.2 kB gzip smaller. Those browsers are the floor anyway, because the admin accent already sets `light-dark()` at run time.
- **D9. Tokens without a Tailwind namespace stay in the semantic classes.** The spike settled the second open question as the study recommends: `--size-*`, `--layer-*`, `--weight-*` and `--motion-*` are reached only from the Kenwerk style in `web/src/design/`, never through a utility. Tailwind's theme names only the tokens that have a namespace of its own (`--color-*`, `--text-*`, `--font-*`, `--leading-*`, `--radius-*`, `--shadow-*`) and the spacing steps. The spike's `Menu` needed `--size-menu` and `--layer-menu` and reached both from `.menu-positioner` and the legacy `.menu-list`. A utility that would carry such a value is refused by the check: `z-10` writes `z-index: 10` (needs `--layer-*`), `duration-120` writes `transition-duration: 120ms` (needs `--motion-*`), `font-bold` and `z-menu` generate nothing.
- **D10. Spacing steps are tokens in Tailwind's theme, with no bare `--spacing`.** The study proposed `--spacing: 4px` with the check allowing only the token steps. The spike found a stricter way: the theme names each step (`--spacing-2: var(--space-2)`, `--spacing-2\.5: var(--space-2-5)`, and `--spacing-0: 0`) and has no `--spacing`, so `p-2` writes `padding: var(--space-2)` and `p-7` generates nothing at all. The check still refuses a step that is not a token, so a builder sees why. A utility then names the token itself, which also lets the check count tokens used through utilities.
- **D11. Tailwind's theme is a mirror: `@theme inline reference`, every entry `--x: var(--x)`.** `inline` makes a utility write `var(--token)`; `reference` keeps Tailwind from writing a second copy of the token, so `tokens.css` stays the one place for values. The check does not count a token named only in the theme as used.
- **D12. Physical utilities are refused on both axes.** Tailwind 4.3 has logical utilities for the block axis too (`pbs-`, `mbs-`, `inline-`, `block-`, `min-inline-`, `max-block-`), so the check refuses `mt-`, `pt-`, `w-`, `h-`, `size-`, `top-` and `bottom-` as well as the inline ones the study listed, as the CSS rule already does for `margin-top`, `width` and `height`.
- **D13. What Tailwind generates is checked by the rules of our own sheets.** Besides the rules on how a class is written, the check asks Tailwind's compiler for the CSS of each utility the code uses and runs it through the same rules as `web/src/design/` (colours, physical properties, the token-only properties, spacing literals), leaving out only Tailwind's own `--tw-*` machinery. This catches what a list of names would miss, such as `sr-only` (physical `width`) and `p-px` (`padding: 1px`). `color-mix()` and literal durations are now refused in our sheets too; none of today's sheets uses either.
- **D14. A class of ours that Tailwind can also generate is refused.** The utilities layer beats the legacy layer, so `.grid`, `.grow`, `.table-cell` and `.zoom-20` to `.zoom-200` (22 classes today) would gain a second, stronger rule wherever the word appears in a source file. UI1 renames them; until then the spike kept them out of the build with `@source not inline(...)`, which the check honours.
- **D15. The check works before Tailwind is installed.** It lands in UI0, ahead of the packages: Tailwind's compiler is loaded only when `web/src/design/app.css` imports Tailwind, and until then nothing counts as a utility, so every class still needs a style of ours. The unit tests use a stand-in for the compiler; the spike ran every rule against the real one (below). The classes given to `cn(...)` and `variants(...)` and the classes of `@apply` are checked like `className`.
- **D16. Base UI's positioner variables are allowed in our sheets.** `--available-height`, `--available-width`, `--anchor-height`, `--anchor-width` and `--transform-origin` are measured by Base UI at run time and are not design values; no other variable outside the tokens is.
- **D17. `contrast-pairs.json` moves in UI1, not UI0.** It is shared with the Go check of UI5, and UI1 changes the token names it holds; moving it twice is waste.
- **D18. Mutation lines.** UI0 adds no Go code and no security rule, so `scripts/mutation-check.sh` gains no line; the check's own tests prove each rule fails on a violation, as the rest of `check-design.test.mjs` does.

## The spike of UI0

Branch `wave-ui0-spike` (pushed, not to be merged), three commits on main `7de05314`: Tailwind set up as the study's 2.3 says, the extended check, and `Menu` and `MenuSub` on Base UI 1.10.0. Measured in the local development image on 2026-12-19.

**Setup.** `web/src/design/app.css` as the one entry: the layer order `theme, base, legacy, components, utilities`; Tailwind's utilities only, no preflight; `tokens.css` in `theme`, the nine sheets of today in `legacy`; the `@theme inline reference` mirror of D11 with `--*: initial`. `@tailwindcss/vite` in `vite.config.ts`. `main.tsx` imports the one entry and wraps the app in Base UI's `CSPProvider` with `disableStyleElements`, so Base UI writes no `<style>` element.

**Light-dark (D8).** Tailwind's own Lightning CSS pass leaves `light-dark()` alone; Vite 8's CSS minifier does not. On main today the built CSS holds no `light-dark()` at all: the minifier rewrote all 49 into 108 `--lightningcss-*` variables, for the default browser targets. With `build.cssTarget` set to Chrome 123, Edge 123, Firefox 120 and Safari 17.5, the first versions that support `light-dark()`, all 49 stay as written and no `--lightningcss-*` variable is left. UI1 sets that target; it also writes down the browser floor it implies.

**Tokens without a namespace (D9).** Tailwind reaches a token only through a theme namespace. `--layer-*`, `--motion-*` and the other tokens with no namespace generate no utility (`z-menu` and `duration-120` with our mirror: nothing, or a literal the check refuses), so they stay in semantic classes in `kenwerk-style.css`, as `.menu-positioner { z-index: var(--layer-menu); }` does in the spike.

**What Tailwind generates.** Probed on the real compiler: with the mirror, `p-7`, `bg-red-500`, `text-gray-500`, `font-bold` and `z-menu` generate nothing; `p-px`, `ml-`, `mt-`, `w-`, `h-`, `size-`, `text-left`, `float-left`, `border-l`, `rounded-l`, `z-10`, `duration-120`, arbitrary values, the `(--var)` shorthand, `dark:`, `!` and opacity modifiers (as `color-mix()`) still do. Those are what the check refuses (D12, D13). Of our 1,002 semantic classes, 22 are also Tailwind utilities (D14).

**The check on the real compiler.** A planted violation of each rule, on the spike branch with Tailwind installed: every rule fired (41 problems, the 22 collisions among them once the `@source not inline` line was removed); with the plants taken out, `Design OK`.

**Menu on Base UI.** `Menu` and `MenuSub` rebuilt on `Menu.Root`, `Menu.Portal`, `Menu.Positioner` and `Menu.Popup`, with the portal's container set to the `.menu` root so today's sheets still apply. `ContextMenu` keeps the plain items. Web checks (tsc, eslint, prettier, strings, design, vitest: 1,419 tests) pass. The browser tests that touch a menu (frame, reading, walk, blocks, dynamic blocks, editor feedback, links and tables, account): 16 of 25 pass. The 9 that fail show four findings, which UI2 solves before it rebuilds a second component:

- **F1. Axe refuses Base UI's focus guards.** Base UI puts a `<span tabindex="0" aria-hidden="true">` before and after an open popup, to keep focus inside; axe reports `aria-hidden-focus` on it. Six of the nine failures, in frame, links and tables, and reading. `modal={false}` does not remove them. UI2 must find a way that keeps axe clean (a Base UI option, an upstream fix, or a narrow, written exception agreed with the product owner) before any component moves; it is the first question of UI2.
- **F2. Typeahead.** Typing `p` with "Default" focused did not move to "Purple" in the colour menu of a block.
- **F3. Right to left.** In a right-to-left page, ArrowRight did not close the Theme submenu. The spike reads the direction once, at render; UI2 follows the page's direction as it changes.
- **F4. Reopening at once.** Opening "Order and view" again right after choosing "A to Z" did not open it.

**CSP.** The browser-test fixture fails a test on any CSP violation; none of the 16 passing tests reported one, with `disableStyleElements` on.

**Bundle,** built in the same image as main `7de05314`:

| | main | spike | change |
| --- | --- | --- | --- |
| main script, gzip | 783,655 B | 823,074 B | +39.4 kB |
| CSS, gzip | 24,787 B | 26,243 B | +1.46 kB |
| code highlighting chunk, gzip | 246,335 B | 246,336 B | none |

The script grows by Base UI and its floating-ui adapter; the menu code it replaces is small. The CSS grows by the utilities the spike used and the kept `light-dark()`, less the 108 rewritten variables.

**Packages.** `@base-ui/react` 1.10.0 was released the day before the spike. Installing it moves `@floating-ui/core` and `@floating-ui/dom` from 1.8.0 to 1.8.1 and `@floating-ui/utils` from 0.2.12 to 0.2.13, which TipTap's menus share; UI1 runs the editor tests on that change.

**Design pictures.** The whole `0-design.spec.ts`, once, in the local image: 102 passed, 3 failed, and 167 did not run because the serial group they belong to stops at its first failure. The three: the more-actions menu (1 % of its pixels differ; the cause was not examined), the people of an instance at 1,150 px (2 %), and the tool row of Users with More filters open (axe, F1 again). No baseline was changed. The three run again on the code of main in the same image: the people at 1,150 px differs there by the same 10,493 pixels, so that one is local rendering, not the spike; the other two pass there, so the menu picture and F1 are the spike's. The menu tests above, run again on the code of main in the same image without the dynamic blocks spec, pass 24 of 24, the nine that fail on the spike among them.

## Acceptance criteria (UI0)

- [x] ADR-059 in `docs/blueprint/10-decision-log.md`, superseding the two lines named, keeping ADR-034 and ADM-074, writing down the two rules.
- [x] This spec, with the wave list and UI0's decisions.
- [x] Each new rule of the check fails on a planted violation, in `check-design.test.mjs` and on the real compiler in the spike.
- [x] The check passes on main as it is (`Design OK`).
- [x] The two open questions settled and written down (D8, D9).
- [x] The spike's Menu tests, axe, CSP and bundle reported (above).
- [x] `docs/dependencies.md` lists the packages with licence, release, maintainers and Scorecard of 2026-12-19.

## Wave UI1: the foundation

Built on main `59703795`, branch `wave-ui1`; the report is `docs/reports/2026-12-19-wave-ui1.md`.

**What it holds.** `@base-ui/react` 1.10.0 (runtime) and `tailwindcss` and `@tailwindcss/vite` 4.3.5 (development), pinned exactly; the lock equals the spike's. `web/src/design/app.css` as the one entry, with the layers and the theme of the spike, `source('..')` so the browser tests and scripts are not scanned, and the `@source not inline` line gone because the classes are renamed. `build.cssTarget` as D8. `CSPProvider disableStyleElements` around the app. The renames of the colliding tokens and of the 22 classes (`grow` to `spread`, `table-cell` to `cell-corner`, the `grid` style of the people block to `tiled`, `zoom-20` to `zoom-200` to `zoom-step-20` to `zoom-step-200`). The semantic layer of the study's 3.2 in `tokens.css`, with today's names as its aliases. `contrast-pairs.json`, read by the check. `components/ui/cn.ts` and `variants.ts` with their tests, `kenwerk-style.css`, `web/components.json`. The "UI stack" section of `CLAUDE.md`, the "Tokens" and "How the standard holds" parts of the design standard, the inventory and `docs/dependencies.md`.

Decided by the builder on the product owner's behalf on 2026-12-19:

- **D19. The browser floor is Chrome and Edge 123, Firefox 120 and Safari 17.5.** It follows from D8 and is now a non-functional requirement in blueprint 03. The product owner has been asked; it stands unless they object. Before, the minifier rewrote `light-dark()` for older browsers, so the static colours would still have worked there.
- **D20. The semantic tokens are named in the `--color-*` namespace** (`--color-background`, `--color-primary`, `--color-muted`, `--color-accent` and the rest), not bare as in shadcn/ui (`--background`). Tailwind's colour utilities read that namespace, so the theme stays a mirror of the letter of D11 (`--x: var(--x)`), the contrast check keeps one prefix, and the design standard keeps one group for colours.
- **D21. The semantic tokens hold the values; today's names are their aliases.** So a token that nothing names yet would fail "every token is used"; UI1 therefore adds only the semantic tokens that alias a name of today. Left for the wave that first uses them: `--color-card`, `--color-popover`, `--color-ring`, `--color-accent-foreground`, `--color-info-tint` and the chart colours; `--color-success`, `--color-warning*` and `--color-link-visited` carry new values or new pairs and belong to UI3. `--color-on-accent` keeps its name, as it collides with nothing; it is an alias of `--color-primary-foreground`.
- **D22. The admin accent writes `--color-primary`, `--color-primary-hover` and `--color-primary-tint`**, the tokens that hold the values; the aliases carry it to the legacy sheets. The people browser test checks both names.
- **D23. The contrast check follows aliases and refuses what it cannot read.** A pair is followed through tokens that only name another one, in each theme; a chain that ends nowhere or loops, and a value that is not a hexadecimal colour, are problems. Before, such a value gave a ratio of NaN, which passed every comparison. The pairs name the semantic tokens.
- **D24. Printing with an explicit dark choice now prints light.** The print rule of `layout.css` (`color-scheme: light`) lies in `legacy`, above the tokens in `theme`, so it now wins over `:root[data-theme='dark']`, which won before by specificity alone. That is what the print rule meant; it is the one behaviour the layers change. No picture shows print, so a browser test in `reading.spec.ts` chooses dark and checks that the page prints on white.
- **D25. Tailwind reads the code under `src`.** A word there that names a utility (`hidden`, `flex`, `grow`) adds its rule to the built CSS, 0.84 kB gzip in all with Tailwind's own header, but it applies only to an element with that class, and no class of ours is one (D14). Limiting the scan to `components/ui/` would save those bytes, but a utility in another folder would then silently generate nothing; the bytes are within the budget.
- **D26. No icons added, and no shadcn/ui licence text yet.** `icons.tsx` already has what shadcn's parts need: `IconTick`, the four chevrons, `IconClose`, `IconOpenCircle` and `IconMore`. No shadcn/ui file is copied in UI1, so its licence text comes with the first copied file in UI2.
- **D27. The inventory marks `@base-ui/react`, and Tailwind's packages as build tools, `architecture`.**
- **D28. The design check guards the renames.** A semantic colour (`var(--color-muted)`, `var(--color-accent)` and the other fourteen) in a sheet that `app.css` imports into `legacy` is refused, as there it is most likely an older name that now means something else. The classes `grow`, `grid`, `table-cell` and `zoom-N` in code are refused with their new names (`spread`, `tiled`, `cell-corner`, `zoom-step-N`), even though Tailwind would generate them.

**Measured** in the local development image, against a build of main `59703795` in the same image (gzip):

| | main | UI1 | change |
| --- | --- | --- | --- |
| main script | 783,655 B | 783,660 B | +5 B |
| CSS | 24,787 B | 25,763 B | +0.98 kB |
| code highlighting chunk | 246,335 B | 246,335 B | none |

The built CSS keeps all 49 `light-dark()` and holds no `--lightningcss-*` variable (108 before). The renames alone were proven to change nothing but names: the built CSS and script with the new names mapped back are byte-equal to main's.

## Acceptance criteria (UI1)

- [x] The whole `0-design.spec.ts` in the local image: 272 tests passed, none failed or skipped, no baseline changed.
- [x] The packages installed; no runtime package beyond `@base-ui/react`, `@base-ui/utils`, `@floating-ui/react-dom` and `reselect`; the licence gate passes with `lightningcss` and `graceful-fs` as tools.
- [x] The design check on the real compiler: `Design OK`; a planted `p-7`, `ml-2`, `z-10` and a class `.flex` of ours each fail, and so do a planted `var(--color-muted)` in `layout.css` and the classes `grow` and `zoom-150` in a view (D28).
- [x] Printing with dark chosen prints light (D24): the new test in `reading.spec.ts` passes.
- [x] Main script at most +5 kB and CSS at most +3 kB (above).
- [x] The editor tests after the `@floating-ui` change: vitest (1,436 tests) and the browser tests of the editor and of the touched specs (201 tests) pass.

## How the product owner tests UI1

Nothing to try in the product: UI1 changes nothing a person sees, apart from printing a page with dark chosen (D24). To approve: the browser floor (D19) and the decisions D20 to D28.

## How the product owner tests UI0

Nothing to try in the product: UI0 changes nothing a person sees. To approve: ADR-059 (the stack and the two rules), decisions D1 to D7 taken on your behalf, the version of Base UI (1.10.0, one day old when read), and the findings of the spike that UI2 must solve first.

## Provenance

Own design, from the study and its sources (study, appendix B). Read again on 2026-12-19: the npm registry and the OpenSSF Scorecard API for the facts in `docs/dependencies.md`; the Base UI 1.10.0 package's own documentation and type declarations (menu, CSP provider, direction provider) and the Tailwind 4.3.5 packages, as installed on the spike branch.
