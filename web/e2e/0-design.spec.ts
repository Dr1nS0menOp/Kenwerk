// SPDX-License-Identifier: Apache-2.0
// The design standard as pictures (docs/design/README.md). A screen that drifts
// from its approved look fails here. When a change is meant to look different:
//   scripts/e2e design.spec.ts --update-snapshots
// and look at the new pictures in web/e2e/design-baselines/ before committing.
// The 0 makes this file run first: the pictures need a database that the other
// tests have not touched yet, because those share spaces with all members.
import type { Browser, Locator, Page } from '@playwright/test';
import {
  ADMIN,
  adminRequest,
  checkAccessibility,
  createNamedUser,
  createUser,
  EDITOR,
  editorSettled,
  expect,
  grant,
  login,
  newSpace,
  paragraph,
  PASSWORD,
  publishedPage,
  SIGNED_FLOW,
  signer,
  test,
  totpCode,
  unique,
  pageMenu,
  openRestrictions,
  rulesAsTheForm,
} from './helpers';
import { syntheticBackup } from './zip';

const READER = { email: 'anna.visser@example.com', name: 'Anna Visser' };
const NARROW_SCREEN = { width: 420, height: 800 };

const FILE_NAME = 'Welcome pack.pdf';

const documentWithEverything = (fileId: string) => ({
  type: 'doc',
  content: [
    {
      type: 'paragraph',
      content: [
        { type: 'text', text: 'Welcome to the team. This page explains how we ' },
        { type: 'text', marks: [{ type: 'bold' }], text: 'work together' },
        { type: 'text', text: ', and where to find what you need in your ' },
        { type: 'text', marks: [{ type: 'code' }], text: 'first week' },
        { type: 'text', text: '.' },
      ],
    },
    { type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text: 'Your first day' }] },
    {
      type: 'bulletList',
      content: ['Meet your buddy', 'Set up your laptop', 'Read the handbook'].map((text) => ({
        type: 'listItem',
        content: [{ type: 'paragraph', content: [{ type: 'text', text }] }],
      })),
    },
    {
      type: 'blockquote',
      content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Ask early, ask often.' }] }],
    },
    {
      type: 'codeBlock',
      attrs: { language: 'js' },
      content: [{ type: 'text', text: "const greeting = 'hello';" }],
    },
    { type: 'file', attrs: { attachment_id: fileId, filename: FILE_NAME } },
  ],
});

const words = (text: string) => ({ type: 'paragraph', content: [{ type: 'text', text }] });
const coloured = (color: string) => ({
  type: 'text',
  marks: [{ type: 'textColor', attrs: { color } }],
  text: `${color} `,
});
const cell = (text: string, background?: string) => ({
  type: 'tableCell',
  attrs: { background },
  content: [words(text)],
});

/** One of everything a writer can add, to see them together in both themes. */
const documentWithBlocks = {
  type: 'doc',
  content: [
    {
      type: 'paragraph',
      content: [
        ...['grey', 'slate', 'red', 'orange', 'amber', 'green'].map(coloured),
        ...['teal', 'blue', 'indigo', 'purple', 'pink', 'brown'].map(coloured),
      ],
    },
    {
      type: 'paragraph',
      content: ['grey', 'yellow', 'green', 'blue', 'purple', 'red'].flatMap((color) => [
        { type: 'text', marks: [{ type: 'highlight', attrs: { color } }], text: color },
        { type: 'text', text: ' ' },
        { type: 'status', attrs: { text: 'Status', color } },
        { type: 'text', text: ' ' },
      ]),
    },
    {
      type: 'paragraph',
      content: [
        { type: 'text', text: 'Agreed on ' },
        { type: 'date', attrs: { value: '2026-11-05' } },
        { type: 'text', text: ' with H' },
        { type: 'text', marks: [{ type: 'subscript' }], text: '2' },
        { type: 'text', text: 'O and E=mc' },
        { type: 'text', marks: [{ type: 'superscript' }], text: '2' },
      ],
    },
    { type: 'paragraph', attrs: { align: 'center' }, content: [{ type: 'text', text: 'In the centre' }] },
    { type: 'paragraph', attrs: { indent: 1 }, content: [{ type: 'text', text: 'One step in' }] },
    ...['info', 'note', 'success', 'warning', 'error'].map((kind) => ({
      type: 'panel',
      attrs: { kind },
      content: [words(`A panel of the kind ${kind}.`)],
    })),
    {
      type: 'expand',
      attrs: { title: 'A section that starts open', open: true },
      content: [
        words('Words inside the section.'),
        { type: 'expand', attrs: { title: 'A section inside it' }, content: [words('Hidden.')] },
      ],
    },
    {
      type: 'columns',
      attrs: { layout: 'wide-start' },
      content: [
        { type: 'column', content: [words('The wide first column holds the main text of this part.')] },
        { type: 'column', content: [words('A narrow second column.')] },
      ],
    },
    { type: 'decision', content: [{ type: 'text', text: 'We go ahead with the new editor.' }] },
    {
      type: 'codeBlock',
      attrs: { language: 'js', title: 'greeting.js', line_numbers: true },
      content: [{ type: 'text', text: "const greeting = 'hello';\nconsole.log(greeting);" }],
    },
    {
      type: 'table',
      content: [
        {
          type: 'tableRow',
          content: [
            { type: 'tableHeader', content: [words('Name')] },
            { type: 'tableHeader', content: [words('State')] },
          ],
        },
        { type: 'tableRow', content: [cell('Editor', 'green'), cell('Done')] },
        { type: 'tableRow', content: [cell('Reading', 'yellow'), cell('Next')] },
      ],
    },
  ],
};

/**
 * Pictures must not depend on which font the test image calls its system font,
 * so they use one font on purpose. The app itself keeps the system font.
 */
async function useFixedFont(page: Page) {
  await page.evaluate(() => {
    document.documentElement.style.setProperty('--font-system', "'Liberation Sans', sans-serif");
  });
}

const asDocument = (text: string) => ({ type: 'doc', content: [words(text)] });

const documentWithTask = (person: string) => ({
  type: 'doc',
  content: [
    words('We keep the kitchen rota up to date.'),
    {
      type: 'taskList',
      content: [
        {
          type: 'taskItem',
          attrs: { checked: false },
          content: [
            {
              type: 'paragraph',
              content: [
                { type: 'text', text: 'Empty the dishwasher ' },
                { type: 'mention', attrs: { id: person, kind: 'user', label: READER.name } },
                { type: 'text', text: ' ' },
                { type: 'date', attrs: { value: '2020-01-02' } },
              ],
            },
          ],
        },
      ],
    },
  ],
});

async function addComment(page: Page, pageId: string, data: object) {
  const res = await page.request.post(`/api/v1/pages/${pageId}/comments`, { data });
  expect(res.status(), await res.text()).toBe(201);
}

async function picture(page: Page, name: string, mask: Locator[] = []) {
  await useFixedFont(page);
  // The settings sidebar of a space brings its current entry into view while entries still arrive;
  // centring it once more when everything is there gives the same place in every run (spec 083).
  // The entry is sticky, so this also moves the page itself, by an amount that follows the scroll
  // padding of the page. The pictures were made without that padding (FX18, item 8); it is set to 0
  // for this one call, so the page ends where the pictures expect it.
  // Centring a sticky entry is not repeatable: the entry stays where it sticks, so each call moves
  // the page further up (measured: 729, 374, 237, ...), and the place of a second picture of the
  // same screen followed the rounding of the first. A screen is centred once, when its list has
  // stopped changing, and a second picture of it keeps the page where the first left it.
  await page.evaluate(async () => {
    const current = '.settings-space [aria-current="page"]';
    if (!document.querySelector(current) || document.documentElement.dataset.centredAt === location.href)
      return;
    const list = document.querySelector('nav.settings-nav');
    // The lists and the page keep their height, and nothing is moving: a zoom or a fold that is still
    // easing would give the sticky entry another place from one run to the next.
    const shape = () =>
      `${list?.scrollHeight}/${document.documentElement.scrollHeight}/${document.getAnimations().length}`;
    let still = 0;
    let last = '';
    for (let frames = 0; still < 3 && frames < 120; frames++) {
      await new Promise((frame) => requestAnimationFrame(frame));
      const now = shape();
      still = now === last && document.getAnimations().length === 0 ? still + 1 : 0;
      last = now;
    }
    const root = document.documentElement;
    const padding = root.style.scrollPaddingBlockStart;
    root.style.scrollPaddingBlockStart = '0';
    document.querySelector(current)?.scrollIntoView({ block: 'center', behavior: 'instant' });
    root.style.scrollPaddingBlockStart = padding;
    root.dataset.centredAt = location.href;
  });
  // The header row of a page says when it was last published (PAG-142): the day of the run.
  await fixText(page.getByTestId('last-updated'), 'Published Nov 1, 2026');
  await page.evaluate(() => document.fonts.ready);
  // The favourite spaces of the personal sidebar belong to the reader alone; the strip of spaces,
  // which held every space and needed a mask, left the sidebar in spec 078.
  await expect(page).toHaveScreenshot(`${name}.png`, { mask });
}

// The day and hour of the run move the width of a login time, and with it the columns of people.
const LAST_LOGIN = '9 Nov 2026, 12:00';

/** Gives every match the same text, so a time cannot change the width of what holds it. */
async function fixText(where: Locator, text: string) {
  await where.evaluateAll((all, fixed) => {
    all.forEach((element) => {
      element.textContent = fixed;
    });
  }, text);
}

/**
 * The cards of the start screen say how long ago each page was touched, and that text, and so the
 * width of its mask, depends on how long the run took (spec 078, NAV-105).
 */
async function fixStartTimes(page: Page) {
  await fixText(page.locator('.touch-did time'), 'now');
}

async function newReaderPage(browser: Browser, colorScheme: 'light' | 'dark'): Promise<Page> {
  const context = await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme });
  const page = await context.newPage();
  await login(page, READER.email, PASSWORD);
  return page;
}

test.describe('the look of every kind of screen', () => {
  // One set-up for all pictures: a failure must not run it a second time.
  test.describe.configure({ mode: 'serial' });
  let pageId = '';
  let blocksPageId = '';
  let templateId = '';
  let readerId = '';
  let spaceId = '';

  test.beforeAll(async ({ browser }) => {
    const setup = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(setup, ADMIN.email, ADMIN.password);
    const created = await setup.request.post('/api/v1/spaces', {
      data: { key: 'HANDBOOK', name: 'Engineering Handbook', description: 'How we build and run things.' },
    });
    expect(created.status(), await created.text()).toBe(201);
    const space = (await created.json()) as { id: string; home_page_id: string };
    readerId = await createNamedUser(browser, READER.email, READER.name);
    spaceId = space.id;
    await grant(setup, space.id, { type: 'user', id: readerId }, [
      ...EDITOR,
      'comment.add',
      'comment.delete_own',
      'page.delete_any',
      'page.archive',
      'space.administer',
      'site.publish',
      'space.automation',
      'space.templates',
      'space.audit',
      'space.labels',
      'space.statuses',
      'space.approvals',
      'space.bundle',
      'space.look',
      'page.watchers',
      'page.move_out',
      'space.invite_guests',
      'analytics.view',
      'space.export',
    ]);

    const onboarding = await publishedPage(setup, space.id, 'Onboarding', 'x', space.home_page_id);
    await publishedPage(setup, space.id, 'Tools we use', 'x', onboarding);
    await publishedPage(setup, space.id, 'Decisions', 'x', space.home_page_id);
    pageId = await publishedPage(setup, space.id, 'Your first week', 'x', onboarding);
    const uploaded = await setup.request.post(
      `/api/v1/pages/${pageId}/attachments?filename=${encodeURIComponent(FILE_NAME)}`,
      { headers: { 'Content-Type': 'application/octet-stream' }, data: Buffer.from('%PDF-1.4 welcome') },
    );
    expect(uploaded.status(), await uploaded.text()).toBe(201);
    const file = (await uploaded.json()) as { id: string };
    const published = await setup.request.post(`/api/v1/pages/${pageId}/publish`, {
      data: {
        title: 'Your first week',
        document: documentWithEverything(file.id),
        base_version: 1,
        summary: 'Added the first day',
      },
    });
    expect(published.ok(), await published.text()).toBeTruthy();
    blocksPageId = await publishedPage(setup, space.id, 'Every block', 'x', onboarding);
    const blocks = await setup.request.post(`/api/v1/pages/${blocksPageId}/publish`, {
      data: { title: 'Every block', document: documentWithBlocks, base_version: 1 },
    });
    expect(blocks.ok(), await blocks.text()).toBeTruthy();
    await setup.context().close();
  });

  test('LoginView: the login card', async ({ page }) => {
    await page.goto('/login');
    await expect(page.getByRole('heading', { name: 'Log in' })).toBeVisible();
    await picture(page, 'login');
  });

  test('LoginView: only the identity provider shown, and the link to every way (spec 117)', async ({
    page,
  }) => {
    await page.route('**/api/v1/auth/providers', (route) =>
      route.fulfill({
        json: {
          password: false,
          passkey: false,
          provider_only: true,
          oidc: { name: 'Authentik', shown: true },
        },
      }),
    );
    await page.goto('/login');
    await expect(page.getByRole('link', { name: 'Other ways to log in' })).toBeVisible();
    await picture(page, 'login-provider-only');
    await checkAccessibility(page);
  });

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`SetupView: the first setup of a new install, ${colorScheme}`, async ({ browser }) => {
      // This instance has an administrator, so the server would say the setup is over. The
      // picture shows the form a new install shows; its rules are tested in Go (spec 038).
      const context = await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme });
      const page = await context.newPage();
      await page.route('**/api/v1/setup', (route) =>
        route.request().method() === 'GET'
          ? route.fulfill({ status: 200, contentType: 'application/json', body: '{"open":true}' })
          : route.fallback(),
      );
      await page.goto('/setup');
      await expect(page.getByRole('heading', { name: 'Set up Kenwerk' })).toBeVisible();
      await expect(page.getByLabel('Setup code')).toBeFocused();
      await checkAccessibility(page);
      await picture(page, `setup-${colorScheme}`);
      await context.close();
    });
  }

  test('SetupView: once set up, the screen says so', async ({ page }) => {
    await page.goto('/setup');
    await expect(page.getByRole('heading', { name: 'Already set up' })).toBeVisible();
    await expect(page.getByLabel('Setup code')).toHaveCount(0);
  });

  test('HomeView: the start screen', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await expect(page.getByRole('heading', { name: 'Your first week', level: 1 })).toBeVisible();
    await page.goto('/');
    await expect(page.getByRole('link', { name: 'Your first week' }).first()).toBeVisible();
    await fixStartTimes(page);
    await picture(page, 'start', [page.locator('time')]);
    await page.context().close();
  });

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`PageView: a page in the space, ${colorScheme}`, async ({ browser }) => {
      const page = await newReaderPage(browser, colorScheme);
      await page.goto(`/pages/${pageId}`);
      await expect(page.locator('.prose pre .hljs-keyword')).toBeVisible();
      await expect(page.getByRole('link', { name: 'Tools we use' })).toBeVisible();
      await picture(page, `page-${colorScheme}`);
      await page.context().close();
    });
  }

  test('the more-actions menu', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await page.getByRole('button', { name: 'More actions' }).click();
    await expect(page.getByRole('menuitem', { name: 'History' })).toBeVisible();
    await picture(page, 'page-menu');
    await page.context().close();
  });

  test('the Watch sub-menu of More', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await pageMenu(page, 'Watch');
    await expect(page.getByRole('menu', { name: 'Watch' })).toBeVisible();
    await picture(page, 'page-menu-watch');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('More and its sub-menu at 360 pixels, right to left', async ({ browser }) => {
    const context = await browser.newContext({
      baseURL: 'http://localhost:8080',
      viewport: { width: 360, height: 740 },
    });
    const page = await context.newPage();
    await login(page, READER.email, PASSWORD);
    await page.goto(`/pages/${pageId}`);
    await expect(page.getByRole('heading', { name: 'Your first week', level: 1 })).toBeVisible();
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await pageMenu(page, 'Watch');
    const sub = page.getByRole('menu', { name: 'Watch' });
    await expect(sub).toBeInViewport({ ratio: 1 });
    await picture(page, 'page-menu-phone-rtl');
    await context.close();
  });

  test('the attachments of a page', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await pageMenu(page, 'More details', 'Attachments');
    await expect(page.getByRole('dialog').getByRole('link', { name: FILE_NAME })).toBeVisible();
    await picture(page, 'attachments');
    await page.context().close();
  });

  test('a collapsed branch', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    const tree = page.getByRole('navigation', { name: 'Pages' });
    await tree.getByRole('button', { name: 'Onboarding', exact: true }).click();
    await expect(tree.getByRole('link', { name: 'Tools we use' })).toHaveCount(0);
    await picture(page, 'tree-collapsed');
    await page.context().close();
  });

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`EditView: the editor, ${colorScheme}`, async ({ browser }) => {
      const page = await newReaderPage(browser, colorScheme);
      await page.goto(`/pages/${pageId}/edit`);
      await expect(page.getByRole('toolbar', { name: 'Formatting' })).toBeVisible();
      await picture(page, `editor-${colorScheme}`);
      await page.context().close();
    });
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`every block a writer can add, ${colorScheme}`, async ({ browser }) => {
      const page = await newReaderPage(browser, colorScheme);
      await page.setViewportSize({ width: 1280, height: 1500 });
      await page.goto(`/pages/${blocksPageId}`);
      await expect(page.locator('.prose .decision')).toBeVisible();
      await expect(page.locator('.prose details details')).toHaveCount(1);
      await picture(page, `blocks-${colorScheme}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('the blocks on a narrow screen', async ({ browser }) => {
    const context = await browser.newContext({
      baseURL: 'http://localhost:8080',
      viewport: { ...NARROW_SCREEN, height: 1900 },
    });
    const page = await context.newPage();
    await login(page, READER.email, PASSWORD);
    await page.goto(`/pages/${blocksPageId}`);
    await expect(page.locator('.prose .decision')).toBeVisible();
    await picture(page, 'blocks-narrow');
    await context.close();
  });

  test('the editor with its handle and the slash menu', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    // What is typed here must not reach the draft: whether the autosave fires before the
    // context closes is timing, and the next picture of this page would show the slash.
    await page.route(`**/api/v1/pages/${pageId}/draft*`, (route) =>
      route.request().method() === 'PUT' ? route.fulfill({ status: 200, json: {} }) : route.fallback(),
    );
    await page.goto(`/pages/${pageId}/edit`);
    const body = page.locator('.prose.editing');
    await body.locator('h2').click();
    await editorSettled(page);
    await page.keyboard.press('End');
    await page.keyboard.press('Enter');
    await page.keyboard.type('/');
    await expect(page.getByRole('listbox', { name: 'Insert' })).toBeVisible();
    await body.locator('h2').hover();
    await expect(page.locator('.block-grip')).toBeVisible();
    await picture(page, 'editor-slash');
    await page.keyboard.press('Escape');
    await page.keyboard.press('Control+z');
    // Whether autosave kept the typed slash depended on the speed of the machine, and the
    // pictures after this one showed that draft or not. Leaving saves first; then the draft goes.
    await page.goto(`/pages/${pageId}`);
    const discarded = await page.request.delete(`/api/v1/pages/${pageId}/draft`);
    // No draft at all, when saving had nothing left to keep, is fine too.
    expect([200, 204, 404], await discarded.text()).toContain(discarded.status());
    await page.context().close();
  });

  test('the slash menu above a low line, and its last row', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    // Nothing typed here may reach the draft, as in the picture before.
    await page.route(`**/api/v1/pages/${pageId}/draft*`, (route) =>
      route.request().method() === 'PUT' ? route.fulfill({ status: 200, json: {} }) : route.fallback(),
    );
    await page.setViewportSize({ width: 1280, height: 640 });
    await page.goto(`/pages/${pageId}/edit`);
    const body = page.locator('.prose.editing');
    await body.locator('h2').click();
    await editorSettled(page);
    await page.keyboard.press('End');
    for (let line = 0; line < 8; line++) await page.keyboard.press('Enter');
    await page.keyboard.type('/');
    const menu = page.getByRole('listbox', { name: 'Insert' });
    await expect(menu).toBeVisible();
    const box = await menu.boundingBox();
    const cursor = await body.locator('.slash-typed').boundingBox();
    expect((box?.y ?? 0) + (box?.height ?? 0)).toBeLessThanOrEqual(cursor?.y ?? 0);
    // The new lines are saved (to nowhere) once; waiting for that keeps the strip the same in both pictures.
    await expect(page.getByText('Draft saved')).toBeVisible();
    await picture(page, 'editor-slash-above');
    await page.keyboard.press('ArrowUp');
    await expect(menu.getByRole('option', { name: 'Find more in the insert dialog' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    await picture(page, 'editor-slash-last-row');
    await page.keyboard.press('Escape');
    await page.goto(`/pages/${pageId}`);
    const discarded = await page.request.delete(`/api/v1/pages/${pageId}/draft`);
    expect([200, 204, 404], await discarded.text()).toContain(discarded.status());
    await page.context().close();
  });

  /** The editor with the insert dialog open from the row of tools. */
  async function insertDialog(page: Page) {
    await page.goto(`/pages/${pageId}/edit`);
    await page.locator('.prose.editing h2').click();
    await editorSettled(page);
    await page
      .getByRole('toolbar', { name: 'Formatting' })
      .getByRole('button', { name: 'Insert', exact: true })
      .click();
    const dialog = page.getByRole('dialog', { name: 'Insert' });
    await expect(dialog.getByRole('combobox', { name: 'What do you want to add?' })).toBeFocused();
    return dialog;
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`the insert dialog, ${colorScheme}`, async ({ browser }) => {
      const page = await newReaderPage(browser, colorScheme);
      const dialog = await insertDialog(page);
      if (colorScheme === 'light') {
        // The grid with keyboard focus shows the tooltip with its preview (EDT-181, D22).
        await page.keyboard.press('Tab');
        await page.keyboard.press('Tab');
        await expect(dialog.getByRole('grid')).toBeFocused();
        // Collapsible section, which has a drawing.
        await page.keyboard.press('ArrowDown');
        await page.keyboard.press('ArrowDown');
        await page.keyboard.press('ArrowRight');
        await expect(dialog.getByRole('tooltip').locator('.insert-preview')).toBeVisible();
      }
      await picture(page, colorScheme === 'light' ? 'insert-dialog' : 'insert-dialog-dark');
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('the insert dialog on a phone', async ({ browser }) => {
    const context = await browser.newContext({
      baseURL: 'http://localhost:8080',
      viewport: { width: 360, height: 760 },
    });
    const page = await context.newPage();
    await login(page, READER.email, PASSWORD);
    // The row folds Insert away on a phone; the slash menu's last row opens the same dialog.
    await page.route(`**/api/v1/pages/${pageId}/draft*`, (route) =>
      route.request().method() === 'PUT' ? route.fulfill({ status: 200, json: {} }) : route.fallback(),
    );
    await page.goto(`/pages/${pageId}/edit`);
    await page.locator('.prose.editing h2').click();
    await editorSettled(page);
    await page.keyboard.press('End');
    await page.keyboard.press('Enter');
    // The menu opens where the pointer rests after the click, which would mark the row under it.
    await page.mouse.move(0, 0);
    await page.keyboard.type('/');
    const more = page.getByRole('listbox', { name: 'Insert' }).getByRole('option', {
      name: 'Find more in the insert dialog',
    });
    await expect(more).toBeVisible();
    await page.keyboard.press('ArrowUp');
    await expect(more).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Enter');
    await expect(
      page
        .getByRole('dialog', { name: 'Insert' })
        .getByRole('combobox', { name: 'What do you want to add?' }),
    ).toBeFocused();
    await picture(page, 'insert-dialog-narrow');
    await page.keyboard.press('Escape');
    await page.goto(`/pages/${pageId}`);
    const discarded = await page.request.delete(`/api/v1/pages/${pageId}/draft`);
    expect([200, 204, 404], await discarded.text()).toContain(discarded.status());
    await context.close();
  });

  test('the insert dialog, right to left', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const dialog = await insertDialog(page);
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await dialog.getByRole('tab', { name: 'Media' }).click();
    await picture(page, 'insert-dialog-rtl');
    await page.context().close();
  });

  test('the insert dialog when nothing fits the search', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const dialog = await insertDialog(page);
    await dialog.getByRole('combobox', { name: 'What do you want to add?' }).fill('zebra crossing');
    await expect(dialog.getByRole('status')).toHaveText('Nothing to insert matches “zebra crossing”.');
    await picture(page, 'insert-dialog-search-empty');
    await page.context().close();
  });

  /** The blocks page in the editor with the cursor in the table, tall enough that it needs no scroll. */
  async function inTheTable(browser: Browser, theme: 'light' | 'dark') {
    const page = await newReaderPage(browser, theme);
    // Scrolled, a field ends under the sticky bar, and axe then counts only buttons as cover:
    // whether it passes depends on the gaps between them.
    await page.setViewportSize({ width: 1280, height: 1900 });
    await page.goto(`/pages/${blocksPageId}/edit`);
    await page.locator('.prose.editing td').first().click();
    await editorSettled(page);
    return page;
  }

  const tableBar = (page: Page) => page.getByRole('toolbar', { name: 'Table', exact: true });

  test('the cell button and its menu', async ({ browser }) => {
    const page = await inTheTable(browser, 'light');
    await page.getByRole('button', { name: /^Cell options/ }).click();
    await expect(page.getByRole('menu', { name: /^Cell options/ })).toBeVisible();
    await picture(page, 'table-cell-menu');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('the colours of a cell, as a sub-menu', async ({ browser }) => {
    const page = await inTheTable(browser, 'light');
    await page.getByRole('button', { name: /^Cell options/ }).click();
    await page.getByRole('menuitem', { name: /^Cell colour/ }).click();
    await expect(page.getByRole('menu', { name: 'Cell colour' })).toBeVisible();
    await picture(page, 'table-cell-menu-colour');
    await page.context().close();
  });

  test('the bar under a table', async ({ browser }) => {
    for (const theme of ['light', 'dark'] as const) {
      const page = await inTheTable(browser, theme);
      await expect(tableBar(page)).toBeVisible();
      await picture(page, theme === 'light' ? 'table-bar' : 'table-bar-dark');
      if (theme === 'light') await checkAccessibility(page);
      await page.context().close();
    }
  });

  test('the settings of a table stay open while they change', async ({ browser }) => {
    const page = await inTheTable(browser, 'light');
    await tableBar(page).getByRole('button', { name: 'Table settings' }).click();
    await page.getByRole('menuitemcheckbox', { name: 'Number the rows' }).click();
    await expect(page.getByRole('menu', { name: 'Table settings' })).toBeVisible();
    await picture(page, 'table-settings');
    await checkAccessibility(page);
    // The pictures of the blocks page that follow show it as published, so the draft goes.
    await page.keyboard.press('Escape');
    await page.goto(`/pages/${blocksPageId}`);
    const discarded = await page.request.delete(`/api/v1/pages/${blocksPageId}/draft`);
    expect([200, 204, 404], await discarded.text()).toContain(discarded.status());
    await page.context().close();
  });

  test('More of the table bar', async ({ browser }) => {
    const page = await inTheTable(browser, 'light');
    await page.keyboard.press('Control+Shift+.');
    await expect(page.getByRole('menu', { name: 'More table options' })).toBeVisible();
    await picture(page, 'table-more');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('the title area in the editor', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}/edit`);
    await page.locator('.page-head').hover();
    await expect(page.getByRole('button', { name: 'Add emoji' })).toBeVisible();
    await picture(page, 'editor-title');
    await page.context().close();
  });

  test('the row of tools folded into More on a smaller window', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.setViewportSize({ width: 800, height: 720 });
    await page.goto(`/pages/${pageId}/edit`);
    const toolbar = page.getByRole('toolbar', { name: 'Formatting' });
    await toolbar.getByRole('button', { name: 'More tools' }).click();
    await expect(toolbar.getByRole('button', { name: 'Find', exact: true })).toBeVisible();
    await picture(page, 'editor-row-narrow');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('History beside the draft', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}/edit`);
    await page.getByRole('toolbar', { name: 'Formatting' }).getByRole('button', { name: 'History' }).click();
    const panel = page.getByRole('complementary', { name: 'History' });
    await expect(panel.getByRole('button', { name: /^Version 1/ })).toBeVisible();
    await picture(page, 'editor-history', [panel.locator('.history-entry .muted')]);
    await checkAccessibility(page);
    await page.context().close();
  });

  test('the help of the editor, opened from its corner button', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}/edit`);
    await page.getByRole('button', { name: 'Help with writing' }).click();
    const overview = page.getByRole('dialog', { name: 'Keyboard shortcuts' });
    await expect(overview.getByRole('heading', { name: 'As you type' })).toBeVisible();
    await picture(page, 'editor-help');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('a stretched table and a large screen', async ({ browser }) => {
    const context = await browser.newContext({
      baseURL: 'http://localhost:8080',
      viewport: { width: 1920, height: 900 },
    });
    const page = await context.newPage();
    await login(page, READER.email, PASSWORD);
    const spaceId = (
      (await (await page.request.get(`/api/v1/pages/${pageId}`)).json()) as { space_id: string }
    ).space_id;
    const made = await page.request.post('/api/v1/pages', {
      data: { space_id: spaceId, title: 'Wide table' },
    });
    const id = ((await made.json()) as { id: string }).id;
    const row = (cells: string[], type: string) => ({
      type: 'tableRow',
      content: cells.map((text) => ({ type, content: [words(text)] })),
    });
    const done = await page.request.post(`/api/v1/pages/${id}/publish`, {
      data: {
        title: 'Wide table',
        base_version: 0,
        document: {
          type: 'doc',
          content: [
            words('The text keeps a comfortable width, and the table below reaches past it.'),
            {
              type: 'table',
              attrs: { stretch: 100 },
              content: [
                row(['Team', 'Monday', 'Tuesday', 'Wednesday'], 'tableHeader'),
                row(['Docs', 'Review', 'Write', 'Publish'], 'tableCell'),
              ],
            },
          ],
        },
      },
    });
    expect(done.ok(), await done.text()).toBeTruthy();
    await page.goto(`/pages/${id}`);
    await expect(page.locator('.prose table')).toBeVisible();
    await picture(page, 'table-stretched');
    await context.close();
  });

  test('a confirmation', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await pageMenu(page, 'Archive or delete', 'Delete');
    await expect(page.getByRole('dialog', { name: 'Delete' })).toBeVisible();
    await picture(page, 'confirm');
    await page.context().close();
  });

  test('FilesView: every file of a space', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK/files');
    await expect(page.getByRole('heading', { name: 'Files', exact: true })).toBeVisible();
    // The Changed column shows the day the file was added, so the picture would change each day.
    await fixText(page.locator('td').filter({ hasText: /^[A-Z][a-z]{2} \d{1,2}, \d{4}$/ }), 'Nov 8, 2026');
    await picture(page, 'files');
    await page.context().close();
  });

  test('SpaceSettingsView: space settings', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK/settings');
    await expect(page.getByRole('heading', { name: 'Details', level: 1 })).toBeVisible();
    await picture(page, 'space-settings');
    await page.context().close();
  });

  test('SitesView: a public site of a space', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const { api, close } = await adminRequest(browser);
    const on = await api.put('/api/v1/admin/export-policy', {
      data: {
        rules: [],
        limits: {
          max_export_mib: 100,
          max_import_mib: 100,
          public_sites_enabled: true,
          public_links_enabled: true,
        },
      },
    });
    expect(on.status()).toBe(204);
    await close();
    const made = await page.request.post(`/api/v1/spaces/${spaceId}/sites`, {
      data: { name: 'Handbook online' },
    });
    expect(made.status(), await made.text()).toBe(201);
    await page.goto('/spaces/HANDBOOK/sites');
    await expect(page.getByRole('heading', { name: 'Handbook online' })).toBeVisible();
    await picture(page, 'sites');
    await page.context().close();
  });

  test('AdminView: the admin console', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/admin/settings');
    await expect(page.getByRole('heading', { name: 'General', level: 1 })).toBeVisible();
    await picture(page, 'admin-settings');
  });

  /** The answer of the mail server route while the environment sets the server (spec 098). */
  const lockedServer = {
    host: 'smtp.example.com',
    port: 587,
    tls: 'starttls',
    username: 'wiki',
    password_set: true,
    from_address: 'wiki@example.com',
    from_name: 'The wiki',
    reply_to: '',
    source: 'environment',
    locked: { setting: 'KENWERK_SMTP_HOST', source: 'environment' },
    updated_at: null,
  };

  test('MailServerPart: the mail server, open, locked and after a failed test', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/admin/mail');
    await expect(page.getByRole('heading', { name: 'Mail server', level: 2 })).toBeVisible();
    await picture(page, 'admin-mail-server');

    await page.route('**/api/v1/admin/mail/server', (route) => route.fulfill({ json: lockedServer }));
    await page.route('**/api/v1/admin/mail/test', (route) =>
      route.fulfill({
        json: {
          delivered: false,
          to: ADMIN.email,
          step: 'login',
          error: '535 5.7.8 Authentication credentials invalid',
        },
      }),
    );
    await page.reload();
    await expect(page.getByText('The mail server is set by KENWERK_SMTP_HOST (environment).')).toBeVisible();
    await picture(page, 'admin-mail-locked');
    await page.getByRole('button', { name: 'Send a test mail' }).click();
    await expect(page.getByText('535 5.7.8 Authentication credentials invalid')).toBeVisible();
    await picture(page, 'admin-mail-test-failed');
  });

  /** The answer of the connections route while the environment sets the PDF helper (spec 101). */
  const lockedHelpers = {
    identity_provider: {
      issuer: '',
      client_id: '',
      client_secret_set: false,
      display_name: '',
      auto_create: false,
      allow_unverified_email: false,
      groups_claim: '',
      source: 'none',
      locked: null,
    },
    pdf: {
      url: 'http://pdf:3000',
      password_set: true,
      source: 'environment',
      locked: { setting: 'KENWERK_PDF_URL', source: 'environment' },
    },
    office: { url: '', source: 'none', locked: null },
    drawing: { url: 'https://draw.example.com', problem: '', source: 'database', locked: null },
    metrics: { token_set: true, source: 'database', locked: null },
    updated_at: null,
  };

  test('ConnectionParts: the identity provider, the helper services, and a helper the environment sets', async ({
    browser,
  }) => {
    // The first administrator is a system administrator, who sees the parts open, with their Save
    // and Reset changes; a user of its own would show in the pictures of the people lists.
    const page = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/admin/login');
    const provider = page.getByRole('heading', { name: 'Identity provider', level: 2 });
    await provider.scrollIntoViewIfNeeded();
    await expect(page.getByText('No client secret is set.')).toBeVisible();
    await picture(page, 'admin-login-provider');
    // The ways in (spec 117), with a provider so its switch and button show, and the password hidden.
    await page.route('**/api/v1/auth/providers', (route) =>
      route.fulfill({
        json: {
          password: true,
          passkey: true,
          provider_only: false,
          oidc: { name: 'Authentik', shown: true },
        },
      }),
    );
    await page.route('**/api/v1/admin/settings/login', (route) =>
      route.request().method() === 'GET'
        ? route.fulfill({
            json: { provider_only: false, show_password: false, show_passkeys: true, show_provider: true },
          })
        : route.fallback(),
    );
    await page.reload();
    await expect(page.getByText('Only Authentik lets its people in')).toBeVisible();
    // The choices and their picture are what is new; the switch above them is a plain checkbox.
    await page.getByRole('heading', { name: 'The login page shows', level: 3 }).scrollIntoViewIfNeeded();
    await picture(page, 'admin-login-ways');
    // Scrolled down, the sticky header covers part of a field above, which axe counts as a small
    // target; the page is checked from its top, as a person arrives at it.
    await page.evaluate(() => window.scrollTo(0, 0));
    await checkAccessibility(page);
    await page.unroute('**/api/v1/auth/providers');
    await page.unroute('**/api/v1/admin/settings/login');
    await page.goto('/admin/settings');
    await page.getByRole('heading', { name: 'PDF helper', level: 2 }).scrollIntoViewIfNeeded();
    await expect(page.getByText('No token is set.')).toBeVisible();
    await picture(page, 'admin-general-helpers');
    await page.route('**/api/v1/admin/connections', (route) => route.fulfill({ json: lockedHelpers }));
    await page.reload();
    await page.getByRole('heading', { name: 'PDF helper', level: 2 }).scrollIntoViewIfNeeded();
    await expect(page.getByText('This is set by KENWERK_PDF_URL (environment).')).toBeVisible();
    await picture(page, 'admin-connections-locked');
    await page.context().close();
  });

  test('HistoryView: version history', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}/history`);
    await expect(page.getByText('Added the first day')).toBeVisible();
    // The width of a time moves the table, so it must not change between runs.
    await page.locator('td .muted').evaluateAll((times) => {
      times.forEach((time) => {
        time.textContent = '05/11/2026, 12:00:00';
      });
    });
    await picture(page, 'history', [page.locator('td .muted')]);
    await page.context().close();
  });

  test('CompareView: two versions side by side', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}/compare?from=1&to=2`);
    await expect(page.getByRole('heading', { name: 'Compare versions' })).toBeVisible();
    await expect(page.locator('.diff-block').first()).toBeVisible();
    await picture(page, 'compare');
    await page.context().close();
  });

  test('a version with its changes', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}/history`);
    await page.getByRole('main').getByRole('button', { name: 'View', exact: true }).first().click();
    await expect(page.getByRole('dialog').locator('.diff-block').first()).toBeVisible();
    await picture(page, 'version-changes', [page.getByRole('dialog').getByRole('status')]);
    await page.context().close();
  });

  test('a picker with people', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await openRestrictions(page);
    await page.getByRole('dialog').getByRole('combobox', { name: 'Check a person' }).click();
    await expect(page.getByRole('dialog').getByRole('listbox').getByRole('option').first()).toBeVisible();
    await picture(page, 'picker');
    await page.context().close();
  });

  test('SearchView: search results', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/search?q=buddy');
    await expect(page.locator('mark')).toHaveText('buddy');
    await picture(page, 'search');
    await page.context().close();
  });

  test('ProfileView: your account', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/me');
    await expect(page.getByRole('heading', { name: 'About you' })).toBeVisible();
    await picture(page, 'profile');
    await page.context().close();
  });

  test('SecurityView: how you sign in', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/me/security');
    await expect(page.getByRole('button', { name: 'Change password' })).toBeVisible();
    await picture(page, 'security');
    await page.context().close();
  });

  test('TokensView: personal tokens', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/me/tokens');
    await expect(page.getByRole('button', { name: 'Create token' })).toBeEnabled();
    await picture(page, 'tokens');
    // A token limited to chosen spaces, before one is chosen (spec 096), in the dialog (spec 102).
    await page.getByRole('button', { name: 'Create token' }).click();
    await page.getByLabel('Only chosen spaces').check();
    await expect(page.getByText('Choose at least one space.')).toBeVisible();
    await picture(page, 'tokens-chosen-spaces', [page.getByLabel('Expires')]);
    await page.context().close();
  });

  test('PersonalDataView: your data', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/me/data');
    await expect(page.getByRole('heading', { name: 'Download my data' })).toBeVisible();
    await picture(page, 'personal-data');
    await page.context().close();
  });

  // Your account in its own frame (spec 084).
  test('AccountView: the bar in dark, and at 360 pixels with the tabs scrolled', async ({ browser }) => {
    const page = await newReaderPage(browser, 'dark');
    await page.goto('/me');
    await expect(page.getByRole('heading', { name: 'About you' })).toBeVisible();
    await picture(page, 'account-bar');
    await page.context().close();
    const narrow = await newReaderPage(browser, 'light');
    await narrow.setViewportSize({ width: 360, height: 800 });
    await narrow.goto('/me/notifications');
    await expect(narrow.getByRole('heading', { name: 'Quiet hours' })).toBeVisible();
    await picture(narrow, 'account-bar-narrow');
    await narrow.context().close();
  });

  test('AccountView: a profile row being edited, and who sees a field', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/me');
    await page.getByRole('button', { name: /^Job title/ }).click();
    await page.getByRole('textbox', { name: 'Job title' }).fill('Technical writer');
    await picture(page, 'account-profile-editing');
    await page.getByRole('textbox', { name: 'Job title' }).press('Escape');
    await page.getByRole('button', { name: 'Who sees Location: Everyone who may see me' }).click();
    await expect(page.getByRole('menuitemradio', { name: 'Only me' })).toBeVisible();
    await picture(page, 'account-visibility');
    await page.context().close();
  });

  test('AccountView: the fields an identity provider fills', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.route('**/api/v1/people/*', async (route) => {
      const res = await route.fetch();
      const profile = (await res.json()) as Record<string, unknown>;
      await route.fulfill({
        response: res,
        json: {
          ...profile,
          job_title: 'Engineer',
          department: 'Platform',
          locked_fields: ['job_title', 'department'],
        },
      });
    });
    await page.goto('/me');
    await expect(page.getByText('Your identity provider fills in some of these fields.')).toBeVisible();
    await picture(page, 'account-profile-locked');
    await page.context().close();
  });

  test('EmailView: the address of a local account while mail is not set up', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/me/email');
    await expect(page.getByText('You sign in with a password only.')).toBeVisible();
    await expect(
      page.getByText('Mail is not set up, so an administrator changes your address.'),
    ).toBeVisible();
    await picture(page, 'account-email');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('EmailView: changing the address, a change that waits, its link and a proposal', async ({
    browser,
  }) => {
    const page = await newReaderPage(browser, 'light');
    // The test server has no mail, so mail is set up only in what the screen is told (spec 108).
    await page.route('**/api/v1/appearance', async (route) => {
      const real = await route.fetch();
      await route.fulfill({ response: real, json: { ...(await real.json()), mail_ready: true } });
    });
    await page.goto('/me/email');
    await expect(page.getByRole('button', { name: 'Send a confirmation link' })).toBeVisible();
    await picture(page, 'account-email-change');
    await checkAccessibility(page);
    const waiting = { email: 'reader.new@example.com', expires_at: '2030-01-02T10:00:00Z' };
    await page.route('**/api/v1/me/email', (route) =>
      route.fulfill({ json: { email: READER.email, pending: waiting, proposal: null } }),
    );
    await page.reload();
    await expect(page.getByRole('button', { name: 'Cancel the change' })).toBeVisible();
    await picture(page, 'account-email-waiting');
    await checkAccessibility(page);
    await page.goto('/me/email?token=from-the-mail');
    await expect(page.getByRole('button', { name: 'Confirm this address' })).toBeVisible();
    await picture(page, 'account-email-confirm');
    await checkAccessibility(page);
    await page.unroute('**/api/v1/appearance');
    await page.unroute('**/api/v1/me/email');
    await page.route('**/api/v1/me/email', (route) =>
      route.fulfill({ json: { email: READER.email, pending: null, proposal: waiting } }),
    );
    await page.goto('/me/email');
    await expect(page.getByRole('button', { name: 'Accept the new address' })).toBeVisible();
    await picture(page, 'account-email-proposal');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('EmailView: the address of an account of the provider', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.route('**/api/v1/me/security', (route) =>
      route.fulfill({ json: { has_password: false, totp_enabled: false, passkeys: 0, source: 'oidc' } }),
    );
    await page.goto('/me/email');
    await expect(page.getByText('You sign in through your identity provider.')).toBeVisible();
    await picture(page, 'account-email-provider');
    await page.goto('/me/security');
    await expect(page.getByText('Your identity provider handles your password')).toBeVisible();
    await picture(page, 'account-security-provider');
    await page.context().close();
  });

  test('SecurityView: an account the rule of the identity provider closes (spec 117)', async ({
    browser,
  }) => {
    const page = await newReaderPage(browser, 'light');
    await page.route('**/api/v1/me/security', (route) =>
      route.fulfill({
        json: { has_password: true, totp_enabled: false, passkeys: 1, source: 'oidc', provider_only: true },
      }),
    );
    // The reader is a local account; one of the provider is never told its sign-in is weak.
    await page.route('**/api/v1/me', async (route) => {
      const response = await route.fetch();
      const me = (await response.json()) as Record<string, unknown>;
      await route.fulfill({ response, json: { ...me, sign_in: { weak: false, prompt: false } } });
    });
    await page.goto('/me/security');
    await expect(page.getByText('so your passkeys rest')).toBeVisible();
    await picture(page, 'account-security-provider-only');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('AccountView: while a second factor is required, Security alone and no tabs', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.route('**/api/v1/me', async (route) => {
      const res = await route.fetch();
      const me = (await res.json()) as Record<string, unknown>;
      await route.fulfill({ response: res, json: { ...me, needs_second_factor: true } });
    });
    await page.goto('/me/preferences');
    await expect(page.getByText('Add a second factor')).toBeVisible();
    await picture(page, 'account-second-factor');
    await page.context().close();
  });

  test('SessionsView: two sessions, the recent logins, and ending the others', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    // Earlier pictures left sessions of their own; the picture shows this one and one more.
    const ended = await page.request.post('/api/v1/me/sessions/end-others');
    expect(ended.ok(), await ended.text()).toBeTruthy();
    const other = await newReaderPage(browser, 'light');
    await page.goto('/me/sessions');
    await expect(page.getByRole('button', { name: 'End session' })).toHaveCount(1);
    // The recent logins come in a request of their own, and the mask takes the size of their table,
    // which is a header only until they are there: a slow answer drew a picture with a short mask.
    const logins = page.getByRole('table').last();
    await expect(logins.locator('tbody tr').first()).toBeVisible();
    // When the other session was last active depends on how long the run took, and its words set
    // the width of the column, so the words are fixed rather than masked.
    await fixText(page.getByRole('table').first().locator('tbody td:nth-child(4)'), 'Now');
    const times = [logins];
    await picture(page, 'account-sessions', times);
    await page.getByRole('button', { name: 'End all other sessions' }).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await picture(page, 'account-sessions-end-all', times);
    await page.getByRole('dialog').getByRole('button', { name: 'End all other sessions' }).click();
    await expect(page.getByRole('button', { name: 'End session' })).toHaveCount(0);
    await other.context().close();
    await page.context().close();
  });

  // An app of an assistant connects through the consent screen (spec 096, MC4b), and the
  // connection is listed under Your account, Connected apps.
  test('ConsentView: the consent screen of an app, and ConnectedAppsView: its connection', async ({
    browser,
  }) => {
    const admin = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(admin, ADMIN.email, ADMIN.password);
    const confirmed = await admin.request.post('/api/v1/auth/reauth', { data: { password: ADMIN.password } });
    expect(confirmed.ok(), await confirmed.text()).toBeTruthy();
    const redirect = 'http://127.0.0.1:33418/callback';
    const added = await admin.request.post('/api/v1/admin/assistants/clients', {
      data: { name: 'Desk assistant', redirect_uris: [redirect] },
    });
    expect(added.status(), await added.text()).toBe(201);
    const app = (await added.json()) as { client_id: string };
    await admin.context().close();
    const page = await newReaderPage(browser, 'light');
    const query = new URLSearchParams({
      response_type: 'code',
      client_id: app.client_id,
      redirect_uri: redirect,
      code_challenge: 'E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM',
      code_challenge_method: 'S256',
      state: 'state-of-the-design-picture',
      resource: 'http://localhost:8080/mcp',
      scope: 'content:read content:write',
    });
    await page.goto(`/oauth/authorize?${query.toString()}`);
    await expect(page.getByRole('heading', { name: 'Connect Desk assistant?' })).toBeVisible();
    await picture(page, 'consent');
    await checkAccessibility(page);
    // Connect leaves for the app's own address, where no app listens in the test.
    await page.route(`${redirect}**`, (route) => route.fulfill({ body: 'The app got its code.' }));
    await page.getByRole('button', { name: 'Connect' }).click();
    await expect(page.getByText('The app got its code.')).toBeVisible();
    await page.goto('/me/apps');
    await expect(page.getByRole('button', { name: 'End' })).toHaveCount(1);
    // The end date follows the day of the run, and sets the width of its column.
    await fixText(page.locator('tbody td:nth-child(4)'), 'Dec 28, 2026');
    await picture(page, 'connected-apps');
    await checkAccessibility(page);
    await page.getByRole('button', { name: 'End' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'End' }).click();
    await expect(page.getByText('You have not connected any app.')).toBeVisible();
    await page.context().close();
  });

  // A request of an assistant waits for its person on the approval page (spec 096, MC5): one
  // request, a batch of the same app, one that is someone else's, and the list of what waits.
  test('PendingView: the approval page, and PendingListView: what waits', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const ask = async (secret: string, method: string, path: string, data?: unknown) => {
      // A context without the person's session: the request comes from the assistant's token.
      const assistant = await browser.newContext({ baseURL: 'http://localhost:8080' });
      const asked = await assistant.request.fetch(path, {
        method,
        data,
        headers: {
          Authorization: `Bearer ${secret}`,
          'X-Kenwerk-Reason': 'Anna asked to share the handbook.',
        },
      });
      expect(asked.status(), await asked.text()).toBe(403);
      const answer = (await asked.json()) as { error: { pending_action: { id: string } } };
      await assistant.close();
      return answer.error.pending_action.id;
    };
    const tokenOf = async (name: string) => {
      const made = await page.request.post('/api/v1/me/tokens', {
        data: { name, scopes: ['content:read', 'content:share'], assistant: true },
      });
      expect(made.status(), await made.text()).toBe(201);
      return ((await made.json()) as { secret: string }).secret;
    };
    const fixFacts = async () => {
      // The ids in the address and the times change with every run.
      await fixText(
        page.locator('.facts dd code'),
        'PUT /api/v1/pages/0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b/public-link',
      );
      await fixText(page.locator('.facts time').nth(0), '1 minute ago');
      await fixText(page.locator('.facts time').nth(1), 'in 9 minutes');
    };
    const one = await ask(await tokenOf('Desk assistant'), 'PUT', `/api/v1/pages/${pageId}/public-link`);
    await page.goto(`/pending/${one}`);
    await expect(page.getByRole('heading', { name: 'Desk assistant asks for your approval' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Approve' })).toBeVisible();
    await fixFacts();
    // A tall window, so the decision under the facts shows too.
    await page.setViewportSize({ width: 1280, height: 1400 });
    await picture(page, 'pending');
    await checkAccessibility(page);

    const batch = await tokenOf('Team assistant');
    const first = await ask(batch, 'PUT', `/api/v1/pages/${pageId}/public-link`);
    await ask(batch, 'DELETE', `/api/v1/pages/${pageId}/public-link`);
    await ask(batch, 'PUT', `/api/v1/pages/${pageId}/restrictions`, { kind: 'edit', subjects: [] });
    await page.goto(`/pending/${first}`);
    await expect(page.getByRole('button', { name: 'Approve 3' })).toBeVisible();
    await fixFacts();
    await fixText(
      page.locator('fieldset code').nth(0),
      'DELETE /api/v1/pages/0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b/public-link',
    );
    await fixText(
      page.locator('fieldset code').nth(1),
      'PUT /api/v1/pages/0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b/restrictions',
    );
    await picture(page, 'pending-batch');
    await page.setViewportSize({ width: 1280, height: 720 });
    await checkAccessibility(page);

    await page.goto('/pending');
    await expect(
      page.getByRole('link', { name: 'Make a page readable by everyone with the link' }),
    ).toHaveCount(2);
    await fixText(page.locator('time'), '1 minute ago');
    await picture(page, 'pending-list');
    await checkAccessibility(page);

    const admin = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(admin, ADMIN.email, ADMIN.password);
    await admin.goto(`/pending/${one}`);
    await expect(admin.getByRole('heading', { name: 'This request is not yours' })).toBeVisible();
    await picture(admin, 'pending-not-yours');
    await checkAccessibility(admin);
    await admin.context().close();

    await page.goto(`/pending/${one}`);
    await page.getByRole('button', { name: 'Refuse' }).click();
    await expect(page.getByText('Refused. Nothing was done')).toBeVisible();
    await page.context().close();
  });
  test('PeopleView: the directory', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/people');
    await expect(page.getByRole('link', { name: READER.name })).toBeVisible();
    await picture(page, 'people');
    await page.context().close();
  });

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`PersonView: a profile, ${colorScheme}`, async ({ browser }) => {
      const page = await newReaderPage(browser, colorScheme);
      const me = (await (await page.request.get('/api/v1/me')).json()) as { user: { id: string } };
      await page.request.put('/api/v1/me/profile', {
        data: {
          job_title: 'Site reliability engineer',
          department: 'Platform',
          location: 'Utrecht',
          about: 'Keeps the lights on, and writes things down.',
          visibility: {},
        },
      });
      await page.goto(`/people/${me.user.id}`);
      await expect(page.getByRole('heading', { name: READER.name, level: 1 })).toBeVisible();
      await picture(page, `person-${colorScheme}`);
      await page.context().close();
    });
  }

  test('GroupView: the screen of a group owner', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const me = (await (await page.request.get('/api/v1/me')).json()) as { user: { id: string } };
    const admin = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(admin, ADMIN.email, ADMIN.password);
    const made = await admin.request.post('/api/v1/admin/groups', { data: { name: 'Platform team' } });
    expect(made.status(), await made.text()).toBe(201);
    const group = (await made.json()) as { id: string };
    await admin.request.put(`/api/v1/admin/groups/${group.id}/owners`, { data: { owners: [me.user.id] } });
    await admin.context().close();
    await page.goto(`/groups/${group.id}`);
    await expect(page.getByRole('heading', { name: 'Platform team' })).toBeVisible();
    await picture(page, 'group-owner');
    await page.context().close();
  });

  test('SpaceAccessView: permissions, who can open the space and how', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK/access');
    await expect(page.getByRole('heading', { name: 'Permissions', level: 1 })).toBeVisible();
    await expect(page.getByRole('link', { name: /CSV/ })).toBeVisible();
    await expect(page.getByRole('table')).toBeVisible();
    await picture(page, 'space-permissions');
    await page.context().close();
  });

  test('SpacePeopleView: people in a space', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK/people');
    await expect(page.getByRole('heading', { name: 'People', level: 1 })).toBeVisible();
    await expect(page.getByRole('tab', { name: 'Everyone' })).toBeVisible();
    await expect(page.locator('.member-row').first()).toBeVisible();
    await picture(page, 'space-people');
    await page.context().close();
  });

  test('SpaceAuditView: the audit of a space', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK/audit');
    await expect(page.getByRole('heading', { name: 'Audit of the space' })).toBeVisible();
    await expect(page.getByRole('table')).toBeVisible();
    await picture(page, 'space-audit', [page.locator('table')]);
    await page.context().close();
  });

  test('ForgotView: a link for a new password', async ({ page }) => {
    await page.goto('/forgot');
    await expect(page.getByRole('heading', { name: 'Forgot your password' })).toBeVisible();
    await picture(page, 'forgot');
  });

  test('ResetView: a new password', async ({ page }) => {
    await page.goto('/reset?token=x');
    await expect(page.getByRole('heading', { name: 'Choose a new password' })).toBeVisible();
    await picture(page, 'reset');
  });

  test('InvitationView: accepting an invitation', async ({ browser, page }) => {
    const admin = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(admin, ADMIN.email, ADMIN.password);
    const made = await admin.request.post('/api/v1/admin/invitations', {
      data: { email: 'new.colleague@example.com', type: 'member', groups: [] },
    });
    expect(made.status(), await made.text()).toBe(201);
    const { link } = (await made.json()) as { link: string };
    await admin.context().close();
    await page.goto(link.replace(/^https?:\/\/[^/]+/, ''));
    await expect(page.getByText('new.colleague@example.com')).toBeVisible();
    await picture(page, 'invitation');
  });

  test('SignupView: signing up', async ({ page }) => {
    await page.goto('/signup');
    await expect(page.getByRole('heading', { name: 'Sign up' })).toBeVisible();
    await picture(page, 'signup');
  });

  test('the console summary, and what asks for attention', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/admin/summary');
    await expect(page.getByText('You have no passkey')).toBeVisible();
    await expect(page.getByText('No identity provider is set up')).toBeVisible();
    await picture(page, 'admin-summary', [page.locator('.tiles')]);
  });

  test('ImportSpaceTab: a space backup from Confluence, and the bundles', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/admin/import-space');
    await expect(page.getByRole('heading', { name: 'From Confluence' })).toBeVisible();
    const fingerprint = page.getByText(/The fingerprint of this instance: \S/);
    await expect(fingerprint).toBeVisible();
    await picture(page, 'admin-import-space', [fingerprint]);
  });

  test('ImportSpaceTab: a space read from a Confluence Cloud site, once connected', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const connection = '11111111-1111-4111-8111-111111111111';
    // The test installation calls no other host, so the answers about the invented site are routed.
    await page.route('**/api/v1/admin/confluence-connections', (route) =>
      route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          id: connection,
          account: 'Invented Reader',
          host: 'invented.example',
          scopes: [],
        }),
      }),
    );
    await page.route(`**/api/v1/admin/confluence-connections/${connection}/spaces`, (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          spaces: [{ id: '9001', key: 'INV', name: 'Invented space', type: 'global' }],
        }),
      }),
    );
    await page.goto('/admin/import-space');
    await page.getByLabel(/^Address of the site/).fill('https://invented.example');
    await page.getByLabel('Token', { exact: true }).fill('invented');
    await page.getByRole('button', { name: 'Connect' }).click();
    const connected = page.getByText('Connected to invented.example as Invented Reader.');
    await expect(connected).toBeVisible();
    // With a space chosen the button is enabled, which does not ease in as a disabled one does.
    await page.getByRole('combobox', { name: 'Space' }).selectOption({ label: 'INV: Invented space' });
    await expect(page.getByRole('button', { name: 'Read this space' })).toBeEnabled();
    await picture(page, 'admin-import-site', [page.getByText(/The fingerprint of this instance: \S/)]);
  });

  test('ImportSpaceTab: a space read from a site, ready to import and stopped', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const run = '22222222-2222-4222-8222-222222222222';
    let state = 'ready';
    // The test installation calls no other host, so the answers about the invented run are routed.
    await page.route('**/api/v1/admin/confluence-imports', (route) =>
      route.fulfill({ json: { imports: [{ id: run, name: 'INV (site)', state }] } }),
    );
    await page.route(`**/api/v1/imports/${run}`, (route) =>
      route.fulfill({
        json: {
          id: run,
          kind: 'confluence',
          state,
          source: 'site',
          filename: 'INV (site)',
          space_id: null,
          touched: null,
          report: {
            pages: 3,
            files: 2,
            comments: 1,
            versions: 5,
            tree: [{ title: 'Invented home', depth: 0 }],
            warnings: ['What changes on the site after a page was written is not followed.'],
            reason: 'The connection was removed, so the import stopped. Give a token again to go on.',
            confluence: {
              space: { key: 'INV', name: 'Invented space' },
              people: {
                accounts: 0,
                mapped: 0,
                named: 0,
                unmatched: 0,
                more: 0,
                groups: 0,
                groups_confirmed: 0,
                groups_more: 0,
              },
              closed_pages: 0,
              jira_sites: {},
              macros: {},
              plugins: {},
              folders: 0,
              databases: 0,
            },
          },
        },
      }),
    );
    await page.route(`**/api/v1/imports/${run}/mapping`, (route) =>
      route.fulfill({ json: { space_key: 'INV', older_file_versions: true } }),
    );
    for (const shown of ['ready', 'failed']) {
      state = shown;
      await page.goto('/admin/import-space');
      await page.getByRole('button', { name: 'INV (site)' }).click();
      const go = page.getByRole('button', {
        name: shown === 'ready' ? 'Import' : 'Go on with the import',
        exact: true,
      });
      await expect(go).toBeVisible();
      // What was chosen before is what the box shows.
      await expect(page.getByLabel('Also bring older versions of files')).toBeChecked();
      await page.getByLabel('Token', { exact: true }).fill('invented');
      await expect(go).toBeEnabled();
      await go.evaluate((button) => button.scrollIntoView({ block: 'end', behavior: 'instant' }));
      await picture(page, `admin-import-site-${shown}`, [
        page.getByText(/The fingerprint of this instance: \S/),
      ]);
    }
  });

  test('ImportSpaceTab: the people and the Jira sites of a Confluence backup, before it runs', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    // A group here with the name of the group of the backup, so that it is offered; a second run
    // finds it made already, which is as good.
    await page.request.post('/api/v1/admin/groups', { data: { name: 'Invented readers' } });
    await page.goto('/admin/import-space');
    await page
      .locator('label.file-picker', { hasText: 'Choose a space backup' })
      .locator('input')
      .setInputFiles({ name: 'backup.zip', mimeType: 'application/zip', buffer: syntheticBackup('PEOPLE') });
    await expect(page.getByRole('table', { name: 'Accounts in this backup' })).toBeVisible();
    // The people step sits below the report: the picture is of the step, not of the top of the page.
    // The page keeps the first 56 px clear for the bar above it (scroll-padding), so the part scrolls\n    // 24 px further, to 80 px from the top.
    await page.getByText('An account that you match to a person here').evaluate((intro) => {
      intro.style.scrollMarginTop = '24px';
      intro.scrollIntoView({ block: 'start', behavior: 'instant' });
    });
    await picture(page, 'admin-import-confluence-people', [
      page.getByText(/The fingerprint of this instance: \S/),
    ]);
    // The groups come after the accounts: a group is offered by its name and confirmed here.
    await expect(page.getByRole('table', { name: 'Groups in this backup' })).toBeVisible();
    await page.getByRole('group', { name: 'Groups in this backup' }).evaluate((groups) => {
      groups.style.scrollMarginTop = '24px';
      groups.scrollIntoView({ block: 'start', behavior: 'instant' });
    });
    await picture(page, 'admin-import-confluence-groups', [
      page.getByText(/The fingerprint of this instance: \S/),
    ]);
  });
  test('the rules and the look of an instance', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/admin/look');
    await expect(page.getByRole('heading', { name: 'Look of this instance' })).toBeVisible();
    await picture(page, 'admin-look');
    await page.goto('/admin/rules');
    await expect(page.getByRole('heading', { name: 'Features' })).toBeVisible();
    await picture(page, 'admin-rules');
  });

  test('the roles of an instance, and who holds them in a space', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/admin/permissions');
    await expect(page.getByRole('heading', { name: 'Roles for a space' })).toBeVisible();
    await picture(page, 'admin-roles');
    // The editor shows the permissions in groups, each with what it allows.
    await page.getByRole('button', { name: 'New role' }).first().click();
    await expect(page.getByRole('group', { name: 'People and access' })).toBeVisible();
    await picture(page, 'role-editor');
    await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click();
    await page.goto('/spaces/HANDBOOK/settings?section=people');
    await expect(page.getByRole('heading', { name: 'People', level: 1 })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Add people' })).toBeVisible();
    await expect(page.locator('.member-row').first()).toBeVisible();
    await picture(page, 'space-roles');
    // A combination without a name opens to show its permissions, and an administrator can name it.
    await page
      .locator('.held-role summary', { hasText: /^Custom combination \d+ \(/ })
      .first()
      .click();
    await picture(page, 'space-roles-open');
    await page.getByRole('button', { name: 'Name this role' }).first().click();
    await expect(page.getByRole('dialog', { name: 'Name this role' })).toBeVisible();
    await picture(page, 'name-role');
    await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click();
  });

  test('a person asked for a stronger sign-in, and a maintenance note', async ({ browser }) => {
    const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
    const page = await context.newPage();
    await login(page, READER.email, PASSWORD);
    await page.route('**/api/v1/me', async (route) => {
      const res = await route.fetch();
      const me = (await res.json()) as { sign_in: { weak: boolean; prompt: boolean } };
      me.sign_in.prompt = true;
      await route.fulfill({ response: res, json: me });
    });
    await page.route('**/api/v1/appearance', async (route) => {
      const res = await route.fetch();
      const look = (await res.json()) as { maintenance: { on: boolean; message: string } };
      look.maintenance = { on: true, message: "Back at two o'clock." };
      await route.fulfill({ response: res, json: look });
    });
    await page.goto('/people');
    await expect(page.getByTestId('maintenance-note')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Later' })).toBeVisible();
    await picture(page, 'site-notes');
    await context.close();
  });

  test('a newer version is running, in light, and dark on a phone', async ({ browser }) => {
    for (const scheme of ['light', 'dark'] as const) {
      const page = await newReaderPage(browser, scheme);
      if (scheme === 'dark') await page.setViewportSize({ width: 390, height: 844 });
      let newer = false;
      await page.route('**/api/v1/appearance', async (route) => {
        const res = await route.fetch();
        const look = (await res.json()) as { build: string };
        if (newer) look.build = `${look.build}-newer`;
        await route.fulfill({ response: res, json: look });
      });
      await page.goto('/people');
      await expect(page.locator('main')).toBeVisible();
      newer = true;
      await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
      await expect(page.getByRole('status', { name: 'New version' })).toBeVisible();
      await picture(page, `new-version-${scheme}`);
      await page.context().close();
    }
  });

  test('TrashView: an empty trash', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK/trash');
    await expect(page.getByText('The trash is empty.')).toBeVisible();
    await picture(page, 'trash');
    await page.context().close();
  });

  test('DirectoryView: all spaces', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces');
    await expect(page.locator('#main').getByRole('link', { name: 'Engineering Handbook' })).toBeVisible();
    // "now" or "2 minutes ago" depends on how long the run took, and its width moves the table.
    await fixText(page.locator('#main time'), 'now');
    await picture(page, 'directory', [page.locator('time')]);
    await page.context().close();
  });

  test('RecentView: recent pages', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/recent');
    await expect(page.getByRole('link', { name: 'Your first week' })).toBeVisible();
    // The width of a relative time moves the space name beside it.
    await fixText(page.locator('#main time'), 'now');
    await picture(page, 'recent', [page.locator('time')]);
    await page.context().close();
  });

  test('FavouritesView: favourites, empty', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/favourites');
    await expect(page.getByText('Press the star on a page')).toBeVisible();
    await picture(page, 'favourites');
    await page.context().close();
  });

  test('SpaceOverviewView: the overview of a space', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK/overview');
    await expect(page.getByRole('heading', { name: 'Latest changes' })).toBeVisible();
    // Pages changed in the same moment can swap places, so the names are masked as well.
    await picture(page, 'overview', [page.locator('.page-list')]);
    await page.context().close();
  });

  test('PreferencesView: preferences', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/me/preferences');
    await expect(page.getByLabel('Theme')).toBeVisible();
    await picture(page, 'preferences');
    await page.context().close();
  });

  test('the quick search panel', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/');
    await expect(page.getByRole('heading', { name: 'Activity' })).toBeVisible();
    await page.keyboard.press('/');
    await page.keyboard.type('week');
    await expect(page.getByRole('option', { name: /Your first week/ })).toBeVisible();
    // Pages the browser holds answer first; the picture is of the server's answer, which is
    // announced as a count.
    await expect(page.getByRole('status').filter({ hasText: /^\d+ results?$/ })).toBeAttached();
    await fixStartTimes(page);
    // A result names the day its page changed, which is the day of the run.
    await picture(page, 'quick-search', [page.locator('.quick-detail')]);
    await page.context().close();
  });

  test('the filters of the search box', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/');
    await page.getByRole('combobox', { name: 'Search' }).click();
    const filters = page.getByRole('group', { name: 'Filters' });
    await filters.getByRole('button', { name: 'Type' }).click();
    await filters.getByRole('button', { name: 'Blog posts' }).click();
    await filters.getByRole('button', { name: 'Spaces' }).click();
    await filters.getByRole('button', { name: 'Engineering Handbook' }).click();
    await expect(filters.getByRole('button', { name: 'Engineering Handbook' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    await fixStartTimes(page);
    await picture(page, 'quick-search-filters');
    await page.context().close();
  });

  test('a page with contents and details', async ({ browser }) => {
    const context = await browser.newContext({
      baseURL: 'http://localhost:8080',
      viewport: { width: 1500, height: 900 },
    });
    const page = await context.newPage();
    await login(page, READER.email, PASSWORD);
    const headed = await page.request.post('/api/v1/pages', {
      data: {
        space_id: (await (await page.request.get(`/api/v1/pages/${pageId}`)).json()).space_id,
        title: 'Long read',
      },
    });
    const id = ((await headed.json()) as { id: string }).id;
    const section = (text: string) => [
      { type: 'heading', attrs: { level: 2 }, content: [{ type: 'text', text }] },
      words('Some words to read in this part of the page, so the column has something in it.'),
    ];
    const done = await page.request.post(`/api/v1/pages/${id}/publish`, {
      data: {
        title: 'Long read',
        base_version: 0,
        document: { type: 'doc', content: [...section('One'), ...section('Two'), ...section('Three')] },
      },
    });
    expect(done.ok(), await done.text()).toBeTruthy();
    await page.goto(`/pages/${id}`);
    await expect(page.getByRole('navigation', { name: 'On this page' })).toBeVisible();
    await picture(page, 'page-contents');
    await page.keyboard.press('i');
    await expect(page.getByRole('complementary', { name: 'Details' })).toContainText('Contributors');
    await picture(page, 'page-details', [page.locator('.details-facts dd')]);
    await context.close();
  });

  test('a narrow screen', async ({ browser }) => {
    const context = await browser.newContext({
      baseURL: 'http://localhost:8080',
      viewport: NARROW_SCREEN,
    });
    const page = await context.newPage();
    await login(page, READER.email, PASSWORD);
    await page.goto(`/pages/${pageId}`);
    await expect(page.getByRole('heading', { name: 'Your first week', level: 1 })).toBeVisible();
    await picture(page, 'narrow');
    await context.close();
  });

  test('the home of a space', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK');
    // The space alone, as the current place, and a line under the row (PAG-143, PAG-164).
    await expect(page.locator('.crumbs li')).toHaveCount(1);
    await expect(page.locator('.page-top.home')).toBeVisible();
    await picture(page, 'space-home');
    await page.context().close();
  });

  // The Spaces panel does the work of the strip of spaces (spec 078, NAV-135).
  test('the Spaces panel beside the sidebar', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    expect((await page.request.put(`/api/v1/spaces/${spaceId}/favourite`)).ok()).toBeTruthy();
    await page.goto(`/pages/${pageId}`);
    const places = page.getByRole('navigation', { name: 'Your places' });
    await places.getByRole('button', { name: 'Spaces', exact: true }).click();
    const panel = page.getByRole('dialog', { name: 'Spaces' });
    await expect(panel.getByRole('region', { name: 'Favourites' })).toContainText('Engineering Handbook');
    await picture(page, 'spaces-panel');
    await page.keyboard.press('Escape');
    await places.getByRole('button', { name: 'Recent', exact: true }).click();
    await expect(page.getByRole('dialog', { name: 'Recent' })).toContainText('Your first week');
    await picture(page, 'recent-panel');
    expect((await page.request.delete(`/api/v1/spaces/${spaceId}/favourite`)).ok()).toBeTruthy();
    await page.context().close();
  });

  test('the account menu with its theme, and the space menu', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await page.getByRole('button', { name: 'Account' }).click();
    await page.getByRole('menuitem', { name: 'Theme' }).click();
    await expect(page.getByRole('menuitemradio', { name: 'Same as my system' })).toBeVisible();
    await picture(page, 'account-menu');
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await page.getByRole('button', { name: 'More for this space' }).click();
    await expect(page.getByRole('group', { name: 'Space tools' })).toBeVisible();
    await picture(page, 'space-menu');
    await page.context().close();
  });

  test('the create menus: the plus of the Content heading and the arrow of the top bar', async ({
    browser,
  }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await page.getByRole('button', { name: 'Create in this space' }).click();
    await expect(page.getByRole('menuitem', { name: 'Folder', exact: true })).toBeVisible();
    await picture(page, 'create-menu');
    await page.keyboard.press('Escape');
    await page.getByRole('button', { name: 'More to create' }).click();
    await expect(
      page.getByRole('menu', { name: 'More to create' }).getByRole('menuitem', { name: 'Link', exact: true }),
    ).toBeVisible();
    await picture(page, 'create-menu-top-bar');
    await page.context().close();
  });

  test('the dialog of a new folder', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await page.getByRole('button', { name: 'Create in this space' }).click();
    await page.getByRole('menuitem', { name: 'Folder', exact: true }).click();
    await expect(page.getByRole('dialog', { name: 'New folder' })).toBeVisible();
    await picture(page, 'create-folder');
    await page.context().close();
  });

  // Spec 127, CR4. The test installation has no AI, so the screens get fixed answers.
  const HELPER = {
    usable: true,
    name: 'Helper',
    host: 'ai.example.com',
    notice_id: 'a1b2c3d4-0000-4000-8000-000000000128',
    accepted: false,
    daily_limit: 50,
  };

  /** Shows an AI named Helper in the create menu and in its dialog. */
  async function withHelper(page: Page, accepted: boolean) {
    await page.route('**/api/v1/me', async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        json: { ...(await response.json()), ai: { state: 'write', name: 'Helper' } },
      });
    });
    await page.route('**/api/v1/ai', (route) => route.fulfill({ json: { ...HELPER, accepted } }));
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`WriteWithAIDialog: the menu entry and the notice, ${colorScheme}`, async ({ browser }) => {
      const page = await newReaderPage(browser, colorScheme);
      await withHelper(page, false);
      await page.goto(`/pages/${pageId}`);
      await page.getByRole('button', { name: 'Create in this space' }).click();
      const entry = page.getByRole('menuitem', { name: 'Write with Helper', exact: true });
      await expect(entry).toBeVisible();
      if (colorScheme === 'light') await picture(page, 'create-menu-ai');
      await entry.click();
      const dialog = page.getByRole('dialog', { name: 'Write with Helper' });
      await expect(dialog.getByText('This goes to ai.example.com')).toBeVisible();
      await picture(page, `write-with-ai-${colorScheme}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('WriteWithAIDialog: the text while it comes in', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await withHelper(page, true);
    // A routed answer arrives whole, so the stream that stays open is made in the browser itself.
    await page.addInitScript(() => {
      const real = window.fetch.bind(window);
      window.fetch = (input, init) => {
        if (!String(input).endsWith('/api/v1/ai/write')) return real(input, init);
        const events =
          'event: started\ndata: {"cut_pages":[]}\n\n' +
          'event: text\ndata: {"text":"# Release plan\\n\\nFirst we test the installer.\\n\\n- Monday: the last check"}\n\n';
        const body = new ReadableStream({
          start: (controller) => controller.enqueue(new TextEncoder().encode(events)),
        });
        return Promise.resolve(new Response(body, { headers: { 'Content-Type': 'text/event-stream' } }));
      };
    });
    await page.goto(`/pages/${pageId}`);
    await page.getByRole('button', { name: 'Create in this space' }).click();
    await page.getByRole('menuitem', { name: 'Write with Helper', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Write with Helper' });
    await dialog.getByLabel('What should Helper write?').fill('A release plan');
    await dialog.getByRole('button', { name: 'Write', exact: true }).click();
    await expect(dialog.getByText('First we test the installer.')).toBeVisible();
    await picture(page, 'write-with-ai-writing');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('EditView: the note of a page an AI wrote', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.route(`**/api/v1/pages/${pageId}`, async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), written_with: 'Helper' } });
    });
    await page.goto(`/pages/${pageId}/edit`);
    await expect(page.getByText('Written by Helper from your request.', { exact: false })).toBeVisible();
    await picture(page, 'editor-written-with-ai');
    await page.context().close();
  });

  /** The editor after a newer draft was saved somewhere else. That place is played here, so nothing is stored. */
  async function besideNewerDraft(page: Page) {
    let newer: object | null = null;
    await page.route(`**/api/v1/pages/${pageId}/draft*`, async (route) => {
      if (route.request().method() === 'PUT') {
        const sent = route.request().postDataJSON() as { title: string; document: { content: object[] } };
        const content = [words('These are the words of the newer draft.'), ...sent.document.content.slice(1)];
        newer = {
          ...sent,
          document: { type: 'doc', content },
          updated_at: '2026-11-09T12:00:00Z',
          revision: '7d0c8a52-3f5e-4b59-9a0e-2f6f0f1c9b11',
        };
        const error = { code: 'draft_changed', message: 'There is a newer draft of this page.' };
        return route.fulfill({ status: 409, json: { error } });
      }
      return newer ? route.fulfill({ json: newer }) : route.fallback();
    });
    await page.route(`**/api/v1/pages/${pageId}`, async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), has_draft: newer !== null } });
    });
    await page.goto(`/pages/${pageId}/edit`);
    await page.locator('.prose.editing li').last().click();
    await editorSettled(page);
    await page.keyboard.press('End');
    await page.keyboard.type(' first');
    const keep = page.getByRole('button', { name: 'Keep the text on this screen', exact: true });
    await expect(keep).toBeVisible({ timeout: 10_000 });
    // Away from the text, where the handle of a block would show.
    await page.mouse.move(0, 0);
    await fixText(page.locator('.note time'), LAST_LOGIN);
  }

  for (const look of ['light', 'dark', 'narrow'] as const) {
    test(`EditView: the choice when a newer draft was saved somewhere else, ${look}`, async ({ browser }) => {
      const page = await newReaderPage(browser, look === 'dark' ? 'dark' : 'light');
      if (look === 'narrow') await page.setViewportSize(NARROW_SCREEN);
      await besideNewerDraft(page);
      await picture(page, `editor-newer-draft-${look}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('EditView: the text that gave way to the newer draft, offered back', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await besideNewerDraft(page);
    await page.getByRole('button', { name: 'Open the newer draft', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Put it back', exact: true })).toBeVisible();
    await expect(page.locator('.prose.editing')).toContainText('the words of the newer draft');
    await page.mouse.move(0, 0);
    await fixText(page.locator('.note time'), LAST_LOGIN);
    await picture(page, 'editor-newer-draft-taken');
    await page.context().close();
  });

  test('the dialog of a new smart link', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await page.getByRole('button', { name: 'Create in this space' }).click();
    await page.getByRole('menuitem', { name: 'Smart link', exact: true }).click();
    await expect(page.getByRole('dialog', { name: 'New smart link' })).toBeVisible();
    await picture(page, 'create-smart-link');
    await page.context().close();
  });

  test('customising the sidebar', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/tasks');
    await page
      .getByRole('navigation', { name: 'Your places' })
      .getByRole('button', { name: 'More', exact: true })
      .click();
    await page.getByRole('menuitem', { name: 'Customise sidebar' }).click();
    await expect(page.getByRole('dialog', { name: 'Customise sidebar' })).toBeVisible();
    await picture(page, 'customise-sidebar');
    await page.context().close();
  });

  test('DraftsView: your drafts', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/drafts');
    await expect(page.getByRole('heading', { name: 'Drafts', level: 1 })).toBeVisible();
    await expect(page.getByRole('main').locator('p.muted, li').first()).toBeVisible();
    await fixText(page.locator('#main time'), 'now');
    await picture(page, 'drafts', [page.locator('time')]);
    await page.context().close();
  });

  test('right-to-left', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await expect(page.getByRole('heading', { name: 'Your first week', level: 1 })).toBeVisible();
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await picture(page, 'right-to-left');
    await page.context().close();
  });

  // Last on purpose: what these add to the handbook must not show up in the pictures above.
  test('a page with an owner, a status, labels and an approval', async ({ browser }) => {
    const setup = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(setup, ADMIN.email, ADMIN.password);
    const people = await setup.request.get('/api/v1/directory?q=Admin');
    const { entries } = (await people.json()) as { entries: { id: string; type: string }[] };
    const admin = entries.find((e) => e.type === 'user')?.id;
    await setup.context().close();

    const page = await newReaderPage(browser, 'light');
    const api = page.request;
    await api.put(`/api/v1/pages/${pageId}/stage`, { data: { text: 'Needs review', color: 'yellow' } });
    await api.put(`/api/v1/pages/${pageId}/verification`, { data: { until: '2099-01-01' } });
    await api.post(`/api/v1/pages/${pageId}/labels`, { data: { label: 'onboarding' } });
    await api.post(`/api/v1/pages/${pageId}/labels`, { data: { label: 'new-starters' } });
    const asked = await api.post(`/api/v1/pages/${pageId}/approvals`, {
      data: { user_ids: [admin], message: 'Is this still right?', due_on: '' },
    });
    expect(asked.status(), await asked.text()).toBe(201);
    await page.goto(`/pages/${pageId}`);
    await expect(page.getByText('Waiting for approval')).toBeVisible();
    await expect(page.getByRole('link', { name: 'onboarding', exact: true })).toBeVisible();
    await picture(page, 'page-organised');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('LabelsView: labels of the space', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK/labels');
    await expect(page.getByRole('link', { name: /onboarding/ })).toBeVisible();
    await picture(page, 'labels');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('LabelView: pages with a label', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/labels/onboarding');
    await expect(page.getByRole('link', { name: 'Your first week' })).toBeVisible();
    await picture(page, 'label');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('ContentView: the table of a space', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK/content?sort=title');
    await expect(page.locator('#main').getByRole('link', { name: 'Your first week' })).toBeVisible();
    await page.getByRole('checkbox', { name: 'Your first week' }).check();
    await expect(page.getByText('1 selected')).toBeVisible();
    // A table takes its widths from its text, so "just now" must not move the columns.
    await page.locator('table time').evaluateAll((times) => {
      for (const time of times) time.textContent = 'a while ago';
    });
    await picture(page, 'content');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('BlogView: the blog of a space', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const space = (await (await page.request.get('/api/v1/space-keys/HANDBOOK')).json()) as { id: string };
    const made = await page.request.post('/api/v1/pages', {
      data: { space_id: space.id, title: 'We moved to the new office', kind: 'post' },
    });
    const post = (await made.json()) as { id: string };
    const done = await page.request.post(`/api/v1/pages/${post.id}/publish`, {
      data: { title: 'We moved to the new office', document: documentWithBlocks, base_version: 0 },
    });
    expect(done.ok(), await done.text()).toBeTruthy();
    await page.goto('/spaces/HANDBOOK/blog');
    // The post shows in the Blogs group of the sidebar as well (SPC-103).
    await expect(
      page.getByRole('main').getByRole('link', { name: 'We moved to the new office' }),
    ).toBeVisible();
    await picture(page, 'blog', [page.locator('.post-list .muted'), page.locator('#main h2')]);
    await checkAccessibility(page);
    await page.context().close();
  });

  test('ArchiveView: what left the tree', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const space = (await (await page.request.get('/api/v1/space-keys/HANDBOOK')).json()) as {
      id: string;
      home_page_id: string;
    };
    const old = await publishedPage(page, space.id, 'The old way of working', 'x', space.home_page_id);
    const archived = await page.request.post(`/api/v1/pages/${old}/archive`, {
      data: { include_children: true },
    });
    expect(archived.ok(), await archived.text()).toBeTruthy();
    await page.goto('/spaces/HANDBOOK/archive');
    await expect(page.getByRole('link', { name: 'The old way of working' })).toBeVisible();
    // The time is aligned with the name before it, so a minute that passes would move the name.
    await fixText(page.locator('main time'), 'now');
    await picture(page, 'archive', [page.locator('time')]);
    await checkAccessibility(page);
    await page.context().close();
  });

  test('TemplatesView: the templates of a space', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const space = (await (await page.request.get('/api/v1/space-keys/HANDBOOK')).json()) as { id: string };
    const made = await page.request.post(`/api/v1/spaces/${space.id}/templates`, {
      data: {
        name: 'Team update',
        description: 'What happened this week',
        category: 'Teams',
        labels: ['update'],
        title_pattern: 'Update {date}',
        steps: [],
        default_parent: null,
        hidden: false,
        promoted: false,
        document: {
          type: 'doc',
          content: [
            {
              type: 'paragraph',
              content: [
                { type: 'text', text: 'Goal: ' },
                { type: 'templateField', attrs: { name: 'Goal', kind: 'line' } },
                { type: 'text', text: ' ' },
                { type: 'instruction', attrs: { text: 'Say why this matters.' } },
              ],
            },
          ],
        },
      },
    });
    expect(made.status(), await made.text()).toBe(201);
    templateId = ((await made.json()) as { id: string }).id;
    await page.goto('/spaces/HANDBOOK/templates');
    await expect(page.getByRole('link', { name: 'Team update' })).toBeVisible();
    await picture(page, 'templates');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('TemplateView: writing a template', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/templates/${templateId}/edit`);
    await expect(page.locator('.template-field')).toBeVisible();
    await expect(page.locator('.instruction')).toBeVisible();
    await picture(page, 'template');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('TemplatePages: the pages a guided template makes', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const entries = `/api/v1/templates/${templateId}/entries`;
    const add = async (name: string, parent: string) => {
      const made = await page.request.post(entries, { data: { name, parent, kind: 'page' } });
      expect(made.status(), await made.text()).toBe(201);
      return ((await made.json()) as { key: string }).key;
    };
    const equipment = await add('Equipment', 'root');
    await add('Laptop and badge', equipment);
    await add('First week', 'root');
    await page.goto(`/templates/${templateId}/edit`);
    const pages = page.getByRole('region', { name: 'Pages this template makes' });
    await expect(pages.getByRole('cell', { name: 'Laptop and badge' })).toBeVisible();
    await pages.scrollIntoViewIfNeeded();
    await picture(page, 'template-pages');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('the gallery of templates', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await page.getByRole('button', { name: 'More to create' }).click();
    await page.getByRole('menuitem', { name: 'Start from template' }).click();
    const dialog = page.getByRole('dialog', { name: 'Start from a template' });
    await expect(dialog.getByRole('option').first()).toBeVisible();
    await expect(dialog.locator('.prose')).toBeVisible();
    await picture(page, 'gallery');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('TemplateSettingsView: the sections of a template', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/templates/${templateId}/settings`);
    await expect(page.getByRole('heading', { name: 'General', level: 1 })).toBeVisible();
    await expect(page.getByLabel('Category')).toHaveValue('Teams');
    await picture(page, 'template-settings');
    await checkAccessibility(page);
    await page.getByRole('link', { name: 'Form' }).click();
    await expect(page.getByRole('cell', { name: 'Goal', exact: true })).toBeVisible();
    await picture(page, 'template-settings-form');
    await checkAccessibility(page);
    await page.getByRole('button', { name: 'Settings of Goal' }).click();
    const dialog = page.getByRole('dialog', { name: 'Settings of Goal' });
    await dialog.getByLabel('Kind of answer').selectOption('number');
    await dialog.getByLabel('Lowest', { exact: true }).fill('5');
    await dialog.getByLabel('Highest', { exact: true }).fill('1');
    await dialog.getByRole('button', { name: 'Keep these settings' }).click();
    await expect(dialog.getByText('The lowest number cannot be above the highest.')).toBeVisible();
    await picture(page, 'template-field-dialog');
    await checkAccessibility(page);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await page.getByRole('link', { name: 'Versions' }).click();
    await page.getByRole('button', { name: 'Changes in version 2' }).click();
    await expect(page.getByRole('region', { name: 'What version 2 changed' })).toBeVisible();
    // The time of a version is the clock of this run: masked alone, its width still moved
    // the columns beside it.
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'template-versions', [page.locator('time')]);
    await checkAccessibility(page);
    await page.context().close();
  });

  test('TemplatesView: states, waiting for approval and who can use it (spec 074, wave GT4)', async ({
    browser,
  }) => {
    const setup = await newReaderPage(browser, 'light');
    const space = (await (await setup.request.get('/api/v1/space-keys/HANDBOOK')).json()) as { id: string };
    const proposerId = await createNamedUser(browser, 'proposer@example.com', 'Robin Proposer');
    const { api: admin, close } = await adminRequest(browser);
    const granted = await admin.put(`/api/v1/spaces/${space.id}/grants`, {
      data: { subject: { type: 'user', id: proposerId }, permissions: [...EDITOR, 'template.propose'] },
    });
    expect(granted.status(), await granted.text()).toBe(204);
    await close();
    const context = await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme: 'light' });
    const proposer = await context.newPage();
    await login(proposer, 'proposer@example.com', PASSWORD);
    const drafted = await proposer.request.post(`/api/v1/spaces/${space.id}/my-templates`, {
      data: { name: 'Visitor badge', document: paragraph('Name of the visitor and who they meet.') },
    });
    expect(drafted.status(), await drafted.text()).toBe(201);
    const badge = ((await drafted.json()) as { id: string }).id;
    const proposed = await proposer.request.post(`/api/v1/templates/${badge}/versions/1/propose`);
    expect(proposed.status(), await proposed.text()).toBe(200);
    await proposer.request.post(`/api/v1/spaces/${space.id}/my-templates`, {
      data: { name: 'Room booking', document: paragraph('Which room, and when.') },
    });

    const listed = await setup.request.post(`/api/v1/spaces/${space.id}/templates`, {
      data: {
        name: 'Contractor onboarding',
        category: 'People',
        document: paragraph('Access and equipment.'),
      },
    });
    const contractor = ((await listed.json()) as { id: string }).id;
    const rights = await setup.request.put(`/api/v1/templates/${contractor}/rights`, {
      data: {
        use: [
          { type: 'user', id: readerId },
          { type: 'user', id: proposerId },
        ],
        edit: [{ type: 'user', id: readerId }],
      },
    });
    expect(rights.status(), await rights.text()).toBe(200);
    // The proposal reaches the bell on its own time: wait for it, so every picture here
    // shows the same number.
    await expect
      .poll(
        async () => {
          const res = await setup.request.get('/api/v1/me/notifications/count');
          return ((await res.json()) as { unread: number }).unread;
        },
        { timeout: 20_000 },
      )
      .toBe(1);
    await setup.context().close();

    const page = await newReaderPage(browser, 'light');
    await page.goto('/spaces/HANDBOOK/templates');
    await expect(page.getByRole('region', { name: 'Waiting for approval' })).toBeVisible();
    await expect(page.getByRole('cell', { name: 'Waiting' })).toBeVisible();
    await picture(page, 'templates-states');
    await checkAccessibility(page);
    await page.goto(`/templates/${contractor}/settings?section=access`);
    await expect(page.getByRole('heading', { name: 'Who may use it' })).toBeVisible();
    await picture(page, 'template-access');
    await checkAccessibility(page);
    await page.goto(`/templates/${badge}/settings?section=versions`);
    await expect(page.getByRole('group', { name: 'Decision on version 1' })).toBeVisible();
    await expect(page.getByRole('region', { name: /What version 1/ })).toBeVisible();
    // The date and time of the proposal are the clock of this run: masked alone, their
    // width still moved the columns beside them.
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'template-decision', [page.locator('time')]);
    await checkAccessibility(page);
    await page.getByRole('button', { name: 'Send back' }).click();
    await expect(page.getByRole('dialog', { name: 'Send version 1 back' })).toBeVisible();
    await picture(page, 'template-send-back', [page.locator('time')]);
    await checkAccessibility(page);
    await page.context().close();

    await proposer.goto('/spaces/HANDBOOK/templates');
    await expect(proposer.getByRole('heading', { name: 'My templates' })).toBeVisible();
    await picture(proposer, 'my-templates');
    await checkAccessibility(proposer);
    await context.close();
  });
  test('the form of a template, with every kind of field, and its check step', async ({ browser }) => {
    const setup = await newReaderPage(browser, 'light');
    const space = (await (await setup.request.get('/api/v1/space-keys/HANDBOOK')).json()) as { id: string };
    const kinds = [
      { name: 'Full name', kind: 'line', required: true, help: 'As it appears on the badge.' },
      { name: 'Email', kind: 'line', format: 'email', placeholder: 'name@example.org' },
      { name: 'About you', kind: 'text' },
      { name: 'Hours a week', kind: 'number', min: 1, max: 40, decimals: 1 },
      { name: 'First day', kind: 'date', required: true, earliest: { fixed: '2027-03-01' } },
      { name: 'Works remotely', kind: 'yesno' },
      { name: 'Team', kind: 'choice', options: ['Platform', 'Product', 'Support'], required: true },
      { name: 'Equipment', kind: 'choices', options: ['Laptop', 'Phone', 'Badge'], show: 'list' },
      { name: 'Buddy', kind: 'person', default: { creator: true } },
      { name: 'Interview panel', kind: 'people' },
      { name: 'Handbook page', kind: 'page' },
      { name: 'Portfolio', kind: 'link' },
      { name: 'Area', kind: 'label' },
    ];
    const text = {
      type: 'doc',
      content: kinds.map((k) => ({
        type: 'paragraph',
        content: [{ type: 'templateField', attrs: { name: k.name, kind: 'line' } }],
      })),
    };
    const made = await setup.request.post(`/api/v1/spaces/${space.id}/templates`, {
      data: { name: 'Joining the team', category: 'People', labels: ['onboarding'], document: text },
    });
    expect(made.status(), await made.text()).toBe(201);
    const joining = ((await made.json()) as { id: string }).id;
    const fields = await setup.request.put(`/api/v1/templates/${joining}/fields`, {
      data: {
        fields: kinds,
        steps: [
          { title: 'About you', fields: kinds.slice(0, 6).map((k) => k.name) },
          { title: 'Your first days', fields: kinds.slice(6).map((k) => k.name) },
        ],
      },
    });
    expect(fields.status(), await fields.text()).toBe(200);
    await setup.context().close();

    const open = async (page: Page) => {
      await page.goto(`/pages/${pageId}`);
      await page.getByRole('button', { name: 'More to create' }).click();
      await page.getByRole('menuitem', { name: 'Start from template' }).click();
      const gallery = page.getByRole('dialog', { name: 'Start from a template' });
      await gallery.getByRole('combobox', { name: 'Find a template' }).fill('Joining');
      // Enter uses the template the preview loaded, so the preview comes first.
      await expect(gallery.locator('.prose')).toBeVisible();
      await gallery.getByRole('combobox', { name: 'Find a template' }).press('Enter');
      const form = page.getByRole('dialog', { name: 'Joining the team' });
      await expect(form.getByRole('status').filter({ hasText: 'Step 1 of 3' })).toBeVisible();
      return form;
    };
    for (const colorScheme of ['light', 'dark'] as const) {
      const page = await newReaderPage(browser, colorScheme);
      const form = await open(page);
      await picture(page, colorScheme === 'light' ? 'template-form' : 'template-form-dark');
      await checkAccessibility(page);
      if (colorScheme === 'light') {
        // In error: a summary at the top and the words beside each field.
        await form.getByLabel('Hours a week').fill('41.25');
        await form.getByRole('button', { name: 'Next' }).click();
        await expect(form.getByRole('alert').filter({ hasText: 'Some answers need a change' })).toBeFocused();
        await picture(page, 'template-form-errors');
        await checkAccessibility(page);
        // Filled, and the second step with choices, people, a page and the place.
        await form.getByLabel('Full name (required)').fill('Ada Lovelace');
        await form.getByLabel('Email').fill('ada@example.org');
        await form.getByLabel('About you').fill('Likes engines.\n\nWrites notes.');
        await form.getByLabel('Hours a week').fill('32,5');
        await form.getByLabel('First day (required)').fill('2027-03-01');
        await form.getByRole('checkbox', { name: 'Works remotely' }).check();
        await picture(page, 'template-form-filled');
        await form.getByRole('button', { name: 'Next' }).click();
        await form.getByRole('radio', { name: 'Product' }).check();
        await form.getByRole('checkbox', { name: 'Laptop' }).check();
        await form.getByLabel('Portfolio').fill('https://example.org/ada');
        await form.getByLabel('Area').fill('Engines');
        await picture(page, 'template-form-step-two');
        await checkAccessibility(page);
        await form.getByRole('button', { name: 'Next' }).click();
        await expect(form.getByRole('heading', { name: 'Check before making' })).toBeVisible();
        await expect(form.getByRole('button', { name: 'Create 1 draft' })).toBeEnabled();
        await picture(page, 'template-check');
        // The rows scroll under the dialog's buttons; a link half under them is out of reach until scrolled to.
        await form.locator('.planned-pages').scrollIntoViewIfNeeded();
        await checkAccessibility(page);
      }
      await page.context().close();
    }
    // The form works at 360 px, the narrowest phone the study names (TPL-1042).
    const narrow = await browser.newContext({
      baseURL: 'http://localhost:8080',
      viewport: { width: 360, height: 800 },
    });
    const small = await narrow.newPage();
    await login(small, READER.email, PASSWORD);
    await open(small);
    await picture(small, 'template-form-narrow');
    await checkAccessibility(small);
    await small.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await picture(small, 'template-form-rtl');
    await narrow.close();
  });

  test('TemplateSettingsView: conditions and rules (spec 074, wave GT3)', async ({ browser }) => {
    const setup = await newReaderPage(browser, 'light');
    const space = (await (await setup.request.get('/api/v1/space-keys/HANDBOOK')).json()) as { id: string };
    const ask = (name: string) => ({
      type: 'paragraph',
      content: [{ type: 'templateField', attrs: { name, kind: 'line' } }],
    });
    const words = (text: string) => ({ type: 'paragraph', content: [{ type: 'text', text }] });
    const onSite = { match: 'all', tests: [{ subject: 'field', field: 'Works on site', op: 'yes' }] };
    const made = await setup.request.post(`/api/v1/spaces/${space.id}/templates`, {
      data: {
        name: 'Site visit',
        document: { type: 'doc', content: [ask('Works on site'), ask('Badge number'), ask('Kind')] },
      },
    });
    expect(made.status(), await made.text()).toBe(201);
    const visit = ((await made.json()) as { id: string }).id;
    const fields = await setup.request.put(`/api/v1/templates/${visit}/fields`, {
      data: {
        steps: [],
        fields: [
          { name: 'Works on site', kind: 'yesno' },
          { name: 'Badge number', kind: 'line', required: true, condition: onSite },
          { name: 'Kind', kind: 'label' },
        ],
      },
    });
    expect(fields.status(), await fields.text()).toBe(200);
    const text = await setup.request.patch(`/api/v1/templates/${visit}`, {
      data: {
        name: 'Site visit',
        document: {
          type: 'doc',
          content: [
            ask('Works on site'),
            ask('Badge number'),
            ask('Kind'),
            {
              type: 'conditional',
              attrs: { condition: onSite },
              content: [words('Bring safety shoes and the badge.')],
            },
          ],
        },
      },
    });
    expect(text.status(), await text.text()).toBe(200);
    const entry = await setup.request.post(`/api/v1/templates/${visit}/entries`, {
      data: {
        name: 'Safety plan',
        parent: 'root',
        document: { type: 'doc', content: [words('Exits and first aid')] },
      },
    });
    const plan = ((await entry.json()) as { key: string }).key;
    await setup.request.put(`/api/v1/templates/${visit}/entries/${plan}/condition`, {
      data: { condition: onSite },
    });
    const rules = await setup.request.put(`/api/v1/templates/${visit}/rules`, {
      data: {
        label_rules: [
          { entry: plan, label: 'site-visit', when: onSite },
          { entry: 'root', field: 'Kind' },
        ],
      },
    });
    expect(rules.status(), await rules.text()).toBe(200);
    await setup.context().close();

    const page = await newReaderPage(browser, 'light');
    await page.goto(`/templates/${visit}/settings?section=form`);
    await expect(page.getByText('Only when Works on site is yes').first()).toBeVisible();
    await picture(page, 'template-conditions-form');
    await checkAccessibility(page);
    await page
      .getByRole('row')
      .filter({ has: page.getByRole('cell', { name: 'Badge number', exact: true }) })
      .getByRole('button', { name: 'Change the condition' })
      .click();
    const dialog = page.getByRole('dialog', { name: 'Condition: Badge number' });
    await dialog.getByRole('button', { name: 'Add a test' }).click();
    await expect(dialog.getByText('Test 2: This question does not exist in the template.')).toHaveCount(0);
    await picture(page, 'template-condition-dialog');
    await checkAccessibility(page);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await page.getByRole('link', { name: 'Pages' }).click();
    await expect(page.getByRole('cell', { name: /Only when Works on site is yes/ })).toBeVisible();
    await picture(page, 'template-pages-conditions');
    await page.getByRole('link', { name: 'Rules' }).click();
    await expect(page.getByRole('heading', { name: 'Label rules' })).toBeVisible();
    await picture(page, 'template-rules');
    await checkAccessibility(page);
    await page.goto(`/templates/${visit}/edit`);
    await expect(page.locator('.conditional-section')).toContainText('Only when Works on site is yes');
    await picture(page, 'template-section');
    await checkAccessibility(page);
    await page.context().close();

    // The form: a question a condition shows appears after the one that caused it, at 360 px
    // and right to left as well (TPL-1023, TPL-1042).
    const narrow = await browser.newContext({
      baseURL: 'http://localhost:8080',
      viewport: { width: 360, height: 800 },
    });
    const small = await narrow.newPage();
    await login(small, READER.email, PASSWORD);
    await small.goto(`/pages/${pageId}`);
    await small.getByRole('button', { name: 'More to create' }).click();
    await small.getByRole('menuitem', { name: 'Start from template' }).click();
    const gallery = small.getByRole('dialog', { name: 'Start from a template' });
    await gallery.getByRole('combobox', { name: 'Find a template' }).fill('Site visit');
    await expect(gallery.locator('.prose')).toBeVisible();
    await gallery.getByRole('combobox', { name: 'Find a template' }).press('Enter');
    const form = small.getByRole('dialog', { name: 'Site visit' });
    await form.getByRole('checkbox', { name: 'Works on site' }).check();
    await expect(form.getByLabel('Badge number (required)')).toBeVisible();
    await picture(small, 'template-form-condition-narrow');
    await checkAccessibility(small);
    await small.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await picture(small, 'template-form-condition-rtl');
    await narrow.close();
  });

  test('an empty page offers templates beside the editor', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const created = await page.request.post('/api/v1/pages', {
      data: { space_id: spaceId, parent_id: null, title: 'Blank' },
    });
    expect(created.status(), await created.text()).toBe(201);
    const { id } = (await created.json()) as { id: string };
    await page.goto(`/pages/${id}/edit`);
    await expect(page.getByRole('complementary', { name: 'Start it from a template' })).toBeVisible();
    await picture(page, 'template-panel');
    await checkAccessibility(page);
    await page.request.delete(`/api/v1/pages/${id}`);
    await page.context().close();
  });

  test('the publish step', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}/edit`);
    await page.getByRole('button', { name: 'Publish…', exact: true }).click();
    await expect(page.getByRole('dialog', { name: 'Publish', exact: true })).toBeVisible();
    await picture(page, 'publish-step');
    await checkAccessibility(page);
    await page.context().close();
  });

  // Where the editing service is not installed, as here (spec 105, wave SG5).
  test('the step that shares proposals, and the question when they changed since', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const id = await publishedPage(page, spaceId, 'Visitors', 'Visitors report at the desk.');
    const start = { type: 'text', text: 'Visitors report at the desk.' };
    const proposed = (proposal: string, by: string, text: string) => ({
      type: 'text',
      text,
      marks: [{ type: 'proposedInsertion', attrs: { id: proposal, by } }],
    });
    const share = (words: object, generation: number) => ({
      title: 'Visitors',
      document: { type: 'doc', content: [{ type: 'paragraph', content: [start, words] }] },
      base_version: 1,
      proposal_generation: generation,
    });
    const saved = await page.request.put(`/api/v1/pages/${id}/draft`, {
      data: {
        ...share(proposed('5a000000-0000-4000-8000-000000000001', readerId, ' They wear a badge.'), 0),
        level: 2,
      },
    });
    expect(saved.ok(), await saved.text()).toBeTruthy();
    await page.goto(`/pages/${id}/edit`);
    await expect(page.locator('.prose.editing ins.diff-ins')).toHaveText([' They wear a badge.']);
    await page.getByRole('button', { name: 'Publish…', exact: true }).click();
    const step = page.getByRole('dialog', { name: 'Share proposals', exact: true });
    await expect(step).toBeVisible();
    await picture(page, 'share-proposals-step');
    await checkAccessibility(page);

    const { api, close } = await adminRequest(browser);
    const { user: me } = (await (await api.get('/api/v1/me')).json()) as { user: { id: string } };
    const other = await api.post(`/api/v1/pages/${id}/publish`, {
      data: share(proposed('5a000000-0000-4000-8000-000000000002', me.id, ' A colleague meets them.'), 0),
    });
    expect(other.ok(), await other.text()).toBeTruthy();
    await step.getByRole('button', { name: 'Share proposals' }).click();
    await expect(page.getByRole('dialog', { name: 'The proposals on this page changed' })).toBeVisible();
    await picture(page, 'share-proposals-conflict');
    await checkAccessibility(page);
    await close();
    await page.request.delete(`/api/v1/pages/${id}`);
    await page.context().close();
  });

  // Wave SG4 of spec 105: the panel beside the draft with what waits, what was decided, and a talk.
  test('the Proposals panel, its empty and decided tabs, and the card in the text', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    const fixTimes = (where: Page) => fixText(where.locator('.history-panel time'), '2 hours ago');
    const id = await publishedPage(page, spaceId, 'Deliveries', 'Parcels go to the desk.');
    const words = (text: string, mark?: { type: string; proposal: number; by: string }) => ({
      type: 'text',
      text,
      ...(mark && {
        marks: [
          {
            type: mark.type,
            attrs: { id: `5a000000-0000-4000-8000-00000000010${mark.proposal}`, by: mark.by },
          },
        ],
      }),
    });
    const share = async (by: Page['request'], generation: number, content: object[], decisions?: object) => {
      const res = await by.post(`/api/v1/pages/${id}/publish`, {
        data: {
          title: 'Deliveries',
          document: { type: 'doc', content: [{ type: 'paragraph', content }] },
          base_version: 1,
          proposal_generation: generation,
          ...(decisions && { proposal_decisions: decisions }),
        },
      });
      expect(res.ok(), await res.text()).toBeTruthy();
    };
    await page.goto(`/pages/${id}/edit?panel=proposals`);
    const panel = page.getByRole('complementary', { name: 'Proposals' });
    await expect(panel.getByText('No open proposals.', { exact: false })).toBeVisible();
    await picture(page, 'editor-proposals-panel-empty');

    const { api, close } = await adminRequest(browser);
    const { user: me } = (await (await api.get('/api/v1/me')).json()) as { user: { id: string } };
    const start = words('Parcels go to the desk.');
    const signs = words(' The receiver signs for them.', {
      type: 'proposedInsertion',
      proposal: 1,
      by: readerId,
    });
    const hours = words(' The desk opens at eight.', { type: 'proposedInsertion', proposal: 2, by: me.id });
    const large = words(' Large ones go to the back door.', {
      type: 'proposedInsertion',
      proposal: 3,
      by: readerId,
    });
    await share(page.request, 0, [start, signs, large]);
    await share(api, 1, [start, signs, large, hours]);
    await share(api, 2, [start, signs, hours], {
      accept: [],
      reject: ['5a000000-0000-4000-8000-000000000103'],
    });
    await addComment(page, id, {
      body: paragraph('Also for letters?'),
      anchor: { kind: 'proposal', proposal_id: '5a000000-0000-4000-8000-000000000101' },
    });
    await page.goto(`/pages/${id}/edit?panel=proposals`);
    await expect(panel.locator('.proposal-row')).toHaveCount(2);
    await expect(panel.getByRole('button', { name: '1 comment' })).toBeVisible();
    await fixTimes(page);
    await picture(page, 'editor-proposals-panel');
    await checkAccessibility(page);
    await panel.locator('.history-entry').filter({ hasText: 'opens at eight' }).click();
    await expect(page.getByRole('toolbar', { name: 'Proposal' })).toBeVisible();
    await picture(page, 'editor-proposal-card');
    await panel.getByRole('button', { name: '1 comment' }).click();
    await expect(panel.getByText('Also for letters?')).toBeVisible();
    await fixTimes(page);
    await picture(page, 'editor-proposal-comments');
    await checkAccessibility(page);
    await panel.getByRole('button', { name: 'Back to all proposals' }).click();
    await panel.getByRole('tab', { name: 'Decided' }).click();
    await expect(panel.getByText('Rejected by', { exact: false })).toBeVisible();
    await fixTimes(page);
    await picture(page, 'editor-proposals-decided');
    await checkAccessibility(page);
    await page.context().close();

    const dark = await newReaderPage(browser, 'dark');
    await dark.setViewportSize(NARROW_SCREEN);
    await dark.goto(`/pages/${id}/edit?panel=proposals`);
    await expect(dark.locator('.proposal-row')).toHaveCount(2);
    await fixTimes(dark);
    await picture(dark, 'editor-proposals-panel-narrow-dark');
    await dark.context().close();

    const setup = await (
      await browser.newContext({ baseURL: 'http://localhost:8080', viewport: { width: 1280, height: 720 } })
    ).newPage();
    await login(setup, ADMIN.email, ADMIN.password);
    await setup.goto('/spaces/HANDBOOK/settings?section=statuses');
    const starts = setup.getByRole('region', { name: 'Proposals' });
    await expect(starts.getByRole('switch', { name: 'Edits start as proposals' })).toBeVisible();
    await starts.scrollIntoViewIfNeeded();
    await picture(setup, 'space-settings-proposals');
    await setup.context().close();
    await api.delete(`/api/v1/pages/${id}`);
    await close();
  });

  test('a folder with its pages, dark', async ({ browser }) => {
    const page = await newReaderPage(browser, 'dark');
    const space = (await (await page.request.get('/api/v1/space-keys/HANDBOOK')).json()) as {
      id: string;
      home_page_id: string;
    };
    const folder = await publishedPage(page, space.id, 'Policies', 'x', space.home_page_id);
    await publishedPage(page, space.id, 'Travel', 'x', folder);
    const turned = await page.request.post(`/api/v1/pages/${folder}/kind`, { data: { kind: 'folder' } });
    expect(turned.ok(), await turned.text()).toBeTruthy();
    await page.goto(`/pages/${folder}`);
    await expect(page.getByRole('heading', { name: 'Child pages' })).toBeVisible();
    await picture(page, 'folder');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('search with its filters', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/search?q=first');
    await expect(page.getByRole('link', { name: 'Your first week' }).first()).toBeVisible();
    await picture(page, 'search-filters');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('a search that found nothing', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/search?q=handbok+label:nowhere');
    await expect(page.getByRole('heading', { name: 'No pages found for “handbok”' })).toBeVisible();
    await picture(page, 'search-empty');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('the People tab of a search', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/search?q=vis&tab=people');
    await expect(page.locator('.results').getByRole('link', { name: READER.name })).toBeVisible();
    await picture(page, 'search-people');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('the Spaces tab of a search', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/search?q=handbook&tab=spaces');
    await expect(page.locator('.results').getByRole('link', { name: 'Engineering Handbook' })).toBeVisible();
    await picture(page, 'search-spaces');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('another tab of a search that found nothing', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto('/search?q=zebracrossing&tab=spaces');
    await expect(page.getByRole('heading', { name: 'No spaces found for “zebracrossing”' })).toBeVisible();
    await picture(page, 'search-tab-empty');
    await checkAccessibility(page);
    await page.context().close();
  });

  // Last, because from here on the bell of the reader shows a number.
  test.describe('working together', () => {
    const QUOTE = 'the kitchen rota';
    let agreementsId = '';

    test.beforeAll(async ({ browser }) => {
      const setup = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
      await login(setup, ADMIN.email, ADMIN.password);
      agreementsId = await publishedPage(setup, spaceId, 'Team agreements', 'x');
      const published = await setup.request.post(`/api/v1/pages/${agreementsId}/publish`, {
        data: { title: 'Team agreements', base_version: 1, document: documentWithTask(readerId) },
      });
      expect(published.ok(), await published.text()).toBeTruthy();
      // The task reaches the reader through the outbox, on its own time, while a share is made
      // inside its own request. The task must be there before anything is shared, so that the
      // list has the same order in every run: the share, then the task. Waiting for a number on
      // the bell is not enough, because the proposal of a template in an earlier test has put
      // that number at 1 already.
      const reader = await newReaderPage(browser, 'light');
      await expect
        .poll(
          async () => {
            const res = await reader.request.get('/api/v1/me/notifications?limit=50');
            const { notifications } = (await res.json()) as {
              notifications: { type: string; page_id: string }[];
            };
            return notifications.some((n) => n.type === 'task_assigned' && n.page_id === agreementsId);
          },
          { timeout: 20_000 },
        )
        .toBe(true);
      await reader.context().close();
      const text = `We keep ${QUOTE} up to date.`;
      await addComment(setup, agreementsId, {
        body: asDocument('Could we also agree on the coffee machine?'),
      });
      await addComment(setup, agreementsId, {
        body: asDocument('This rota is out of date.'),
        anchor: {
          kind: 'text',
          exact: QUOTE,
          prefix: 'We keep ',
          suffix: ' up to date.',
          offset: text.indexOf(QUOTE),
          version: 2,
        },
      });
      const reacted = await setup.request.put(
        `/api/v1/pages/${agreementsId}/reactions/${encodeURIComponent('🎉')}`,
      );
      expect(reacted.ok(), await reacted.text()).toBeTruthy();
      const shared = await setup.request.post(`/api/v1/pages/${agreementsId}/share`, {
        data: {
          people: [{ type: 'user', id: readerId }],
          message: 'Please read this before Monday.',
          notify: true,
        },
      });
      expect(shared.ok(), await shared.text()).toBeTruthy();
      await setup.context().close();
    });

    test('the Tasks tab of a search', async ({ browser }) => {
      const page = await newReaderPage(browser, 'light');
      await page.goto('/search?q=dishwasher&tab=tasks');
      await expect(page.locator('.results mark')).toHaveText('dishwasher');
      // Notifications of this set-up may still arrive: the number on the bell is not the point.
      await picture(page, 'search-tasks', [page.locator('.bell-number')]);
      await checkAccessibility(page);
      await page.context().close();
    });

    test('NotificationsView: all notifications', async ({ browser }) => {
      const page = await newReaderPage(browser, 'light');
      await expect
        .poll(
          async () => {
            const res = await page.request.get('/api/v1/me/notifications/count');
            return ((await res.json()) as { unread: number }).unread;
          },
          { timeout: 20_000 },
        )
        .toBeGreaterThan(1);
      await page.goto('/notifications');
      await expect(page.getByText('Please read this before Monday.')).toBeVisible();
      // The three notifications arrive one by one, and a time's width would move the rows.
      await expect(page.getByText(/asks you to approve the template/)).toBeVisible({ timeout: 20_000 });
      await fixText(page.locator('main time'), 'a while ago');
      await picture(page, 'notifications', [page.locator('time')]);
      await checkAccessibility(page);
      await page.context().close();
    });

    test('the bell with its panel', async ({ browser }) => {
      const page = await newReaderPage(browser, 'light');
      await page.goto('/');
      await page.getByRole('button', { name: /^Notifications, \d+ unread$/ }).click();
      const panel = page.getByRole('region', { name: 'Notifications' });
      await expect(panel.getByText('Please read this before Monday.')).toBeVisible();
      await fixStartTimes(page);
      await expect(page.getByRole('button', { name: /^Notifications/ })).toHaveAttribute(
        'aria-expanded',
        'true',
      );
      // The times of the cards behind the panel are fixed; masked, they would draw over it.
      await picture(page, 'bell', [panel.locator('time')]);
      await page.context().close();
    });

    for (const colorScheme of ['light', 'dark'] as const) {
      test(`comments under a page, ${colorScheme}`, async ({ browser }) => {
        const page = await newReaderPage(browser, colorScheme);
        await page.setViewportSize({ width: 1280, height: 1100 });
        await page.goto(`/pages/${agreementsId}`);
        await expect(page.getByRole('article', { name: /Comment by/ })).toBeVisible();
        await expect(page.locator('.comment-mark')).toBeVisible();
        await picture(page, `comments-${colorScheme}`, [page.locator('time')]);
        await checkAccessibility(page);
        await page.context().close();
      });
    }

    test('a thread beside the page', async ({ browser }) => {
      const page = await newReaderPage(browser, 'light');
      await page.goto(`/pages/${agreementsId}`);
      await page.locator('.comment-mark').click();
      const panel = page.getByRole('complementary', { name: 'Comments' });
      await expect(panel).toContainText('This rota is out of date.');
      await picture(page, 'thread-panel', [page.locator('time')]);
      await checkAccessibility(page);
      await page.context().close();
    });

    test('the share dialog', async ({ browser }) => {
      const page = await newReaderPage(browser, 'light');
      await page.goto(`/pages/${agreementsId}`);
      await page.getByRole('button', { name: 'Share' }).click();
      const dialog = page.getByRole('dialog', { name: 'Share this page' });
      await expect(dialog.getByText(READER.name)).toBeVisible();
      // No mask: it would lie over the dialog's own title row, and picture() fixes the date.
      await picture(page, 'share');
      await page.context().close();
    });

    test('TasksView: your tasks', async ({ browser }) => {
      const page = await newReaderPage(browser, 'light');
      await page.goto('/tasks');
      await expect(page.getByRole('link', { name: /Empty the dishwasher/ })).toBeVisible();
      await picture(page, 'tasks');
      await checkAccessibility(page);
      await page.context().close();
    });

    test('WatchingView: what you watch', async ({ browser }) => {
      const page = await newReaderPage(browser, 'light');
      const watched = await page.request.put(`/api/v1/pages/${agreementsId}/watch`);
      expect(watched.ok(), await watched.text()).toBeTruthy();
      await page.goto('/me/watching');
      await expect(page.getByRole('link', { name: 'Team agreements' })).toBeVisible();
      // Pages from earlier tests are watched by a background job, which a slow machine finishes later,
      // so the picture shows only what this test watches.
      await page.getByPlaceholder('Filter by name').fill('Team agreements');
      await expect(page.getByRole('button', { name: 'Stop watching' })).toHaveCount(1);
      // The time is aligned with the kind before it, so a minute that passes would move the kind.
      await fixText(page.locator('main time'), 'now');
      await picture(page, 'watching', [page.locator('time')]);
      await page.context().close();
    });

    test('NotificationSettingsView: notification settings', async ({ browser }) => {
      const page = await newReaderPage(browser, 'light');
      await page.goto('/me/notifications');
      await expect(page.getByRole('heading', { name: 'Quiet hours' })).toBeVisible();
      await picture(page, 'notification-settings');
      await page.context().close();
    });

    test('AccountView: notifications with a change, and the watches', async ({ browser }) => {
      const page = await newReaderPage(browser, 'light');
      await page.goto('/me/notifications');
      await page.locator('main select').first().selectOption('off');
      await expect(page.getByRole('button', { name: 'Reset changes' })).toBeEnabled();
      await picture(page, 'account-notifications-changed');
      await page.getByRole('button', { name: 'Reset changes' }).click();
      await page.goto('/me/watches');
      await page.getByPlaceholder('Filter by name').fill('Team agreements');
      await expect(page.getByRole('button', { name: 'Stop watching' })).toHaveCount(1);
      // The time is aligned with the kind before it, so a minute that passes would move the kind.
      await fixText(page.locator('main time'), 'now');
      await picture(page, 'account-watches', [page.locator('time')]);
      await page.context().close();
    });

    test('UnsubscribeView: stopping a mail', async ({ page }) => {
      await page.goto('/unsubscribe/token');
      await expect(page.getByRole('heading', { name: 'Stop this mail' })).toBeVisible();
      await picture(page, 'unsubscribe');
    });

    test.describe('insight, rules and webhooks', () => {
      let reportedPage = '';
      let ruleId = '';
      let spaceKey = '';

      async function administratorPage(browser: Browser): Promise<Page> {
        const context = await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme: 'light' });
        const page = await context.newPage();
        await login(page, ADMIN.email, ADMIN.password);
        return page;
      }

      test.beforeAll(async ({ browser }) => {
        const setup = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
        await login(setup, ADMIN.email, ADMIN.password);
        const on = await setup.request.put('/api/v1/admin/analytics', {
          data: { enabled: true, mode: 'names', retention_days: 365 },
        });
        expect(on.ok(), await on.text()).toBeTruthy();
        const space = (await (await setup.request.get(`/api/v1/spaces/${spaceId}`)).json()) as {
          key: string;
        };
        spaceKey = space.key;
        // A rule runs for every event it finds when the event is handled, which is a moment after the
        // change that made it. A rule made right after a page is published would run for that page, and
        // its list would show a Last run where the picture shows Never. This one is made first, never
        // acts, and goes once it has seen the page: the rule of the pictures is made after that.
        const barrier = await setup.request.post(`/api/v1/spaces/${spaceId}/rules`, {
          data: {
            name: 'Wait for the events',
            enabled: true,
            definition: {
              trigger: { kind: 'page.published' },
              conditions: { kind: 'title_contains', value: 'no page has this title' },
              actions: [{ type: 'add_label', label: 'new' }],
            },
          },
        });
        expect(barrier.status(), await barrier.text()).toBe(201);
        const barrierId = ((await barrier.json()) as { id: string }).id;
        reportedPage = await publishedPage(setup, spaceId, 'Coffee rota', 'x');
        const reader = await newReaderPage(browser, 'light');
        const viewed = await reader.request.post(`/api/v1/pages/${reportedPage}/views`, { data: {} });
        expect(viewed.ok(), await viewed.text()).toBeTruthy();
        await reader.context().close();
        await expect
          .poll(
            async () => {
              const res = await setup.request.get(`/api/v1/spaces/${spaceId}/runs`);
              const { runs } = (await res.json()) as {
                runs: { rule_id: string; page_id?: string; finished_at: string | null }[];
              };
              return runs.some(
                (run) =>
                  run.rule_id === barrierId && run.page_id === reportedPage && run.finished_at !== null,
              );
            },
            { timeout: 30_000 },
          )
          .toBe(true);
        const gone = await setup.request.delete(`/api/v1/rules/${barrierId}`);
        expect(gone.ok(), await gone.text()).toBeTruthy();
        const made = await setup.request.post(`/api/v1/spaces/${spaceId}/rules`, {
          data: {
            name: 'Label new pages',
            enabled: true,
            definition: {
              trigger: { kind: 'page.published' },
              actions: [{ type: 'add_label', label: 'new' }],
            },
          },
        });
        expect(made.status(), await made.text()).toBe(201);
        ruleId = ((await made.json()) as { id: string }).id;
        await setup.context().close();
      });

      test('PageInsightsView: what a page did', async ({ browser }) => {
        const page = await newReaderPage(browser, 'light');
        await page.goto(`/pages/${reportedPage}/insights`);
        await expect(page.getByRole('heading', { name: 'Page insights' })).toBeVisible();
        await expect(page.getByRole('heading', { name: 'Readers', exact: true })).toBeVisible();
        await picture(page, 'page-insights', [page.locator('.chart'), page.locator('table')]);
        await checkAccessibility(page);
        await page.context().close();
      });

      test('SpaceInsightsView: what a space did', async ({ browser }) => {
        const page = await newReaderPage(browser, 'light');
        await page.goto(`/spaces/${spaceKey}/insights`);
        await expect(page.getByRole('heading', { name: 'Most viewed' })).toBeVisible();
        await expect(page.getByRole('columnheader', { name: 'Views' }).first()).toBeVisible();
        await picture(page, 'space-insights', [page.locator('table')]);
        await checkAccessibility(page);
        await page.context().close();
      });

      test('RulesView: the rules of a space', async ({ browser }) => {
        const page = await newReaderPage(browser, 'light');
        await page.goto(`/spaces/${spaceKey}/settings/automation`);
        await expect(page.getByRole('link', { name: 'Label new pages' })).toBeVisible();
        // The width of the time in Changed moves the columns of the table.
        await fixText(page.locator('main time'), 'now');
        await picture(page, 'rules', [page.locator('time')]);
        await checkAccessibility(page);
        await page.context().close();
      });

      // The text comes from here, so no page is left for the other pictures.
      test('TimelineChart: a plan on a wide page, a phone and from right to left', async ({ browser }) => {
        const items = [
          'Bike | Cargo rack | 2026-12-08 | 2027-02-01',
          'Bike | Smaller frame size | 2027-01-17 | 2027-04-17',
          'Light | Brighter rear light | 2026-11-13 | 2027-01-07',
          'Light | Brake light | 2027-01-12 | 2027-03-18',
          'Care | Spare parts shop | 2027-01-27 | 2027-04-27',
          'Care | Open day | 2027-04-20',
        ];
        const text = {
          type: 'doc',
          content: [
            words('What we work on.'),
            { type: 'dynamic', attrs: { kind: 'timeline', settings: { items } } },
          ],
        };
        for (const [name, theme, size, dir] of [
          ['wide-light', 'light', { width: 2200, height: 900 }, 'ltr'],
          ['wide-dark', 'dark', { width: 2200, height: 900 }, 'ltr'],
          ['narrow', 'light', NARROW_SCREEN, 'ltr'],
          ['rtl', 'light', { width: 1280, height: 900 }, 'rtl'],
        ] as const) {
          const page = await newReaderPage(browser, theme);
          await page.setViewportSize(size);
          await page.addInitScript((direction) => {
            document.addEventListener('DOMContentLoaded', () =>
              document.documentElement.setAttribute('dir', direction),
            );
          }, dir);
          await page.route(new RegExp(`/api/v1/pages/${reportedPage}$`), async (route) => {
            const real = (await (await route.fetch()).json()) as Record<string, unknown>;
            return route.fulfill({ json: { ...real, document: text } });
          });
          await page.goto(`/pages/${reportedPage}`);
          await expect(page.locator('.block-timeline rect')).toHaveCount(5);
          await useFixedFont(page);
          await expect(page.locator('.prose').first()).toHaveScreenshot(`timeline-${name}.png`);
          await checkAccessibility(page);
          await page.context().close();
        }
      });

      // The text and its rules come from here, so no rule or page is left for the other pictures.
      test('RuleButton: the button for readers, and how its writer sees it', async ({ browser }) => {
        const [ready, off] = ['018f0000-0000-7000-8000-000000000001', '018f0000-0000-7000-8000-000000000002'];
        const button = (rule: string, label?: string) => ({
          type: 'dynamic',
          attrs: { kind: 'rule_button', settings: { rule, label } },
        });
        const text = {
          type: 'doc',
          content: [
            words('Is this page finished?'),
            button(ready, 'Ready for review'),
            words('Or tell the team about it:'),
            button(ready),
            button(off, 'Archive this page'),
          ],
        };
        for (const theme of ['light', 'dark'] as const) {
          const page = await newReaderPage(browser, theme);
          await page.route(new RegExp(`/api/v1/pages/${reportedPage}$`), async (route) => {
            const real = (await (await route.fetch()).json()) as Record<string, unknown>;
            return route.fulfill({ json: { ...real, document: text } });
          });
          await page.route(new RegExp(`/api/v1/pages/${reportedPage}/rules`), (route) =>
            route.fulfill({
              json: {
                rules: [{ id: ready, name: 'Ask the team for a review' }],
                off: [off],
                automation: true,
                held: false,
              },
            }),
          );
          await page.goto(`/pages/${reportedPage}`);
          await expect(page.getByRole('button', { name: 'Ready for review' })).toBeVisible();
          await expect(page.getByRole('button', { name: 'Archive this page' })).toHaveCount(0);
          await useFixedFont(page);
          await expect(page.locator('.prose').first()).toHaveScreenshot(`rule-button-${theme}.png`);
          await checkAccessibility(page);
          if (theme === 'light') {
            await page.goto(`/pages/${reportedPage}/edit`);
            await expect(page.getByText('This rule is off or paused')).toBeVisible();
            await useFixedFont(page);
            await expect(page.locator('.prose.editing')).toHaveScreenshot('rule-button-writer.png');
            await checkAccessibility(page);
          }
          await page.context().close();
        }
      });

      test('RulesView: a rule of the instance in the list of a space, only read', async ({ browser }) => {
        const admin = await administratorPage(browser);
        const made = await admin.request.post('/api/v1/admin/rules', {
          data: {
            name: 'Tidy every space',
            enabled: false,
            definition: {
              trigger: { kind: 'page.published' },
              actions: [{ type: 'add_label', label: 'tidy' }],
            },
          },
        });
        expect(made.status(), await made.text()).toBe(201);
        const instanceRuleId = ((await made.json()) as { id: string }).id;
        try {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/spaces/${spaceKey}/settings/automation`);
          await expect(page.getByText('Tidy every space', { exact: true })).toBeVisible();
          // The width of the time in Changed moves the columns of the table.
          await fixText(page.locator('main time'), 'now');
          await picture(page, 'rules-instance', [page.locator('time')]);
          await checkAccessibility(page);
          await page.context().close();
        } finally {
          await admin.request.delete(`/api/v1/rules/${instanceRuleId}`);
          await admin.context().close();
        }
      });

      // One page published after the rule exists gives the run log and the usage one run to show; the
      // pictures wait until it is done, as a run just begun has no step to show.
      test.describe('the run log, the templates and the usage', () => {
        const runCells =
          '.run-table tbody td:nth-child(2), .run-table tbody td:nth-child(3), .run-table tbody td:nth-child(6)';
        // The time, the number and the length of a run differ from one run of the pictures to the next
        // (the numbers come from one sequence), and so would the width of their columns behind the mask.
        const fixRunCells = async (page: Page, took = 6) => {
          const cell = (n: number) => page.locator(`.run-table > tbody > tr.run-row > td:nth-child(${n})`);
          await fixText(cell(2), 'Dec 1, 2026, 10:00 AM');
          await fixText(cell(3), '#1');
          await fixText(cell(took), '1 s');
        };
        // The runs of one rule have no column for the rule, so the length of a run is the fifth.
        const ruleRunCells =
          '.run-table tbody td:nth-child(2), .run-table tbody td:nth-child(3), .run-table tbody td:nth-child(5)';

        test.beforeAll(async ({ browser }) => {
          const setup = await administratorPage(browser);
          await publishedPage(setup, spaceId, 'Rota changed', 'x');
          await expect
            .poll(
              async () => {
                const res = await setup.request.get(`/api/v1/spaces/${spaceId}/runs?status=done`);
                return ((await res.json()) as { runs: unknown[] }).runs.length;
              },
              { timeout: 30_000 },
            )
            .toBeGreaterThan(0);
          await setup.context().close();
        });

        test('RulesView: the run log of a space', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/spaces/${spaceKey}/settings/automation/runs`);
          await expect(page.getByRole('link', { name: 'Label new pages' })).toBeVisible();
          await fixRunCells(page);
          await picture(page, 'automation-runs', [page.locator(runCells)]);
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RulesView: a run opened to its steps, and what the statuses mean', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/spaces/${spaceKey}/settings/automation/runs`);
          await page
            .getByRole('button', { name: /Show the steps of run/ })
            .first()
            .click();
          await expect(page.getByRole('table', { name: /Steps of run/ })).toBeVisible();
          await page.getByText('What the statuses mean').click();
          await fixRunCells(page);
          await picture(page, 'automation-run-open', [
            page.locator(runCells),
            page.locator('.run-steps-table td'),
          ]);
          await page.context().close();
        });

        test('RuleScreen: the runs of one rule', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/rules/${ruleId}/runs`);
          await expect(page.getByRole('heading', { name: 'Runs of this rule', level: 2 })).toBeVisible();
          await expect(page.getByRole('table', { name: 'Runs of this rule, newest first' })).toBeVisible();
          await fixRunCells(page, 5);
          await picture(page, 'rule-runs', [page.locator(ruleRunCells), page.locator('time')]);
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: the runs of a rule just made from a template ask for its test first', async ({
          browser,
        }) => {
          const page = await newReaderPage(browser, 'light');
          // The rule of the other pictures is on; a rule just made from a template is off.
          await page.route(`**/api/v1/rules/${ruleId}`, async (route) => {
            const real = (await (await route.fetch()).json()) as Record<string, unknown>;
            return route.fulfill({ json: { ...real, enabled: false } });
          });
          await page.goto(`/rules/${ruleId}/runs?test=1`);
          await expect(page.getByRole('button', { name: 'Test this rule' }).first()).toBeFocused();
          await fixRunCells(page, 5);
          await picture(page, 'rule-runs-test-first', [page.locator(ruleRunCells), page.locator('time')]);
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: a run of one rule opened, with the pages of a step', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/rules/${ruleId}/runs`);
          await page
            .getByRole('button', { name: /Show the steps of run/ })
            .first()
            .click();
          const steps = page.getByRole('table', { name: /Steps of run/ });
          await expect(steps).toBeVisible();
          await steps
            .getByRole('button', { name: /Show each page/ })
            .first()
            .click();
          await expect(steps.getByText('Rota changed')).toBeVisible();
          await fixRunCells(page, 5);
          // The length of the step moves the width of its column, as the length of the run does.
          await fixText(steps.locator('td:nth-child(5)'), '1 ms');
          await picture(page, 'rule-runs-open', [
            page.locator(ruleRunCells),
            page.locator('.run-steps-table td:nth-child(5)'),
            page.locator('time'),
          ]);
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RulesView: the library of templates', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/spaces/${spaceKey}/settings/automation/templates`);
          await expect(page.getByRole('heading', { name: 'Start from a template', level: 2 })).toBeVisible();
          await picture(page, 'automation-templates');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RulesView: the library of templates in the dark', async ({ browser }) => {
          const page = await newReaderPage(browser, 'dark');
          await page.goto(`/spaces/${spaceKey}/settings/automation/templates`);
          await expect(page.getByRole('heading', { name: 'Start from a template', level: 2 })).toBeVisible();
          await picture(page, 'automation-templates-dark');
          await page.context().close();
        });

        test('RulesView: the usage of the rules, with the explanation of a figure', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/spaces/${spaceKey}/settings/automation/usage`);
          await expect(page.getByRole('link', { name: 'Label new pages' })).toBeVisible();
          await page.getByRole('button', { name: 'About the steps that ran' }).focus();
          await expect(page.getByRole('tooltip')).toBeVisible();
          await picture(page, 'automation-usage', [page.locator('.tab-controls .muted')]);
          await checkAccessibility(page);
          await page.context().close();
        });

        test('AdminView: the automation of an instance', async ({ browser }) => {
          const page = await administratorPage(browser);
          await page.goto('/admin/automation');
          await expect(page.getByRole('heading', { name: 'Automation', level: 1 })).toBeVisible();
          await expect(page.getByRole('link', { name: 'Label new pages' })).toBeVisible();
          // The width of the time in Changed moves the columns of the table.
          await fixText(page.locator('main time'), 'now');
          await picture(page, 'admin-automation', [page.locator('time')]);
          await checkAccessibility(page);
          await page.context().close();
        });
      });

      test('RuleView: one rule', async ({ browser }) => {
        const page = await newReaderPage(browser, 'light');
        // The form is what an installation with the cards off shows (spec 091).
        await rulesAsTheForm(page);
        await page.goto(`/rules/${ruleId}`);
        await expect(page.getByRole('heading', { name: 'When', exact: true })).toBeVisible();
        await picture(page, 'rule', [page.locator('time')]);
        await checkAccessibility(page);
        await page.context().close();
      });

      // Rules as a chain of cards (spec 091), made by the reader, so the reader holds them.
      test.describe('rules as a chain of cards', () => {
        let chainRuleId = '';
        let warnRuleId = '';
        let groupRuleId = '';
        let valuesRuleId = '';
        let incomingRuleId = '';
        let forEachRuleId = '';
        let criteriaRuleId = '';
        let sweepRuleId = '';

        // After the picture of the list of rules above, so that picture keeps its one rule.
        test.beforeAll(async ({ browser }) => {
          const holder = await newReaderPage(browser, 'light');
          const rule = async (name: string, definition: object) => {
            const res = await holder.request.post(`/api/v1/spaces/${spaceId}/rules`, {
              data: { name, enabled: false, definition },
            });
            expect(res.status(), await res.text()).toBe(201);
            return ((await res.json()) as { id: string }).id;
          };
          chainRuleId = await rule('Review old drafts', {
            trigger: { kind: 'page.published' },
            conditions: {
              kind: 'all',
              items: [
                { kind: 'has_label', value: 'draft' },
                { kind: 'title_contains', value: 'plan' },
              ],
            },
            actions: [
              { type: 'find_pages', label: 'old', older_days: 30 },
              { type: 'add_label', label: 'review' },
              { type: 'notify', to: 'owner', text: 'Please look at {page.title}.' },
            ],
          });
          warnRuleId = await rule('Weekly label', {
            trigger: { kind: 'schedule', every: 'weekly', at: '09:00' },
            actions: [{ type: 'add_label', label: 'stale' }],
          });
          groupRuleId = await rule('Either label', {
            trigger: { kind: 'page.labelled' },
            conditions: {
              kind: 'any',
              items: [
                { kind: 'has_label', value: 'urgent' },
                { kind: 'has_label', value: 'blocker' },
              ],
            },
            actions: [{ type: 'notify', to: 'owner', text: 'A label needs you.' }],
          });
          valuesRuleId = await rule('Check the details', {
            trigger: { kind: 'page.published' },
            conditions: {
              kind: 'all',
              items: [
                { kind: 'compare', first: '{page.title}', compare: 'matches_pattern', second: 'Plan [0-9]+' },
                {
                  kind: 'page',
                  criteria: [
                    { field: 'label', compare: 'not_equals', value: 'archive' },
                    { field: 'owner', people: [readerId] },
                    { field: 'changed', compare: 'less', value: '2026-01-01' },
                  ],
                },
                { kind: 'person', who: 'actor', people: [readerId] },
                { kind: 'query', language: 'search', value: 'label:review AND NOT draft' },
              ],
            },
            actions: [{ type: 'notify', to: 'owner', text: 'Please look at {page.title}.' }],
          });
          incomingRuleId = await rule('Take in a call', {
            trigger: { kind: 'incoming' },
            actions: [{ type: 'find_pages' }, { type: 'add_label', label: 'called' }],
          });
          // A trigger that gives a page, so the step after the arm fits it and the picture shows no problem.
          forEachRuleId = await rule('Tidy old pages', {
            trigger: { kind: 'page.published' },
            actions: [
              {
                type: 'for_each',
                set: { kind: 'inactive', months: 6 },
                when: { kind: 'has_label', value: 'draft' },
                steps: [
                  { type: 'add_label', label: 'stale' },
                  { type: 'notify', to: 'owner', text: 'Please look at {page.title}.' },
                ],
              },
              { type: 'add_label', label: 'tidied' },
            ],
          });
          criteriaRuleId = await rule('Pages of leavers', {
            trigger: { kind: 'schedule', every: 'weekly', at: '07:00' },
            actions: [
              {
                type: 'for_each',
                set: {
                  kind: 'criteria',
                  criteria: [{ kind: 'owner_disabled' }, { kind: 'label', value: 'old' }],
                },
                steps: [{ type: 'add_label', label: 'orphan' }],
              },
            ],
          });
          // A sweep over every page of the space (spec 121, wave AU13).
          sweepRuleId = await rule('Archive what is marked', {
            trigger: { kind: 'schedule', every: 'daily', at: '02:00' },
            actions: [
              {
                type: 'for_each',
                set: { kind: 'scope', of: 'space' },
                when: { kind: 'has_label', value: 'archive' },
                steps: [{ type: 'archive' }],
              },
            ],
          });
          await holder.context().close();
        });

        /** Opens a rule as cards, once its check has named and judged its steps. */
        async function openRule(page: Page, id: string, settled: RegExp) {
          await page.goto(`/rules/${id}`);
          await expect(
            page.getByRole('list', { name: 'Steps of the rule' }).getByRole('button', { name: settled }),
          ).toBeVisible();
        }

        test('NewRuleChainView: a new rule with its trigger to choose', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/spaces/${spaceKey}/settings/automation/new`);
          await expect(page.getByRole('heading', { name: 'When does this rule run?' })).toBeFocused();
          await picture(page, 'rule-chain-new');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('NewRuleChainView: a template with dangerous steps says so before it is saved', async ({
          browser,
        }) => {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/spaces/${spaceKey}/settings/automation/new?template=archiveInactive`);
          await expect(page.getByText(/^This rule has steps that change or send things\./)).toBeVisible();
          await picture(page, 'rule-chain-template-dangerous');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('NewRuleChainView: the add menu beside a placeholder', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/spaces/${spaceKey}/settings/automation/new`);
          await page
            .getByRole('region', { name: 'Suggestions' })
            .getByRole('button', { name: 'Page published' })
            .click();
          await page.getByRole('button', { name: 'Add a step after step 1' }).click();
          await page.getByRole('menuitem', { name: 'Condition' }).click();
          await expect(page.getByRole('heading', { name: 'What does this condition check?' })).toBeFocused();
          await page.getByRole('button', { name: 'Add a step after step 1' }).click();
          await expect(page.getByRole('menuitem', { name: 'Condition' })).toBeVisible();
          await picture(page, 'rule-chain-add');
          await page.context().close();
        });

        test('RuleScreen: a saved rule, its summary and details', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, chainRuleId, /Tells the owner: Please look at/);
          await picture(page, 'rule-chain');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: the settings of a saved rule', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, chainRuleId, /Tells the owner: Please look at/);
          await page.getByRole('tab', { name: 'Settings' }).click();
          await expect(page.getByRole('heading', { name: 'Settings', level: 2 })).toBeVisible();
          await picture(page, 'rule-settings');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: the settings of a rule that takes calls from outside', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await page.goto(`/rules/${incomingRuleId}/settings`);
          await expect(page.getByRole('heading', { name: 'Incoming webhook' })).toBeVisible();
          await picture(page, 'rule-settings-incoming');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: a signed incoming address, its secret shown once, then the address', async ({
          browser,
        }) => {
          const page = await newReaderPage(browser, 'light');
          // A rule of its own, so the picture above and a second try never see a signed address.
          const res = await page.request.post(`/api/v1/spaces/${spaceId}/rules`, {
            data: {
              name: 'Take in a signed call',
              enabled: false,
              definition: {
                trigger: { kind: 'incoming' },
                actions: [{ type: 'find_pages' }, { type: 'add_label', label: 'called' }],
              },
            },
          });
          expect(res.status(), await res.text()).toBe(201);
          const signedRuleId = ((await res.json()) as { id: string }).id;
          await page.goto(`/rules/${signedRuleId}/settings`);
          await page.getByRole('button', { name: 'Make a signed address' }).click();
          const shown = page.getByRole('dialog', { name: 'The address and secret of this webhook' });
          await expect(shown.getByText(/^whsec_/)).toBeVisible();
          // The address and secret differ on every run, so the picture hides them.
          await picture(page, 'rule-hook-secret', [shown.locator('code')]);
          await checkAccessibility(page);
          // The close icon in the head and the Close button at the foot share a name; this is the foot.
          await shown.getByRole('button', { name: 'Close' }).last().click();
          await expect(page.getByRole('button', { name: 'Make a new secret' })).toBeVisible();
          // The address sits at the end of the settings, and picture() centres the sticky entry of the
          // settings sidebar, which moves the page and cuts the section off; the section alone is
          // pictured instead.
          const signedSection = page.locator('section.rule-settings > section', {
            has: page.getByRole('heading', { name: 'Incoming webhook' }),
          });
          await useFixedFont(page);
          await page.evaluate(() => document.fonts.ready);
          await expect(signedSection).toHaveScreenshot('rule-settings-incoming-signed.png', {
            mask: [signedSection.locator('code')],
          });
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: the question before someone else takes a rule over, with its reason', async ({
          browser,
        }) => {
          const page = await newReaderPage(browser, 'light');
          // The reader holds this rule, so the page is shown as if somebody else did.
          await page.route(`**/api/v1/rules/${chainRuleId}`, async (route) => {
            if (route.request().method() !== 'GET') return route.continue();
            const real = (await (await route.fetch()).json()) as Record<string, unknown>;
            return route.fulfill({
              json: { ...real, you_hold: false, you_may_change: false, owner_name: 'Sam Holder' },
            });
          });
          await openRule(page, chainRuleId, /Tells the owner: Please look at/);
          await page.getByRole('button', { name: 'More', exact: true }).click();
          await page.getByRole('menuitem', { name: 'Take over' }).click();
          const dialog = page.getByRole('dialog', { name: 'Take over this rule?' });
          await expect(dialog).toBeVisible();
          await dialog.getByRole('textbox').fill('The owner is on leave until January.');
          await picture(page, 'rule-take-over');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: a step with a missing value and the value picker', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, chainRuleId, /Tells the owner: Please look at/);
          await page.getByRole('button', { name: /^Then: Notify/ }).click();
          await page.getByRole('textbox', { name: 'Text * (required)' }).fill('');
          await expect(page.getByText('Write the text.').first()).toBeVisible();
          await page.getByRole('button', { name: 'Put a value into Text' }).click();
          await expect(page.getByRole('button', { name: /The title of the page found/ })).toBeVisible();
          await picture(page, 'rule-chain-step');
          await page.context().close();
        });

        // The picker of values (spec 121): narrowed by a search and a kind, and in the dark.
        test('RuleScreen: the value picker narrowed by a search and a kind', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, chainRuleId, /Tells the owner: Please look at/);
          await page.getByRole('button', { name: /^Then: Notify/ }).click();
          await page.getByRole('button', { name: 'Put a value into Text' }).click();
          const values = page.getByRole('region', { name: 'Put a value into Text' });
          await expect(values.getByRole('group', { name: 'Step 1: Find pages' })).toBeVisible();
          await values.getByRole('button', { name: 'Page', exact: true }).click();
          await values.getByRole('searchbox', { name: 'Search the values' }).fill('title');
          await expect(values.getByRole('button', { name: /The title of the page found/ })).toBeVisible();
          await expect(values.getByRole('button', { name: /The name of the space/ })).toHaveCount(0);
          await picture(page, 'rule-chain-values');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: the value picker in the dark and right to left', async ({ browser }) => {
          const dark = await newReaderPage(browser, 'dark');
          await openRule(dark, chainRuleId, /Tells the owner: Please look at/);
          await dark.getByRole('button', { name: /^Then: Notify/ }).click();
          await dark.getByRole('button', { name: 'Put a value into Text' }).click();
          await expect(dark.getByRole('button', { name: /The title of the page found/ })).toBeVisible();
          await picture(dark, 'rule-chain-values-dark');
          await dark.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
          await picture(dark, 'rule-chain-values-rtl');
          await dark.context().close();
        });

        test('RuleScreen: a value that does not exist is a problem beside its field', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, chainRuleId, /Tells the owner: Please look at/);
          await page.getByRole('button', { name: /^Then: Notify/ }).click();
          await page.getByRole('textbox', { name: 'Text * (required)' }).fill('Please look at {page.titel}.');
          await expect(page.getByText('The value {page.titel} does not exist.').first()).toBeVisible();
          await picture(page, 'rule-chain-value-problem');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: a step that may not fit its trigger', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, warnRuleId, /^Then: Add a label.*1 problem/);
          await page.getByRole('button', { name: /^Then: Add a label/ }).click();
          await expect(page.getByText('This step may not fit its trigger')).toBeVisible();
          await picture(page, 'rule-chain-warning');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: a group of conditions as criteria rows', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, groupRuleId, /If any of 2 conditions holds/);
          await page.getByRole('button', { name: /^If: Any of several/ }).click();
          await expect(page.getByRole('button', { name: 'Any of these' })).toHaveAttribute(
            'aria-pressed',
            'true',
          );
          await picture(page, 'rule-chain-group');
          await checkAccessibility(page);
          await page.context().close();
        });

        // A For each step (spec 121, wave AU5): its arm, its set, its rows of criteria, and a card dragged into the arm.
        test('RuleScreen: a For each step with its arm', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, forEachRuleId, /^For each: Pages not changed for a while/);
          await picture(page, 'rule-chain-for-each');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: the set of a For each step', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, forEachRuleId, /^For each: Pages not changed for a while/);
          await page.getByRole('button', { name: /^For each: Pages not changed for a while/ }).click();
          await expect(page.getByLabel('Not changed for * (required)')).toBeVisible();
          await picture(page, 'rule-chain-for-each-set');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: the rows of criteria of a For each step', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, criteriaRuleId, /^For each: Pages that meet criteria/);
          await page.getByRole('button', { name: /^For each: Pages that meet criteria/ }).click();
          await expect(page.getByLabel('Add a row')).toBeVisible();
          await picture(page, 'rule-chain-for-each-criteria');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: a For each step over every page of the space', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, sweepRuleId, /^For each: /);
          await page.getByRole('button', { name: /^For each: / }).click();
          await expect(
            page.getByText(/^A step over a scope goes through its pages in batches of 100/),
          ).toBeVisible();
          await picture(page, 'rule-chain-for-each-scope');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: a step dragged into the arm of a For each step', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, forEachRuleId, /^For each: Pages not changed for a while/);
          // The window is short: the last step is brought into view first, with the arm above it.
          await page.getByRole('button', { name: /^Then: Add a label.*tidied/ }).scrollIntoViewIfNeeded();
          const lifted = await page.getByRole('button', { name: /^Then: Add a label.*tidied/ }).boundingBox();
          const inner = await page
            .getByRole('button', { name: /^Inside the For each step\. Then: Notify/ })
            .boundingBox();
          if (!lifted || !inner) throw new Error('The cards are not on the screen');
          const x = inner.x + inner.width / 2;
          await page.mouse.move(lifted.x + lifted.width / 2, lifted.y + lifted.height / 2);
          await page.mouse.down();
          await page.mouse.move(lifted.x + lifted.width / 2, lifted.y + lifted.height / 2 - 12, { steps: 3 });
          await page.mouse.move(x, inner.y + inner.height * 0.9, { steps: 8 });
          await expect(page.locator('.chain-step.drop-in-arm')).toHaveCount(1);
          await picture(page, 'rule-chain-for-each-drag');
          await page.keyboard.press('Escape');
          await page.mouse.up();
          await page.context().close();
        });

        test('RuleScreen: a For each step in the dark and right to left', async ({ browser }) => {
          const dark = await newReaderPage(browser, 'dark');
          await openRule(dark, forEachRuleId, /^For each: Pages not changed for a while/);
          await picture(dark, 'rule-chain-for-each-dark');
          await dark.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
          await picture(dark, 'rule-chain-for-each-rtl');
          await dark.context().close();
        });

        test('RuleScreen: a step dragged, with the line where it will land', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, chainRuleId, /Tells the owner: Please look at/);
          // The window is short: the last step is brought into view first, and the two that matter are above it.
          await page.getByRole('button', { name: /^Then: Notify/ }).scrollIntoViewIfNeeded();
          const lifted = await page.getByRole('button', { name: /^Then: Add a label/ }).boundingBox();
          const above = await page.getByRole('button', { name: /^Then: Find pages/ }).boundingBox();
          if (!lifted || !above) throw new Error('The cards are not on the screen');
          const x = lifted.x + lifted.width / 2;
          await page.mouse.move(x, lifted.y + lifted.height / 2);
          await page.mouse.down();
          await page.mouse.move(x, lifted.y + lifted.height / 2 + 12, { steps: 3 });
          await page.mouse.move(x, above.y + above.height * 0.2, { steps: 8 });
          await expect(page.locator('.chain-step.drop-before')).toHaveCount(1);
          await picture(page, 'rule-chain-drag');
          await page.keyboard.press('Escape');
          await page.mouse.up();
          await page.context().close();
        });

        test('RuleScreen: the menu of a step, and the canvas zoomed out', async ({ browser }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, chainRuleId, /Tells the owner: Please look at/);
          for (let i = 0; i < 4; i++) await page.getByRole('button', { name: 'Zoom out' }).click();
          await expect(page.getByText('60%')).toBeVisible();
          await picture(page, 'rule-chain-zoomed');
          await page.getByRole('button', { name: /^Then: Add a label/ }).click({ button: 'right' });
          await expect(page.getByRole('menu', { name: 'Menu of Add a label' })).toBeVisible();
          await picture(page, 'rule-chain-menu');
          await page.context().close();
        });

        test('RuleScreen: the conditions that compare, look at a page, a person and a search', async ({
          browser,
        }) => {
          const page = await newReaderPage(browser, 'light');
          await openRule(page, valuesRuleId, /^If: A search/);
          await picture(page, 'rule-chain-conditions');
          await checkAccessibility(page);
          await page.getByRole('button', { name: /^If: Details of the page/ }).click();
          await expect(page.getByRole('heading', { name: 'Details of the page' })).toBeVisible();
          await picture(page, 'rule-chain-page-condition');
          await checkAccessibility(page);
          await page.getByRole('button', { name: /^If: Compare values/ }).click();
          await picture(page, 'rule-chain-compare-condition');
          await page.getByRole('button', { name: /^If: A search/ }).click();
          await picture(page, 'rule-chain-query-condition');
          await page.context().close();
        });

        test('RuleScreen: dark, narrow and right to left', async ({ browser }) => {
          const dark = await newReaderPage(browser, 'dark');
          await openRule(dark, chainRuleId, /Tells the owner: Please look at/);
          await picture(dark, 'rule-chain-dark');
          await dark.context().close();
          const page = await newReaderPage(browser, 'light');
          await page.setViewportSize(NARROW_SCREEN);
          await openRule(page, chainRuleId, /Tells the owner: Please look at/);
          // On a narrow screen the settings sidebar comes first; the picture is of the rule under it.
          await useFixedFont(page);
          await page.evaluate(() => document.fonts.ready);
          await expect(page.locator('.rule-screen')).toHaveScreenshot('rule-chain-narrow.png');
          await page.setViewportSize({ width: 1280, height: 800 });
          await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
          await picture(page, 'rule-chain-rtl');
          await page.context().close();
        });

        // Dangerous steps (spec 121, wave AU8): said in words on the card, in the list of actions,
        // and in the dialog that asks the holder to try the rule and confirm before it goes on.
        async function dangerousRule(page: Page, name: string): Promise<string> {
          const res = await page.request.post(`/api/v1/spaces/${spaceId}/rules`, {
            data: {
              name,
              enabled: false,
              definition: {
                trigger: { kind: 'manual' },
                actions: [{ type: 'add_label', label: 'old' }, { type: 'archive' }],
              },
            },
          });
          expect(res.status(), await res.text()).toBe(201);
          return ((await res.json()) as { id: string }).id;
        }

        test('RuleScreen: a dangerous step, in words on its card and in the list of actions', async ({
          browser,
        }) => {
          const page = await newReaderPage(browser, 'light');
          const id = await dangerousRule(page, 'Archive old drafts');
          await openRule(page, id, /^Then: Archive the page.*Dangerous/);
          await page.getByRole('button', { name: /^Then: Archive the page/ }).click();
          await expect(page.getByText('This step is dangerous', { exact: true })).toBeVisible();
          await picture(page, 'rule-chain-dangerous');
          await checkAccessibility(page);
          await page.getByRole('button', { name: 'Back', exact: true }).click();
          await expect(page.getByRole('button', { name: /^Archive the page.*Dangerous/ })).toBeVisible();
          await picture(page, 'rule-chain-actions');
          await checkAccessibility(page);
          await page.context().close();
        });

        test('RuleScreen: switching on a rule with a dangerous step, before and after the try', async ({
          browser,
        }) => {
          const page = await newReaderPage(browser, 'light');
          const id = await dangerousRule(page, 'Archive old pages');
          await openRule(page, id, /^Then: Archive the page/);
          await page.getByRole('button', { name: 'Save and switch on' }).click();
          const dialog = page.getByRole('dialog', { name: 'Switch on Archive old pages?' });
          await expect(dialog).toBeVisible();
          await picture(page, 'rule-switch-on');
          await checkAccessibility(page);
          await dialog.getByRole('searchbox', { name: 'A page to try the rule on' }).fill('Coffee rota');
          await dialog
            .getByRole('button', { name: /Coffee rota/ })
            .first()
            .click();
          await dialog.getByRole('button', { name: 'Try the rule' }).click();
          await expect(dialog.getByText('would touch 1 page')).toBeVisible();
          await picture(page, 'rule-switch-on-tried');
          await checkAccessibility(page);
          await page.context().close();
        });

        // A rule that someone else changed asks its holder to look at its steps before it goes on
        // (spec 121, D134). The change itself is shown as if made, so that no notice for the reader
        // alters the bell of the pictures that follow; rule-chain.spec.ts makes it for real.
        test('RuleScreen: switching on a rule someone else changed, with its steps to look at', async ({
          browser,
        }) => {
          const page = await newReaderPage(browser, 'light');
          const made = await page.request.post(`/api/v1/spaces/${spaceId}/rules`, {
            data: {
              name: 'Tidy new pages',
              enabled: false,
              definition: {
                trigger: { kind: 'manual' },
                actions: [
                  { type: 'add_label', label: 'new' },
                  { type: 'rename', title: 'Seen: {page.title}' },
                ],
              },
            },
          });
          expect(made.status(), await made.text()).toBe(201);
          const id = ((await made.json()) as { id: string }).id;
          await page.route(`**/api/v1/rules/${id}`, async (route) => {
            const wantsOn = route.request().method() === 'PUT' && route.request().postDataJSON().enabled;
            if (wantsOn) {
              return route.fulfill({
                status: 409,
                json: { error: { code: 'rule_needs_review', message: 'Someone else changed this rule.' } },
              });
            }
            const real = (await (await route.fetch()).json()) as Record<string, unknown>;
            return route.fulfill({ json: { ...real, changed_by_other_at: '2026-11-01T10:00:00Z' } });
          });
          await openRule(page, id, /^Then: Rename the page/);
          await page.getByRole('button', { name: 'Save and switch on' }).click();
          const dialog = page.getByRole('dialog', { name: 'Switch on Tidy new pages?' });
          await expect(dialog.getByText('Someone else changed this rule')).toBeVisible();
          await picture(page, 'rule-switch-on-changed', [page.locator('.bell-number')]);
          await checkAccessibility(page);
          await page.context().close();
        });
      });
      test('WebhooksView: the webhooks of a space', async ({ browser }) => {
        const page = await newReaderPage(browser, 'light');
        await page.goto(`/spaces/${spaceKey}/settings/webhooks`);
        await expect(page.getByRole('heading', { name: 'New webhook' })).toBeVisible();
        await picture(page, 'webhooks');
        await checkAccessibility(page);
        await page.context().close();
      });

      test('administration: analytics and outgoing calls', async ({ browser }) => {
        const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
        const page = await context.newPage();
        await login(page, ADMIN.email, ADMIN.password);
        await page.goto('/admin/analytics');
        await expect(page.getByLabel('What is kept')).toBeVisible();
        await picture(page, 'admin-analytics');
        await checkAccessibility(page);
        await page.goto('/admin/outgoing');
        await expect(page.getByLabel('Host')).toBeVisible();
        await picture(page, 'admin-outgoing');
        await checkAccessibility(page);
        await page.goto('/admin/assistants');
        await expect(page.getByRole('radio', { name: /Everything their token allows/ })).toBeChecked();
        // The app of the consent picture is listed with a client id and a day of its own in every run.
        await expect(page.getByText('Desk assistant')).toBeVisible();
        await fixText(page.locator('td code'), 'client-id-of-the-app');
        await fixText(page.getByRole('table').first().locator('tbody td:nth-child(3)'), 'Nov 1, 2026');
        await picture(page, 'admin-assistants');
        await checkAccessibility(page);
        await page.goto('/admin/insights');
        await expect(page.getByRole('heading', { name: 'What people search for' })).toBeVisible();
        await picture(page, 'admin-insights');
        await checkAccessibility(page);
        const off = await page.request.put('/api/v1/admin/analytics', {
          data: { enabled: false, mode: 'counts', retention_days: 365 },
        });
        expect(off.ok(), await off.text()).toBeTruthy();
        await context.close();
      });

      test('administration: turning on names asks first (SEC-931)', async ({ browser }) => {
        const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
        const page = await context.newPage();
        await login(page, ADMIN.email, ADMIN.password);
        const counts = await page.request.put('/api/v1/admin/analytics', {
          data: { enabled: true, mode: 'counts', retention_days: 365 },
        });
        expect(counts.ok(), await counts.text()).toBeTruthy();
        await page.goto('/admin/analytics');
        await page.getByLabel('What is kept').selectOption('names');
        await page.getByRole('button', { name: 'Save' }).click();
        await expect(page.getByRole('dialog')).toContainText('works council');
        await picture(page, 'admin-analytics-names');
        await checkAccessibility(page);
        await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click();
        const off = await page.request.put('/api/v1/admin/analytics', {
          data: { enabled: false, mode: 'counts', retention_days: 365 },
        });
        expect(off.ok(), await off.text()).toBeTruthy();
        await context.close();
      });
    });
  });

  test('ExportView: a finished export, and the dialog', async ({ browser }) => {
    const page = await newReaderPage(browser, 'light');
    await page.goto(`/pages/${pageId}`);
    await pageMenu(page, 'Export', 'Plain text');
    await expect(page.getByRole('dialog', { name: 'Export' })).toBeVisible();
    await picture(page, 'export-dialog');
    const run = await page.request.post('/api/v1/exports', {
      data: { space_id: spaceId, format: 'text', page_ids: [pageId] },
    });
    const { id } = (await run.json()) as { id: string };
    await page.goto(`/exports/${id}`);
    await expect(page.getByRole('link', { name: 'Download' })).toBeVisible();
    // The notification of this very export can come in at any moment.
    await picture(page, 'export-view', [page.locator('.bell-number')]);
    await page.context().close();
  });
});

// Last in this file, so the long names below show in no other picture.
test.describe('the settings area at the widths of a laptop', () => {
  test.describe.configure({ mode: 'serial' });
  // An address with no hyphen, as many are, cannot wrap, so it makes the table of people wide.
  const LONG_EMAIL = 'johannavandersteenhovendegroot@facilitiesandprocurementexampleholding.com';
  const LAPTOP = { width: 1150, height: 900 };
  // A wide screen as well: there a centred area leaves an empty band beside the sidebar.
  const WIDTHS = [1024, 1150, 1280, 1600];
  const SCREENS = [
    '/admin/users',
    '/admin/spaces',
    '/admin/groups',
    '/admin/audit',
    '/admin/system',
    '/spaces/HANDBOOK/settings?section=people',
  ];

  test.beforeAll(async ({ browser }) => {
    const { api, close } = await adminRequest(browser);
    const made = [
      await api.post('/api/v1/admin/users', {
        data: {
          email: LONG_EMAIL,
          display_name: 'Johanna van der Steenhoven-de Groot',
          type: 'member',
          password: PASSWORD,
          global_permissions: null,
        },
      }),
      await api.post('/api/v1/spaces', {
        data: {
          key: 'BENELUX',
          name: 'Customer onboarding and contract administration for the Benelux region',
        },
      }),
      await api.post('/api/v1/admin/groups', {
        data: { name: 'Facilities, procurement and workplace services' },
      }),
    ];
    for (const res of made) expect(res.status(), await res.text()).toBe(201);
    await close();
  });

  async function newAdminPage(browser: Browser, colorScheme: 'light' | 'dark'): Promise<Page> {
    const context = await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme });
    const page = await context.newPage();
    await login(page, ADMIN.email, ADMIN.password);
    return page;
  }

  // A wide list starts beside the sidebar; a form or short list of the administration stands in a
  // column centred between the sidebar and the far edge (spec 081, ADM-078).
  test('every screen starts beside the sidebar or centred, and stays inside the window', async ({
    browser,
  }) => {
    const page = await newAdminPage(browser, 'light');
    for (const width of WIDTHS) {
      await page.setViewportSize({ width, height: LAPTOP.height });
      for (const address of SCREENS) {
        await page.goto(address);
        await expect(page.locator('.settings-area h1')).toBeVisible();
        const place = await page.evaluate(() => {
          const main = document.querySelector('main.content') as HTMLElement;
          const area = (document.querySelector('.settings-area') as HTMLElement).getBoundingClientRect();
          const sidebar = (document.querySelector('.sidebar-frame') as HTMLElement).getBoundingClientRect();
          // What sits in a box that scrolls may be wider than the room: that box is the point.
          const loose = [...document.querySelectorAll('.settings-area *')].filter(
            (el) => !el.closest('.table-box') && el.getBoundingClientRect().width > 0,
          );
          const right = Math.max(...loose.map((el) => el.getBoundingClientRect().right));
          const room = main.getBoundingClientRect();
          const padding = parseFloat(getComputedStyle(main).paddingInlineStart);
          const before = area.left - sidebar.right - padding;
          const after = room.right - padding - area.right;
          const centred = document.querySelector('.settings-area')?.classList.contains('centred') ?? false;
          return {
            band: Math.trunc(centred ? Math.abs(before - after) / 2 : before),
            past: Math.round(right - main.getBoundingClientRect().right),
            pageScrolls: document.documentElement.scrollWidth > document.documentElement.clientWidth,
          };
        });
        expect(place, `${address} at ${width} px`).toEqual({
          band: 0,
          past: expect.any(Number),
          pageScrolls: false,
        });
        expect(place.past, `${address} at ${width} px`).toBeLessThanOrEqual(0);
      }
    }
    await page.context().close();
  });

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`AdminView: the people of an instance at 1150 px, ${colorScheme}`, async ({ browser }) => {
      const page = await newAdminPage(browser, colorScheme);
      await page.setViewportSize(LAPTOP);
      await page.goto('/admin/users');
      // The address wraps, so every column and every filter is in view.
      await expect(page.getByRole('cell', { name: LONG_EMAIL })).toBeInViewport({ ratio: 1 });
      await expect(page.getByRole('columnheader', { name: 'Last login' })).toBeInViewport({ ratio: 1 });
      await expect(page.getByRole('button', { name: 'More filters' })).toBeInViewport({ ratio: 1 });
      await fixText(page.locator('tbody td:nth-child(7)'), LAST_LOGIN);
      await picture(page, `admin-users-1150-${colorScheme}`, [page.locator('tbody td:nth-child(7)')]);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('AdminView: a table too wide for a narrow screen scrolls in its own box', async ({ browser }) => {
    const page = await newAdminPage(browser, 'light');
    await page.setViewportSize(NARROW_SCREEN);
    await page.goto('/admin/users');
    await expect(page.getByRole('cell', { name: LONG_EMAIL })).toBeAttached();
    const box = page.getByRole('region', { name: 'Table, scrolls sideways' });
    await expect(box).toBeVisible();
    // The height of the table decides where the page stops, and a day of one digit takes a line less. So
    // everything has its final size before the page scrolls.
    await useFixedFont(page);
    await fixText(page.locator('tbody td:nth-child(7)'), LAST_LOGIN);
    await box.scrollIntoViewIfNeeded();
    await picture(page, 'admin-users-narrow', [page.locator('tbody td:nth-child(7)')]);
    await checkAccessibility(page);
    // The keyboard reaches the box and scrolls it; the page itself stays put.
    await box.focus();
    await expect(box).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect.poll(() => box.evaluate((el) => el.scrollLeft)).toBeGreaterThan(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.context().close();
  });

  test('AdminView: the spaces of an instance at 1150 px', async ({ browser }) => {
    const page = await newAdminPage(browser, 'light');
    await page.setViewportSize(LAPTOP);
    await page.goto('/admin/spaces');
    await expect(page.getByRole('link', { name: /Benelux region/ })).toBeVisible();
    await fixText(page.locator('tbody td:nth-child(6)'), 'now');
    await picture(page, 'admin-spaces-1150', [page.locator('tbody td:nth-child(6)')]);
    await checkAccessibility(page);
    await page.context().close();
  });
});

// Document control, wave DC2 (spec 064): the review panel, the workflow editor and the
// templates of the instance. A space of its own, so nothing here shows in the pictures above.
test.describe('the look of document control', () => {
  test.describe.configure({ mode: 'serial' });
  const PHONE = { width: 360, height: 780 };
  let pageId = '';
  let approvedId = '';
  let plainId = '';

  async function adminPage(browser: Browser, colorScheme: 'light' | 'dark' = 'light'): Promise<Page> {
    const context = await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme });
    const page = await context.newPage();
    await login(page, ADMIN.email, ADMIN.password);
    return page;
  }

  test.beforeAll(async ({ browser }) => {
    const reviewer = await createNamedUser(browser, 'rosa.lind@example.com', 'Rosa Lind');
    const setup = await adminPage(browser);
    const created = await setup.request.post('/api/v1/spaces', {
      data: { key: 'QUALITY', name: 'Quality manual' },
    });
    expect(created.status(), await created.text()).toBe(201);
    const space = (await created.json()) as { id: string; home_page_id: string };
    await grant(setup, space.id, { type: 'user', id: reviewer }, ['space.view']);
    const flow = {
      states: [
        { id: 'draft', name: 'Draft', kind: 'draft', start: true },
        {
          id: 'review',
          name: 'Quality review',
          kind: 'in_review',
          review: {
            reviewers: [{ type: 'user', id: reviewer }],
            rule: 'all',
            authors_may_review: false,
            authors_may_add: true,
          },
        },
        { id: 'approved', name: 'Approved', kind: 'approved' },
        { id: 'rejected', name: 'Changes asked', kind: 'rejected' },
      ],
      transitions: [
        { id: 'submit', name: 'Send for review', from: 'draft', to: 'review' },
        { id: 'approve', name: 'Approve', from: 'review', to: 'approved', outcome: 'approved' },
        { id: 'changes', name: 'Ask for changes', from: 'review', to: 'rejected', outcome: 'changes' },
        { id: 'rework', name: 'Work on it again', from: 'rejected', to: 'draft' },
      ],
    };
    const made = await setup.request.post(`/api/v1/spaces/${space.id}/workflows`, {
      data: {
        name: 'Quality procedure',
        description: 'Every procedure is reviewed by quality.',
        definition: flow,
      },
    });
    expect(made.status(), await made.text()).toBe(201);
    pageId = await publishedPage(
      setup,
      space.id,
      'Handling returns',
      'Check every return within two days.',
      space.home_page_id,
    );
    const set = await setup.request.put(`/api/v1/pages/${pageId}/workflow`, {
      data: { workflow_id: (await made.json()).id },
    });
    expect(set.ok(), await set.text()).toBeTruthy();
    const detail = (await (await setup.request.get(`/api/v1/pages/${pageId}`)).json()) as {
      control: { head_version: number };
    };
    const step = await setup.request.post(`/api/v1/pages/${pageId}/transitions`, {
      data: { transition: 'submit', version: detail.control.head_version },
    });
    expect(step.ok(), await step.text()).toBeTruthy();
    const said = await setup.request.post(`/api/v1/pages/${pageId}/review/comments`, {
      data: { body: 'Please name who signs off a return.' },
    });
    expect(said.status(), await said.text()).toBe(201);
    const template = await setup.request.post('/api/v1/admin/workflow-templates', {
      data: {
        name: 'Company procedure',
        description: 'The procedure every department follows.',
        definition: flow,
      },
    });
    expect(template.status(), await template.text()).toBe(201);

    // Spec 116: an approved page with a periodic review and a change waiting, for the bands of a
    // reader and of an author, and a page without a workflow for the dialog that sets one.
    const readerOfQuality = await createNamedUser(browser, 'lena.smit@example.com', 'Lena Smit');
    await grant(setup, space.id, { type: 'user', id: readerOfQuality }, ['space.view']);
    const timed = await setup.request.post(`/api/v1/spaces/${space.id}/workflows`, {
      data: {
        name: 'Released procedure',
        description: 'Approved by hand, reviewed every year.',
        definition: {
          states: [
            { id: 'draft', name: 'Draft', kind: 'draft', start: true },
            { id: 'review', name: 'Ready for approval', kind: 'in_review' },
            { id: 'approved', name: 'In force', kind: 'approved', timed: true, review_months: 12 },
          ],
          transitions: [
            { id: 'submit', name: 'Send for approval', from: 'draft', to: 'review' },
            { id: 'approve', name: 'Put in force', from: 'review', to: 'approved' },
            { id: 'revise', name: 'Revise', from: 'approved', to: 'draft' },
          ],
        },
      },
    });
    expect(timed.status(), await timed.text()).toBe(201);
    approvedId = await publishedPage(
      setup,
      space.id,
      'Storing samples',
      'Keep every sample cold and labelled.',
      space.home_page_id,
    );
    const put = await setup.request.put(`/api/v1/pages/${approvedId}/workflow`, {
      data: { workflow_id: ((await timed.json()) as { id: string }).id },
    });
    expect(put.ok(), await put.text()).toBeTruthy();
    for (const transition of ['submit', 'approve']) {
      const taken = await setup.request.post(`/api/v1/pages/${approvedId}/transitions`, {
        data: { transition, version: 1 },
      });
      expect(taken.ok(), await taken.text()).toBeTruthy();
    }
    const changed = await setup.request.post(`/api/v1/pages/${approvedId}/publish`, {
      data: {
        title: 'Storing samples',
        document: paragraph('Keep every sample cold, labelled and dated.'),
        base_version: 1,
      },
    });
    expect(changed.ok(), await changed.text()).toBeTruthy();
    plainId = await publishedPage(
      setup,
      space.id,
      'Visiting a supplier',
      'Book the visit a week ahead.',
      space.home_page_id,
    );
    await setup.context().close();
  });

  test('ControlBand: a reader sees the approved version, its day and the next review', async ({
    browser,
  }) => {
    const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
    const page = await context.newPage();
    await login(page, 'lena.smit@example.com', PASSWORD);
    await page.goto(`/pages/${approvedId}`);
    const band = page.locator('.control-band');
    await expect(band).toContainText('Version 1 is approved.');
    await expect(band).toContainText('Next periodic review');
    await expect(band).not.toContainText('not approved yet');
    await expect(page.getByText('Keep every sample cold and labelled.')).toBeVisible();
    await fixText(page.locator('main time'), 'Nov 1, 2026');
    await picture(page, 'control-band-reader');
    await checkAccessibility(page);
    await context.close();
  });

  test('ControlBand: an author opens the approved version beside the working one', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.goto(`/pages/${approvedId}`);
    await expect(page.locator('.control-band')).toContainText(
      'You see version 2, which is not approved yet.',
    );
    await page.getByRole('button', { name: 'Show the approved version' }).click();
    const dialog = page.getByRole('dialog', { name: 'Approved version 1, as readers see it' });
    await expect(dialog.getByText('Keep every sample cold and labelled.')).toBeVisible();
    await fixText(page.locator('main time'), 'Nov 1, 2026');
    await picture(page, 'control-band-approved-version');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('PageWorkflowDialog: what a workflow on a page changes, before it changes', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.goto(`/pages/${plainId}`);
    await page.getByRole('button', { name: 'More actions' }).click();
    await page.getByRole('menuitem', { name: 'Workflow' }).click();
    const dialog = page.getByRole('dialog', { name: 'Workflow of this page' });
    await dialog.getByLabel('Workflow').selectOption({ label: 'Quality procedure' });
    await dialog.getByRole('button', { name: 'Show what changes' }).click();
    await expect(dialog.getByText('Readers will see something else')).toBeVisible();
    await fixText(page.getByTestId('last-updated'), 'now');
    await picture(page, 'page-workflow-dialog');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('SpaceAssignment: the workflow of the whole space, in its settings', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.goto('/spaces/QUALITY/settings?section=workflows');
    await expect(page.getByRole('heading', { name: 'Workflow of the whole space' })).toBeVisible();
    await page
      .getByRole('combobox', { name: 'Workflow', exact: true })
      .selectOption({ label: 'Released procedure' });
    await page.getByRole('button', { name: 'Show what changes' }).click();
    await expect(page.getByText('This change touches', { exact: false })).toBeVisible();
    await fixText(page.locator('main time'), 'now');
    // The heading of the section shows, below the top bar, with the choice and the preview.
    await page
      .getByRole('heading', { name: 'Workflow of the whole space' })
      .evaluate((heading) => heading.scrollIntoView({ block: 'center' }));
    await picture(page, 'space-workflow-assignment');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('the review panel of a page in review', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.goto(`/pages/${pageId}`);
    await page.getByRole('button', { name: 'Review', exact: true }).click();
    const panel = page.getByRole('complementary', { name: 'Review' });
    await expect(panel.getByText('0 of 1 needed so far.', { exact: false })).toBeVisible();
    await expect(panel.getByRole('cell', { name: 'Rosa Lind' })).toBeVisible();
    await fixText(page.locator('time'), 'now');
    await picture(page, 'review-panel');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('the review panel on a phone, right to left', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.setViewportSize(PHONE);
    await page.goto(`/pages/${pageId}`);
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await page.getByRole('button', { name: 'Review', exact: true }).click();
    await expect(page.getByRole('cell', { name: 'Rosa Lind' })).toBeVisible();
    // The panel opens under the pointer, which rests where Review was pressed. Whether the row
    // under it shows its hover colour then depends on when Chromium sends its delayed mouse move,
    // so the picture holds the pointer on the row, as the baseline shows it.
    await page.getByRole('row', { name: /Rosa Lind/ }).hover();
    await fixText(page.locator('time'), 'now');
    await picture(page, 'review-panel-phone-rtl');
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.context().close();
  });

  test('the workflow editor, with its diagram and the steps in words', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.goto('/spaces/QUALITY/settings?section=workflows');
    await page.getByRole('button', { name: 'Change Quality procedure' }).click();
    await expect(page.getByRole('heading', { name: 'Diagram' })).toBeVisible();
    await expect(
      page.getByText('From Quality review, when the review passes, Approve leads to Approved.'),
    ).toBeVisible();
    await page.getByLabel('Name of the workflow').fill('Quality procedure');
    await picture(page, 'workflow-editor');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('the workflow editor on a phone', async ({ browser }) => {
    const page = await adminPage(browser, 'dark');
    await page.setViewportSize(PHONE);
    await page.goto('/spaces/QUALITY/settings?section=workflows');
    await page.getByRole('button', { name: 'Change Quality procedure' }).click();
    await expect(
      page.getByText('The workflow editor is easier on a larger screen.', { exact: false }),
    ).toBeVisible();
    await picture(page, 'workflow-editor-phone');
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.context().close();
  });

  test('AdminView: the templates of document control', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.goto('/admin/control');
    await expect(page.getByRole('cell', { name: 'Company procedure', exact: true })).toBeVisible();
    await picture(page, 'admin-document-control');
    await checkAccessibility(page);
    await page.context().close();
  });
});

// Electronic signatures, wave DC4 (spec 064): the signing dialog, which names the meaning
// before anything else (DOC-720), and the signatures on the band. A space of its own.
test.describe('the look of signatures', () => {
  test.describe.configure({ mode: 'serial' });
  let pageId = '';
  let who: Awaited<ReturnType<typeof signer>> | null = null;

  test.beforeAll(async ({ browser }) => {
    who = await signer(browser, 'jonas.berg@example.com', 'Jonas Berg');
    const { api, close } = await adminRequest(browser);
    const created = await api.post('/api/v1/spaces', { data: { key: 'SIGNING', name: 'Signed procedures' } });
    expect(created.status(), await created.text()).toBe(201);
    const space = (await created.json()) as { id: string; home_page_id: string };
    const granted = await api.put(`/api/v1/spaces/${space.id}/grants`, {
      data: { subject: { type: 'user', id: who.id }, permissions: EDITOR },
    });
    expect(granted.ok(), await granted.text()).toBeTruthy();
    const made = await api.post(`/api/v1/spaces/${space.id}/workflows`, {
      data: { name: 'Signed review', definition: SIGNED_FLOW },
    });
    expect(made.status(), await made.text()).toBe(201);
    const page = await api.post('/api/v1/pages', {
      data: { space_id: space.id, parent_id: space.home_page_id, title: 'Cleaning procedure B' },
    });
    pageId = ((await page.json()) as { id: string }).id;
    const published = await api.post(`/api/v1/pages/${pageId}/publish`, {
      data: {
        title: 'Cleaning procedure B',
        document: paragraph('Clean every surface with water.'),
        base_version: 0,
      },
    });
    expect(published.ok(), await published.text()).toBeTruthy();
    const set = await api.put(`/api/v1/pages/${pageId}/workflow`, {
      data: { workflow_id: (await made.json()).id },
    });
    expect(set.ok(), await set.text()).toBeTruthy();
    const step = await api.post(`/api/v1/pages/${pageId}/transitions`, {
      data: { transition: 'submit', version: 1 },
    });
    expect(step.ok(), await step.text()).toBeTruthy();
    await close();
  });

  test.afterAll(async () => {
    await who?.close();
  });

  test('the signing dialog names the meaning, the version and its title', async () => {
    const page = who!.page;
    await page.goto(`/pages/${pageId}`);
    await page.getByRole('button', { name: 'Approve' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Continue to sign' }).click();
    const dialog = page.getByRole('dialog', {
      name: 'Sign as approved: version 1 of “Cleaning procedure B”',
    });
    await expect(dialog.getByLabel('Your password')).toBeVisible();
    // The byline shows behind the dialog: its time is fixed rather than masked, as a mask
    // would cover the dialog's heading.
    await fixText(page.getByTestId('last-updated'), 'now');
    await picture(page, 'signing-dialog');
    await checkAccessibility(page);
    await dialog.getByLabel('Your password').fill(PASSWORD);
    await dialog
      .getByLabel('Code from your authenticator app')
      .fill(totpCode(who!.secret, Date.now() + 30_000));
    await dialog.getByRole('button', { name: 'Sign as approved' }).click();
    await expect(page.getByText('Signed as approved by Jonas Berg')).toBeVisible();
    await fixText(page.locator('time'), 'now');
    await fixText(page.getByTestId('last-updated'), 'now');
    await picture(page, 'signed-band');
  });
});
// Draft and published spaces (spec 073): the section of a draft space, the band on a draft page,
// the line on a released page and the dialog that releases one page.
test.describe('draft and published spaces', () => {
  test.describe.configure({ mode: 'serial' });
  let draftKey = '';
  let draftPage = '';
  let twin = '';

  test.beforeAll(async ({ browser }) => {
    const setup = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(setup, ADMIN.email, ADMIN.password);
    const created = await setup.request.post('/api/v1/spaces', {
      data: { key: 'POLICIES', name: 'Policies' },
    });
    expect(created.status(), await created.text()).toBe(201);
    const draft = (await created.json()) as { id: string; key: string; home_page_id: string };
    draftKey = draft.key;
    const linked = await setup.request.post(`/api/v1/spaces/${draft.id}/publishing/link`, {
      data: { new_space: { key: 'POLICIESREAD', name: 'Policies for everyone' } },
    });
    expect(linked.ok(), await linked.text()).toBeTruthy();
    draftPage = await publishedPage(
      setup,
      draft.id,
      'Travel policy',
      'Book trains for trips under 700 km.',
      draft.home_page_id,
    );
    const preview = await setup.request.post(`/api/v1/pages/${draftPage}/release/preview`);
    expect(preview.ok(), await preview.text()).toBeTruthy();
    const released = await setup.request.post(`/api/v1/pages/${draftPage}/release`, {
      data: { preview_id: ((await preview.json()) as { id: string }).id, note: 'First edition' },
    });
    expect(released.ok(), await released.text()).toBeTruthy();
    const status = await setup.request.get(`/api/v1/pages/${draftPage}/release`);
    twin = ((await status.json()) as { twin_page_id: string }).twin_page_id;
    const edited = await setup.request.post(`/api/v1/pages/${draftPage}/publish`, {
      data: {
        title: 'Travel policy',
        document: paragraph('Book trains for trips under 800 km.'),
        base_version: 1,
      },
    });
    expect(edited.ok(), await edited.text()).toBeTruthy();
    await setup.context().close();
  });

  test('PublishingSection: the published space of a draft space', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto(`/spaces/${draftKey}/settings?section=published`);
    await expect(page.getByText('This is the draft space of Policies for everyone.')).toBeVisible();
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'publishing-settings');
    await checkAccessibility(page);
  });

  test('ReleaseBand: a draft page changed since its release', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto(`/pages/${draftPage}`);
    await expect(page.getByText('Changed since release: text')).toBeVisible();
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'publishing-draft-page');
    await checkAccessibility(page);
    await page.getByRole('button', { name: 'More actions' }).click();
    await page.getByRole('menuitem', { name: 'Release this page…' }).click();
    const dialog = page.getByRole('dialog', { name: 'Release this page' });
    await expect(dialog.getByText('Readers get version 2 of the draft. Changed: text.')).toBeVisible();
    await picture(page, 'publishing-release');
    await checkAccessibility(page);
    await page.keyboard.press('Escape');
  });

  test('ReleaseBand: a released page as a reader sees it', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto(`/pages/${twin}`);
    await expect(page.getByText('Open the draft')).toBeVisible();
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'publishing-twin');
    await checkAccessibility(page);
  });

  test('ReleaseView: the release screen, its preview and its history', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto(`/spaces/${draftKey}/release`);
    await expect(page.getByRole('cell', { name: 'Travel policy', exact: true })).toBeVisible();
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'publishing-screen');
    await checkAccessibility(page);
    const open = page.getByRole('button', { name: 'Release everything that changed…' });
    await open.click();
    const dialog = page.getByRole('dialog', { name: 'Release', exact: true });
    await expect(dialog.getByText('will change for readers', { exact: false })).toBeVisible();
    await picture(page, 'publishing-run-preview');
    await checkAccessibility(page);
    await page.keyboard.press('Escape');
    await expect(open).toBeFocused();
    await page.getByRole('tab', { name: 'History' }).click();
    await expect(page.getByRole('cell', { name: 'One page' })).toBeVisible();
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'publishing-history');
  });
});

// The console that runs the installation (spec 075, wave CS1): upgrades, events, signatures,
// the log level for a while, the configuration and the count before logging everyone out.
test.describe('the console that runs the installation', () => {
  async function installationPage(browser: Browser, colorScheme: 'light' | 'dark' = 'light') {
    const context = await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme });
    const page = await context.newPage();
    await login(page, ADMIN.email, ADMIN.password);
    return page;
  }

  /** A picture of one part of a screen, where the rest changes with what ran before. */
  async function pictureOf(where: Locator, name: string) {
    await useFixedFont(where.page());
    await where.page().evaluate(() => document.fonts.ready);
    await expect(where).toHaveScreenshot(`${name}.png`);
  }

  /** The release, its build date and the PostgreSQL version differ between builds. */
  const releaseFacts = (page: Page) => [page.locator('.tiles dd'), page.getByText(/PostgreSQL/)];

  /**
   * The newest migration a node knows grows with every new migration. A table takes its widths
   * from its text, so the number is fixed rather than masked.
   */
  async function fixKnownMigration(page: Page) {
    const nodes = page.locator('main table', {
      has: page.getByRole('columnheader', { name: 'Knows migration' }),
    });
    const known = nodes.locator('tbody td:nth-child(3)');
    await expect(known).not.toHaveCount(0);
    await fixText(known, '81');
  }

  /**
   * Whether a worker reported depends on what ran before, so the upgrade page is pictured with
   * none: the Worker section has pictures of its own.
   */
  async function withoutWorkers(page: Page) {
    await page.route('**/api/v1/admin/upgrades', async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      await route.fulfill({
        response,
        json: { ...json, workers: { workers: [], earlier: null, live: 0, platform: 'unknown' } },
      });
    });
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`UpgradesTab: the upgrade page, ${colorScheme}`, async ({ browser }) => {
      const page = await installationPage(browser, colorScheme);
      await withoutWorkers(page);
      await page.goto('/admin/upgrades');
      await expect(page.getByText('No cleanup migration waits.')).toBeVisible();
      await fixText(page.locator('main time'), 'just now');
      await fixKnownMigration(page);
      await picture(page, `installation-upgrades-${colorScheme}`, releaseFacts(page));
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('UpgradesTab: the upgrade page on a phone, right to left', async ({ browser }) => {
    const page = await installationPage(browser);
    await page.setViewportSize(NARROW_SCREEN);
    await withoutWorkers(page);
    await page.goto('/admin/upgrades');
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await expect(page.getByRole('heading', { name: 'Nodes' })).toBeVisible();
    await fixText(page.locator('main time'), 'just now');
    await fixKnownMigration(page);
    // On a phone the sections come first; the picture is of the page below them.
    await page.getByRole('heading', { name: 'Nodes' }).scrollIntoViewIfNeeded();
    await picture(page, 'installation-upgrades-phone-rtl', releaseFacts(page));
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.context().close();
  });

  /** A worker as it reports itself, seen just now (spec 118). */
  const workerRow = (id: string, platform: string, version: string) => ({
    id,
    platform,
    version,
    max_migration: 98,
    started_at: '2026-12-06T09:00:00Z',
    seen_at: '2026-12-06T10:00:00Z',
    live: true,
    log_level: 'info',
    key_present: true,
    key_fingerprint: '0123456789abcdef',
    capabilities: ['backup', 'checkpoint', 'events_check', 'migrate', 'restore'],
    targets: [{ name: 'local', kind: 'folder', free_bytes: 42_000_000_000, total_bytes: 100_000_000_000 }],
    problem: '',
    events_checked_at: '2026-12-06T09:30:00Z',
    events_breach: '',
  });

  const workerAreas = {
    one: { workers: [workerRow('w1', 'compose', 'v1.0.0')], earlier: null, live: 1, platform: 'compose' },
    two: {
      workers: [workerRow('w1', 'compose', 'v1.0.0'), workerRow('w2', 'compose', 'v1.0.0')],
      earlier: null,
      live: 2,
      platform: 'compose',
    },
    none: { workers: [], earlier: null, live: 0, platform: 'unknown' },
  } as const;

  for (const [name, area] of Object.entries(workerAreas)) {
    test(`WorkerTab: the workers, ${name}`, async ({ browser }) => {
      const page = await installationPage(browser);
      await page.route('**/api/v1/admin/workers', (route) => route.fulfill({ json: area }));
      await page.goto('/admin/worker');
      await expect(page.getByRole('heading', { name: 'Worker', exact: true }).first()).toBeVisible();
      if (area.workers.length > 0) {
        await expect(page.getByRole('cell', { name: 'Docker Compose' }).first()).toBeVisible();
        await fixText(page.locator('main time'), 'just now');
      } else {
        await expect(page.getByText('No worker reported')).toBeVisible();
      }
      await picture(page, `worker-${name}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  /** A task of the worker as the console lists it (spec 118, wave CS2b). */
  const taskRow = (over: Record<string, unknown>) => ({
    kind: 'example',
    tier: 1,
    requested_by: 'person-1',
    requested_by_name: 'Admin',
    requested_at: '2026-12-06T09:00:00Z',
    not_before: null,
    code_shown: false,
    code_valid_until: null,
    tries_left: 3,
    step: '',
    progress: null,
    result: null,
    finished_at: null,
    ...over,
  });

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`WorkerTasks: a running task, one that waits for its code, one that waits for a worker and a failed one, ${colorScheme}`, async ({
      browser,
    }) => {
      const page = await installationPage(browser, colorScheme);
      const worker = { ...workerRow('w1', 'compose', 'v1.0.0'), capabilities: ['backup', 'task:example'] };
      await page.route('**/api/v1/admin/workers', (route) =>
        route.fulfill({ json: { workers: [worker], earlier: null, live: 1, platform: 'compose' } }),
      );
      await page.route('**/api/v1/admin/worker-tasks', (route) =>
        route.fulfill({
          json: {
            code_lifetime_minutes: 10,
            tries: 3,
            tasks: [
              taskRow({
                id: 't-run',
                state: 'running',
                words: 'Check every file against its checksum',
                step: 'checking files',
                progress: { done: 30, of: 120 },
                requested_at: '2026-12-06T09:30:00Z',
              }),
              taskRow({
                id: 't-code',
                state: 'awaiting_code',
                tier: 3,
                words: 'Remove the files of the old folder',
                code_shown: true,
                tries_left: 2,
                requested_at: '2026-12-06T09:20:00Z',
              }),
              taskRow({
                id: 't-wait',
                state: 'requested',
                kind: 'other',
                words: 'Rebuild the search index',
                requested_by_name: '',
                requested_at: '2026-12-06T09:10:00Z',
              }),
              taskRow({
                id: 't-fail',
                state: 'failed',
                words: 'Move the files to the new folder',
                step: 'copying the files',
                requested_at: '2026-12-06T09:00:00Z',
              }),
            ],
          },
        }),
      );
      await page.goto('/admin/worker');
      await expect(page.getByRole('heading', { name: 'Tasks of the worker' })).toBeVisible();
      await expect(page.getByRole('status').filter({ hasText: 'Now: checking files' })).toBeVisible();
      await fixText(page.locator('main time'), 'just now');
      await picture(page, `worker-tasks-${colorScheme}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('EventsTab: where the events go', async ({ browser }) => {
    const page = await installationPage(browser);
    await page.goto('/admin/events');
    await expect(page.getByText(/Events go through/)).toBeVisible();
    await fixText(
      page.getByRole('status').filter({ hasText: 'Events go through' }),
      'Events go through NATS, since just now. NATS is in use.',
    );
    await picture(page, 'installation-events');
    await checkAccessibility(page);
    await page.context().close();
  });

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`AuditSignatures: the keys and the witness, ${colorScheme}`, async ({ browser }) => {
      const page = await installationPage(browser, colorScheme);
      await page.goto('/admin/audit');
      const section = page.getByRole('region', { name: 'Signatures' });
      await expect(section.getByRole('heading', { name: 'Keys that sign' })).toBeVisible();
      await fixText(
        section.locator('p').first(),
        'The newest checkpoint covers position 100, signed just now.',
      );
      await fixText(section.locator('code'), '0123456789abcdef');
      await fixText(section.locator('td:nth-child(3)'), '1');
      await pictureOf(section, `installation-signatures-${colorScheme}`);
      await page.context().close();
    });
  }

  test('LogLevelLine: the log level for a while', async ({ browser }) => {
    const page = await installationPage(browser);
    await page.goto('/admin/system');
    await page.getByRole('button', { name: 'Change', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Log level for a while' });
    await dialog.getByLabel('Level').selectOption('error');
    await expect(dialog.getByText('A quieter level than the one the node was started with')).toBeVisible();
    await pictureOf(dialog, 'installation-log-level');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('ConfigurationTab: what the server started with', async ({ browser }) => {
    const page = await installationPage(browser);
    await page.goto('/admin/configuration');
    await expect(page.getByRole('heading', { name: 'Traces' })).toBeVisible();
    await picture(page, 'installation-configuration', [page.getByText(/^Tried /)]);
    await page.context().close();
  });

  test('ConfigurationTab: one tab per process, a node that differs and a worker', async ({ browser }) => {
    const page = await installationPage(browser);
    const reported = (value: string, differs: boolean) => [
      { name: 'PUBLIC_URL', value, source: 'environment', differs },
      { name: 'LOG_LEVEL', value: 'warn', source: 'default', differs: false },
    ];
    const process = (id: string, kind: 'node' | 'worker', over: Record<string, unknown>) => ({
      id,
      kind,
      role: kind === 'node' ? 'all' : 'worker',
      version: 'v1.0.0',
      this: false,
      seen_at: '2026-12-06T10:00:00Z',
      reported: true,
      settings: [],
      ...over,
    });
    await page.route('**/api/v1/admin/configuration', async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      await route.fulfill({
        response,
        json: {
          ...json,
          processes: {
            list: [
              process('node-a', 'node', { this: true, settings: reported('http://localhost:8080', true) }),
              process('node-b', 'node', { settings: reported('https://wiki.example.org', true) }),
              process('worker-a', 'worker', { settings: reported('', false) }),
            ],
            must_agree: ['PUBLIC_URL'],
            platform: 'compose',
          },
        },
      });
    });
    await page.goto('/admin/configuration');
    await expect(page.getByRole('tab', { name: 'This node' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Traces' })).toBeVisible();
    await picture(page, 'installation-configuration-processes', [page.getByText(/^Tried /)]);
    await checkAccessibility(page);
    await page.getByRole('tab', { name: 'Node', exact: true }).click();
    await expect(page.getByRole('tabpanel').getByText('Release v1.0.0')).toBeVisible();
    await fixText(
      page.getByRole('tabpanel').getByText('Release v1.0.0'),
      'Release v1.0.0, last seen just now. These are the settings it started with.',
    );
    await picture(page, 'installation-configuration-node', [page.getByText(/^Tried /)]);
    await page.context().close();
  });

  test('SessionsTab: the count before logging everyone out', async ({ browser }) => {
    const page = await installationPage(browser);
    await page.goto('/admin/sessions');
    await page.getByRole('button', { name: 'Log everyone out' }).click();
    const dialog = page.getByRole('dialog', { name: 'Log everyone out' });
    const message = dialog.getByText(/This ends \d+ sessions of \d+ people/);
    await expect(message).toBeVisible();
    await fixText(message, 'This ends 12 sessions of 5 people, yours included. Everyone must log in again.');
    await pictureOf(dialog, 'installation-end-everyone');
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await page.context().close();
  });
});

// Approval releases (spec 073, wave PB3): the band of a controlled page in a draft space, where
// control and release are one band (PUB-1225), and the line of a twin with the date it was
// approved and its version (PUB-730). Its spaces are made last, so no earlier picture lists them.
test.describe('approval releases', () => {
  test.describe.configure({ mode: 'serial' });
  let draftPage = '';
  let twin = '';

  test.beforeAll(async ({ browser }) => {
    const setup = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(setup, ADMIN.email, ADMIN.password);
    const created = await setup.request.post('/api/v1/spaces', {
      data: { key: 'PROCEDURES', name: 'Procedures' },
    });
    expect(created.status(), await created.text()).toBe(201);
    const draft = (await created.json()) as { id: string; home_page_id: string };
    const linked = await setup.request.post(`/api/v1/spaces/${draft.id}/publishing/link`, {
      data: { new_space: { key: 'PROCEDURESREAD', name: 'Procedures for everyone' } },
    });
    expect(linked.ok(), await linked.text()).toBeTruthy();
    const made = await setup.request.post(`/api/v1/spaces/${draft.id}/workflows`, {
      data: {
        name: 'Review',
        definition: {
          states: [
            { id: 'draft', name: 'Draft', kind: 'draft', start: true },
            { id: 'review', name: 'In review', kind: 'in_review' },
            { id: 'approved', name: 'Approved', kind: 'approved', release_when_approved: true },
          ],
          transitions: [
            { id: 'submit', name: 'Send for review', from: 'draft', to: 'review' },
            { id: 'approve', name: 'Approve', from: 'review', to: 'approved' },
            { id: 'change', name: 'Back to draft', from: 'approved', to: 'draft' },
          ],
        },
      },
    });
    expect(made.ok(), await made.text()).toBeTruthy();
    draftPage = await publishedPage(
      setup,
      draft.id,
      'Lifting procedure',
      'Lift with both hands.',
      draft.home_page_id,
    );
    const set = await setup.request.put(`/api/v1/pages/${draftPage}/workflow`, {
      data: { workflow_id: ((await made.json()) as { id: string }).id },
    });
    expect(set.ok(), await set.text()).toBeTruthy();
    for (const step of ['submit', 'approve']) {
      const taken = await setup.request.post(`/api/v1/pages/${draftPage}/transitions`, {
        data: { transition: step, version: 1 },
      });
      expect(taken.ok(), await taken.text()).toBeTruthy();
    }
    await expect
      .poll(
        async () => {
          const status = await setup.request.get(`/api/v1/pages/${draftPage}/release`);
          twin = ((await status.json()) as { twin_page_id?: string }).twin_page_id ?? '';
          return twin;
        },
        { timeout: 20000 },
      )
      .not.toBe('');
    await setup.context().close();
  });

  test('ControlBand: a controlled page in a draft space is one band', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto(`/pages/${draftPage}`);
    await expect(page.locator('.control-band .release-line')).toContainText('Released');
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'publishing-controlled-page');
    await checkAccessibility(page);
  });

  test('ReleaseBand: a twin says when it was approved and its version', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto(`/pages/${twin}`);
    await expect(page.locator('.release-line')).toContainText('Approved');
    await expect(page.locator('.release-line')).toContainText('version 1');
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'publishing-approved-twin');
    await checkAccessibility(page);
  });
});

// Draft and published spaces, wave PB4 (spec 073): a draft space started from a space that has
// content, the history of a released draft page, and the note a twin shows to those who would
// otherwise edit it, with and without the draft space's name.
test.describe('a draft space started from a space with content', () => {
  test.describe.configure({ mode: 'serial' });
  const editorPermissions = [
    'space.view',
    'space.export',
    'page.create',
    'page.edit',
    'page.workflow',
    'page.archive',
    'page.delete_own',
    'comment.add',
    'comment.delete_own',
    'attachment.add',
    'attachment.delete_own',
    'page.move_out',
    'post.create',
    'database.create',
    'database.edit',
  ];
  let spaceId = '';
  let guide = '';
  let draftKey = '';
  let draftGuide = '';

  test.beforeAll(async ({ browser }) => {
    const setup = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(setup, ADMIN.email, ADMIN.password);
    const created = await setup.request.post('/api/v1/spaces', { data: { key: 'MANUALS', name: 'Manuals' } });
    expect(created.status(), await created.text()).toBe(201);
    const space = (await created.json()) as { id: string; home_page_id: string };
    spaceId = space.id;
    guide = await publishedPage(
      setup,
      space.id,
      'Forklift manual',
      'Check the brakes every morning.',
      space.home_page_id,
    );
    await publishedPage(setup, space.id, 'Crane manual', 'Never lift over people.', space.home_page_id);
    await setup.context().close();
  });

  test('StartDialog: what starting a draft space changes, in numbers', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/spaces/MANUALS/settings?section=published');
    await page.getByRole('button', { name: 'Start a draft space from this space…' }).click();
    const dialog = page.getByRole('dialog', { name: 'Start a draft space' });
    await dialog.getByLabel('Name of the draft space').fill('Manuals in progress');
    await dialog.getByLabel('Key of the draft space').fill('MANUALSDRAFT');
    await dialog.getByRole('button', { name: 'See what changes' }).click();
    await expect(dialog.getByText('pages, folders and links are copied', { exact: false })).toBeVisible();
    await picture(page, 'publishing-start');
    await checkAccessibility(page);
    await dialog.getByRole('button', { name: 'Start the draft space' }).click();
    await expect(dialog.getByText('The draft space is ready.')).toBeVisible({ timeout: 30000 });
    draftKey = 'MANUALSDRAFT';
    const status = await page.request.get(`/api/v1/pages/${guide}/release`);
    draftGuide = ((await status.json()) as { draft_page_id: string }).draft_page_id;
    expect(draftGuide).toBeTruthy();
  });

  test('HistoryView: a released draft page names the version readers got', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const edited = await page.request.post(`/api/v1/pages/${draftGuide}/publish`, {
      data: {
        title: 'Forklift manual',
        document: paragraph('Check the brakes and the horn every morning.'),
        base_version: 1,
      },
    });
    expect(edited.ok(), await edited.text()).toBeTruthy();
    const preview = await page.request.post(`/api/v1/pages/${draftGuide}/release/preview`);
    const released = await page.request.post(`/api/v1/pages/${draftGuide}/release`, {
      data: { preview_id: ((await preview.json()) as { id: string }).id },
    });
    expect(released.ok(), await released.text()).toBeTruthy();
    await page.goto(`/pages/${draftGuide}/history`);
    await expect(page.getByText('Released as version 2 of the published page')).toBeVisible();
    await expect(page.getByText('Released as version 1 of the published page')).toBeVisible();
    // A table takes its widths from its text, so the masked times must not move the columns.
    await fixText(page.locator('td .muted'), 'a while ago');
    await picture(page, 'publishing-draft-history', [page.locator('td .muted')]);
    await checkAccessibility(page);
  });

  test('ReleaseBand: a twin tells someone who would edit it why they cannot', async ({ browser, page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto(`/pages/${guide}`);
    await expect(
      page.getByText(`This page is changed by releases from the draft space Manuals in progress.`),
    ).toBeVisible();
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'publishing-twin-editor-named');
    await checkAccessibility(page);
    // The reader edits the published space from now on, and may not see the draft space: their
    // note names no space. Granted after the start, which takes writers along.
    const listed = await page.request.get(`/api/v1/admin/users?q=${encodeURIComponent(READER.email)}`);
    const users = (await listed.json()) as { users: { id: string; email: string }[] };
    const readerId = users.users.find((u) => u.email === READER.email)?.id;
    expect(readerId).toBeTruthy();
    const granted = await page.request.put(`/api/v1/spaces/${spaceId}/grants`, {
      data: { subject: { type: 'user', id: readerId }, permissions: editorPermissions },
    });
    expect(granted.ok(), await granted.text()).toBeTruthy();
    // The administrator leaves the page, so the reader's picture shows nobody else on it.
    await page.goto('/');
    const reader = await newReaderPage(browser, 'light');
    await reader.goto(`/pages/${guide}`);
    await expect(reader.getByText('This page is changed only by releases.')).toBeVisible();
    await fixText(reader.locator('main time'), 'just now');
    await picture(reader, 'publishing-twin-editor');
    await checkAccessibility(reader);
    await reader.context().close();
  });

  test('PublishingSection: verifying every published page of a started draft space', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto(`/spaces/${draftKey}/settings?section=published`);
    await page.getByRole('button', { name: 'Verify every published page' }).click();
    await expect(page.getByText('Verified 3, differ 0', { exact: false })).toBeVisible({ timeout: 30000 });
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'publishing-verified');
    await checkAccessibility(page);
  });
});

// Spec 074, wave GT5: the history of a template, the sets a version made, where a page came
// from, an import, and lists with no template and with fifty (TPL-602, TPL-611, TPL-613,
// TPL-852, TPL-1001, TPL-1031). Its own space, made and deleted here, so no other picture
// changes with it.
test.describe('the history of guided templates', () => {
  test.describe.configure({ mode: 'serial' });

  test('TemplateSettingsView: what a version changed, its sets, and where a page came from', async ({
    browser,
  }) => {
    // The administrator makes the space: by now the reader of the other pictures may not.
    const context = await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme: 'light' });
    const page = await context.newPage();
    await login(page, ADMIN.email, ADMIN.password);
    const made = await page.request.post('/api/v1/spaces', { data: { key: 'ORIGINS', name: 'Origins' } });
    expect(made.status(), await made.text()).toBe(201);
    const space = ((await made.json()) as { id: string }).id;
    await page.goto('/spaces/ORIGINS/templates');
    await expect(page.getByText('No templates yet', { exact: true })).toBeVisible();
    await picture(page, 'templates-none');

    const created = await page.request.post(`/api/v1/spaces/${space}/templates`, {
      data: { name: 'Project start', category: 'Projects', document: paragraph('What the project is for.') },
    });
    expect(created.status(), await created.text()).toBe(201);
    const tpl = ((await created.json()) as { id: string }).id;
    const entry = await page.request.post(`/api/v1/templates/${tpl}/entries`, {
      data: { name: 'Plan', parent: 'root', kind: 'page', document: paragraph('Milestones and owners.') },
    });
    expect(entry.status(), await entry.text()).toBe(201);
    const key = ((await entry.json()) as { key: string }).key;
    const publishing = await page.request.put(`/api/v1/templates/${tpl}/publishing`, {
      data: { publish: true },
    });
    expect(publishing.status(), await publishing.text()).toBe(204);
    const set = await page.request.post(`/api/v1/templates/${tpl}/sets`, {
      data: { space_id: space, title: 'Kick-off', request_key: 'gt5-design' },
    });
    expect(set.status(), await set.text()).toBe(201);
    const root = ((await set.json()) as { page: { id: string } }).page.id;
    const renamed = await page.request.patch(`/api/v1/templates/${tpl}/entries/${key}`, {
      data: {
        name: 'Project plan',
        kind: 'page',
        parent: 'root',
        title_pattern: '',
        labels: ['planning'],
        restrictions: { view: [], edit: [] },
        workflow_id: null,
      },
    });
    expect(renamed.status(), await renamed.text()).toBe(200);

    await page.goto(`/templates/${tpl}/settings?section=versions`);
    await page.getByRole('button', { name: 'Changes in version 4' }).click();
    await expect(page.getByRole('region', { name: 'Besides the texts' })).toContainText(
      'Page Plan renamed to Project plan',
    );
    await fixText(page.locator('main time'), 'just now');
    await picture(page, 'template-change-list', [page.locator('time')]);
    await checkAccessibility(page);
    await page.getByRole('button', { name: '1 set' }).click();
    const sets = page.getByRole('dialog', { name: 'Sets made from version 3' });
    await expect(sets.getByRole('link', { name: 'Kick-off' })).toBeVisible();
    await fixText(sets.locator('.muted'), '2 pages, just now');
    await picture(page, 'template-version-sets');
    await checkAccessibility(page);
    await sets.getByRole('button', { name: 'Close' }).click();

    await page.goto(`/pages/${root}`);
    await expect(page.getByRole('heading', { name: 'Kick-off', level: 1 })).toBeVisible();
    await page.keyboard.press('i');
    const details = page.getByRole('complementary', { name: 'Details' });
    await expect(details).toContainText('Project start, version 3');
    await expect(details).toContainText('A newer version of the template is in use.');
    await fixText(details.locator('time'), 'just now');
    await picture(page, 'page-origin', [
      details
        .locator('.details-facts > div')
        .filter({ hasNotText: /Made from|Made with it/ })
        .locator('dd'),
    ]);
    await checkAccessibility(page);

    const file = await page.request.get(`/api/v1/templates/${tpl}/export`);
    expect(file.status(), await file.text()).toBe(200);
    await page.goto('/spaces/ORIGINS/templates');
    await page.locator('input[type=file]').setInputFiles({
      name: 'project-start.json',
      mimeType: 'application/json',
      buffer: Buffer.from(await file.text()),
    });
    await expect(page.getByRole('status').filter({ hasText: 'was imported as a draft' })).toBeVisible();
    await picture(page, 'template-import-note');
    await checkAccessibility(page);

    for (let i = 3; i <= 50; i++) {
      const more = await page.request.post(`/api/v1/spaces/${space}/templates`, {
        data: {
          name: `Checklist ${String(i).padStart(2, '0')}`,
          category: 'Checklists',
          document: paragraph('Steps.'),
        },
      });
      expect(more.status(), await more.text()).toBe(201);
    }
    await page.goto('/spaces/ORIGINS/templates');
    await expect(page.getByRole('link', { name: 'Checklist 50' })).toBeVisible();
    await picture(page, 'templates-fifty');
    await checkAccessibility(page);
    const gone = await page.request.delete(`/api/v1/spaces/${space}`);
    expect(gone.ok(), await gone.text()).toBeTruthy();
    await page.context().close();
  });
});

test.describe('the administration as blueprint 03 arranges it', () => {
  const SHORT_SCREEN = { width: 1280, height: 520 };
  const TALL_SCREEN = { width: 1280, height: 1300 };

  /** A fresh administrator in a browser of their own, so what they fold reaches no other picture. */
  async function adminPage(
    browser: Browser,
    colorScheme: 'light' | 'dark' = 'light',
    permissions = ['use_product', 'administrator'],
  ): Promise<Page> {
    const email = `${unique('settings')}@example.com`;
    await createUser(browser, email, 'member', permissions);
    const page = await (
      await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme })
    ).newPage();
    await login(page, email, PASSWORD);
    return page;
  }

  /** Shuts a group of the settings, and waits until the person's preferences hold it. */
  async function shut(page: Page, group: string) {
    const saved = page.waitForResponse(
      (r) => r.url().includes('/me/preferences') && r.request().method() === 'PUT',
    );
    await page.getByRole('button', { name: group, exact: true }).click();
    await saved;
    // The pointer leaves the sidebar, so the picture shows the rows at rest.
    await page.mouse.move(900, 600);
    // The section opened by address scrolled the sidebar to it; the picture is of its top.
    await page.locator('aside.settings-sidebar').evaluate((element) => element.scrollTo({ top: 0 }));
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`AdminView: the sidebar in two tiers, one group shut, ${colorScheme}`, async ({ browser }) => {
      const page = await adminPage(browser, colorScheme);
      // Tall enough for both tiers and every group in one picture.
      await page.setViewportSize(TALL_SCREEN);
      await page.goto('/admin/space-defaults');
      await expect(page.getByRole('heading', { name: 'Defaults for new spaces', level: 1 })).toBeVisible();
      await shut(page, 'Security');
      await picture(page, `admin-sidebar-${colorScheme}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  // The settings button is a gear (NAV-095, decided 2026-11-22). A picture of the end of the bar
  // alone, because a change of one icon stays under what a picture of the whole screen notices.
  for (const colorScheme of ['light', 'dark'] as const) {
    test(`AdminView: the round buttons of the top bar with the gear, ${colorScheme}`, async ({ browser }) => {
      const page = await adminPage(browser, colorScheme);
      await page.goto('/admin/summary');
      const end = page.getByRole('banner').locator('.top-end');
      await expect(end.getByRole('link', { name: 'Administration' })).toBeVisible();
      await useFixedFont(page);
      // Each run makes a new administrator; the name made by unique() gives the avatar the same
      // initial and colour in every run, so the avatar stays in the picture.
      await expect(end).toHaveScreenshot(`top-bar-buttons-${colorScheme}.png`);
      await page.context().close();
    });
  }

  test('AdminView: the sidebar right to left', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.setViewportSize(TALL_SCREEN);
    await page.goto('/admin/space-defaults');
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await expect(page.getByRole('heading', { name: 'Defaults for new spaces', level: 1 })).toBeVisible();
    await shut(page, 'Security');
    await picture(page, 'admin-sidebar-rtl');
    await page.context().close();
  });

  /** The webhooks of the instance as an empty list, whatever other tests made. */
  async function noWebhooks(page: Page) {
    await page.route('**/api/v1/admin/webhooks', async (route) => {
      if (route.request().method() !== 'GET') return route.fallback();
      const response = await route.fetch();
      const listing = (await response.json()) as Record<string, unknown>;
      return route.fulfill({ response, json: { ...listing, webhooks: [] } });
    });
  }

  test('AdminView: the sidebar scrolled, with the current entry deep in Data', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.setViewportSize(SHORT_SCREEN);
    await noWebhooks(page);
    await page.goto('/admin/webhooks');
    await expect(page.getByText('No webhooks yet', { exact: true })).toBeVisible();
    await expect(page.locator('.settings-head')).toHaveClass(/scrolled/);
    await picture(page, 'admin-sidebar-scrolled');
    await page.context().close();
  });

  test('AdminView: empty sections, with the block that makes the first', async ({ browser }) => {
    const page = await adminPage(browser);
    await noWebhooks(page);
    await page.goto('/admin/webhooks');
    await expect(page.getByText('No webhooks yet', { exact: true })).toBeVisible();
    await picture(page, 'admin-webhooks-empty');
    await checkAccessibility(page);
    await page.route('**/api/v1/admin/users?type=service', (route) => route.fulfill({ json: { users: [] } }));
    await page.goto('/admin/service-accounts');
    await expect(page.getByText('No service accounts yet', { exact: true })).toBeVisible();
    await picture(page, 'admin-service-accounts-empty');
    await checkAccessibility(page);
    await page.context().close();
  });

  // A tab left open across a release asks for an administration chunk that is gone (spec 124, BW1):
  // the frame stays, with a note and the way out.
  test('a part of the app that could not be loaded, inside the frame of the app', async ({ browser }) => {
    // The first administrator, so that no person is added for the pictures that count people.
    const page = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/spaces');
    await expect(page.locator('header.top')).toBeVisible();
    await page.route(/\/assets\/admin-[^/]*\.js$/, (route) => route.abort());
    await page.evaluate(() => {
      window.history.pushState(null, '', '/admin/summary');
      window.dispatchEvent(new PopStateEvent('popstate'));
    });
    await expect(page.getByRole('alert')).toContainText('A part of Kenwerk could not be loaded');
    await picture(page, 'part-not-loaded');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('AdminView: login and second factor, and a change that a system administrator confirms', async ({
    browser,
  }) => {
    const page = await adminPage(browser, 'light', ['use_product', 'administrator', 'system_administrator']);
    await page.goto('/admin/login');
    await expect(page.getByRole('heading', { name: 'Login and second factor', level: 1 })).toBeVisible();
    await expect(page.getByText(/OIDC provider/)).toBeVisible();
    await picture(page, 'admin-login');
    await page.getByLabel('Second factor required for').selectOption('none');
    // The identity provider below has a Save of its own (spec 101).
    await page
      .locator('form')
      .filter({ has: page.getByLabel('Second factor required for') })
      .getByRole('button', { name: 'Save', exact: true })
      .click();
    await expect(page.getByLabel('Code from your authenticator app, or a recovery code')).toBeVisible();
    await picture(page, 'admin-login-confirm');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('AdminView: a form with a change, its Save and Reset changes active', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.goto('/admin/settings');
    const upload = page.getByLabel('Maximum upload size (MiB)');
    await upload.fill(String(Number(await upload.inputValue()) + 1));
    await expect(page.getByRole('button', { name: 'Reset changes' }).first()).toBeEnabled();
    await picture(page, 'admin-general-changed');
    await page.setViewportSize(NARROW_SCREEN);
    await page.getByRole('button', { name: 'Reset changes' }).first().scrollIntoViewIfNeeded();
    await picture(page, 'admin-general-changed-narrow');
    await page.context().close();
  });

  test('AdminView: announcements', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.goto('/admin/announcements');
    await expect(page.getByLabel('Text', { exact: true })).toBeVisible();
    await picture(page, 'admin-announcements');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('AdminView: the three kinds of notice', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.setViewportSize(TALL_SCREEN);
    // The disk is nearly full: a warning under the introduction of every section (D15).
    await page.route('**/api/v1/admin/health', (route) =>
      route.fulfill({
        json: { checks: [{ name: 'disk', state: 'warn', code: 'disk_low', values: { refuse: 5 } }] },
      }),
    );
    // A save that went through, without changing what the other pictures show.
    await page.route('**/api/v1/admin/settings', (route) =>
      route.request().method() === 'PUT' ? route.fulfill({ status: 204 }) : route.fallback(),
    );
    await page.route('**/api/v1/admin/settings/health', (route) =>
      route.request().method() === 'PUT'
        ? route.fulfill({
            status: 500,
            json: { error: { code: 'internal', message: 'The database did not answer.' } },
          })
        : route.fallback(),
    );
    await page.goto('/admin/settings');
    await expect(page.getByText('The disk is filling up')).toBeVisible();
    const upload = page.getByLabel('Maximum upload size (MiB)');
    await upload.fill(String(Number(await upload.inputValue()) + 1));
    await page
      .locator('form')
      .filter({ has: page.getByRole('heading', { name: 'Trash and files' }) })
      .getByRole('button', { name: 'Save', exact: true })
      .click();
    await expect(page.getByRole('status').filter({ hasText: 'Saved.' })).toBeVisible();
    await page.getByLabel('Warn when less than this share of the disk is free (percent)').fill('7');
    await page
      .locator('form')
      .filter({ has: page.getByRole('heading', { name: 'Health' }) })
      .getByRole('button', { name: 'Save', exact: true })
      .click();
    await expect(page.getByRole('alert').filter({ hasText: 'The database did not answer.' })).toBeVisible();
    await picture(page, 'admin-notices');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('AdminView: a short and a long section in the centred column', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.goto('/admin/space-defaults');
    await expect(page.getByLabel('Default permission set for new spaces')).toBeVisible();
    await picture(page, 'admin-column-short');
    await page.goto('/admin/rules');
    await expect(page.getByRole('heading', { name: 'Retention' })).toBeVisible();
    await picture(page, 'admin-column-long');
    await checkAccessibility(page);
    await page.context().close();
  });

  // The tool rows of spec 100. Lists hold what other tests made, so each picture gets a fixed answer.
  const FIXED_PEOPLE = [
    ['Anna Visser', 'anna.visser@example.com', 'member', 'local'],
    ['Bram de Vries', 'bram@example.com', 'member', 'oidc'],
    ['Chris Jansen', 'chris@example.com', 'guest', 'local'],
  ].map(([display_name, email, type, source], i) => ({
    id: `00000000-0000-7000-8000-00000000010${i}`,
    display_name,
    email,
    type,
    source,
    status: 'active',
    last_login_at: null,
    spaces: [],
    global_permissions: [],
  }));

  test('AdminView: the tool row of Users, a filter set and More filters open', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.route('**/api/v1/admin/users?*', (route) =>
      route.fulfill({ json: { users: FIXED_PEOPLE, total: FIXED_PEOPLE.length } }),
    );
    await page.goto('/admin/users?role=administrator&status=active&sort=-email');
    await expect(page.getByRole('button', { name: 'Role: Administrator' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Status: Active' })).toBeVisible();
    await expect(page.getByRole('columnheader', { name: 'Email' })).toHaveAttribute(
      'aria-sort',
      'descending',
    );
    await picture(page, 'admin-users-filters');
    await checkAccessibility(page);
    await page.getByRole('button', { name: 'Type', exact: true }).click();
    await expect(page.getByRole('menuitemradio', { name: 'Any' })).toBeFocused();
    await picture(page, 'admin-users-chooser');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('UserDialog: proposing a new address while mail is not set up', async ({ browser }) => {
    const page = await adminPage(browser);
    await page.goto('/admin/users');
    await page.getByRole('searchbox', { name: 'Search by name or e-mail' }).fill(READER.email);
    await page.getByRole('button', { name: READER.name, exact: true }).click();
    const propose = page.getByRole('dialog').getByRole('button', { name: 'Propose a new address' });
    await propose.scrollIntoViewIfNeeded();
    await expect(propose).toBeVisible();
    // The pointer that opened the dialog would rest on a button of it, so the picture shows it at rest.
    await page.mouse.move(1100, 650);
    // The list behind the dialog says when the reader last logged in: the moment of the run.
    await fixText(page.locator('tbody td:nth-child(7)'), LAST_LOGIN);
    await picture(page, 'admin-user-address-proposal', [page.locator('tbody td:nth-child(7)')]);
    await checkAccessibility(page);
    await page.context().close();
  });

  test('AdminView: the tool row of the Audit log with a person and a time', async ({ browser }) => {
    const page = await adminPage(browser);
    const person = FIXED_PEOPLE[0]!;
    await page.route(`**/api/v1/people/${person.id}`, (route) =>
      route.fulfill({ json: { id: person.id, name: person.display_name, has_picture: false } }),
    );
    await page.goto(`/admin/audit?actor_id=${person.id}&since=2026-11-01T00:00:00.000Z`);
    const row = page.locator('.tool-row-box');
    await expect(row.getByRole('button', { name: 'Who: Anna Visser' })).toBeVisible();
    await useFixedFont(page);
    await expect(row).toHaveScreenshot('admin-audit-filters.png');
    // The panel of a field opens with the focus in its first field.
    await row.getByRole('button', { name: /^Time:/ }).click();
    await expect(row.getByLabel('From')).toBeFocused();
    await checkAccessibility(page);
    await page.context().close();
  });

  test('AdminView: Spaces filtered on the server and sorted by a column', async ({ browser }) => {
    const page = await adminPage(browser);
    const spaces = ['Handbook', 'Projects', 'Old archive'].map((name, i) => ({
      id: `00000000-0000-7000-8000-00000000020${i}`,
      key: name.toUpperCase().replace(' ', ''),
      name,
      status: i === 2 ? 'archived' : 'active',
    }));
    const totals = spaces.map((s, i) => ({
      id: s.id,
      pages: 40 - i * 15,
      bytes: (3 - i) << 20,
      last_activity: null,
      limit_mib: 0,
    }));
    await page.route('**/api/v1/admin/spaces?*', (route) =>
      route.fulfill({ json: { spaces, totals, total: 12 } }),
    );
    await page.goto('/admin/spaces?quiet_months=6&sort=-pages');
    await expect(page.getByText('3 of 12 spaces')).toBeVisible();
    await expect(page.getByRole('columnheader', { name: 'Pages' })).toHaveAttribute(
      'aria-sort',
      'descending',
    );
    await picture(page, 'admin-spaces-filters');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('AdminView: Templates and Document control while empty, with the block that makes the first', async ({
    browser,
  }) => {
    const page = await adminPage(browser);
    await page.route('**/api/v1/admin/templates*', (route) =>
      route.request().method() === 'GET' ? route.fulfill({ json: { templates: [] } }) : route.fallback(),
    );
    // The chooser of a space to save as a template is as wide as the longest name other tests made.
    await page.route('**/api/v1/spaces', (route) =>
      route.request().method() === 'GET' ? route.fulfill({ json: { spaces: [] } }) : route.fallback(),
    );
    await page.goto('/admin/templates');
    await expect(page.getByText('No templates yet', { exact: true })).toBeVisible();
    await picture(page, 'admin-templates-empty');
    await checkAccessibility(page);
    await page.route('**/api/v1/admin/workflow-templates', (route) =>
      route.request().method() === 'GET' ? route.fulfill({ json: { templates: [] } }) : route.fallback(),
    );
    await page.goto('/admin/control');
    await expect(page.getByText('No workflow templates yet', { exact: true })).toBeVisible();
    await picture(page, 'admin-document-control-empty');
    await checkAccessibility(page);
    await page.context().close();
  });
});

// Spec 088, wave SO1: the security overview, on a fixed answer with every state, sub-steps,
// counts, a count not known yet and figures, so the pictures do not follow what other tests made.
test.describe('the security overview', () => {
  const TALL_SCREEN = { width: 1280, height: 2000 };
  type State = 'done' | 'attention' | 'not_started';
  const step = (
    id: string,
    state: State,
    substeps: [string, State][],
    extra: Record<string, unknown> = {},
  ) => ({
    id,
    state,
    substeps: substeps.map(([sub, subState]) => ({ id: sub, state: subState })),
    link: { section: 'login' },
    node_fact: false,
    ...extra,
  });
  const FIXED = {
    as_of: '2026-11-23T09:00:00Z',
    attention: 2,
    groups: [
      {
        id: 'sign_in',
        steps: [
          step(
            'identity_provider',
            'not_started',
            [
              ['provider', 'not_started'],
              ['provisioning', 'not_started'],
            ],
            {
              node_fact: true,
            },
          ),
          step(
            'second_factor',
            'done',
            [
              ['rule_administrators', 'done'],
              ['rule_members', 'done'],
            ],
            {
              count: { value: 3, unit: 'accounts' },
            },
          ),
          step('two_administrators', 'done', [['two_active', 'done']], {
            count: { value: 2, unit: 'administrators' },
          }),
          step(
            'administrator_factors',
            'attention',
            [
              ['admin_second_factor', 'done'],
              ['admin_passkey', 'attention'],
            ],
            {
              count: { value: 1, unit: 'administrators_without_passkey' },
            },
          ),
        ],
      },
      {
        id: 'access',
        steps: [
          step(
            'tokens',
            'not_started',
            [
              ['admin_tokens_in_use', 'done'],
              ['tokens_in_use', 'not_started'],
            ],
            {
              count: { value: 4, unit: 'tokens' },
              figures: { administration: 1, writing: 2, assistant: 1, spaces_limited: 0, unused: 1 },
            },
          ),
        ],
      },
      {
        id: 'backups_audit',
        steps: [
          step('backup_recent', 'attention', [['backup_recent', 'attention']], {
            count: { value: null, unit: 'hours' },
          }),
          step('restore_tested', 'done', [['restore_tested', 'done']], { count: { value: 2, unit: 'days' } }),
        ],
      },
    ],
  };
  const ALL_DONE = {
    ...FIXED,
    attention: 0,
    groups: FIXED.groups.map((g) => ({
      ...g,
      steps: g.steps.map((s) => ({
        ...s,
        state: 'done',
        substeps: s.substeps.map((x) => ({ ...x, state: 'done' })),
      })),
    })),
  };

  async function overviewPage(
    browser: Browser,
    answer: unknown,
    colorScheme: 'light' | 'dark' = 'light',
  ): Promise<Page> {
    const email = `${unique('security')}@example.com`;
    await createUser(browser, email, 'member', ['use_product', 'administrator']);
    const page = await (
      await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme })
    ).newPage();
    // The band of every section follows the health of the installation; the pictures show none.
    await page.route('**/api/v1/admin/health', (route) => route.fulfill({ json: { checks: [] } }));
    await page.route('**/api/v1/admin/security-overview', (route) => route.fulfill({ json: answer }));
    await login(page, email, PASSWORD);
    return page;
  }

  async function opened(page: Page, address = '/admin/security-overview') {
    await page.goto(address);
    await expect(page.getByRole('heading', { name: 'Security overview', level: 1 })).toBeVisible();
    await page.mouse.move(0, 0);
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`AdminView: the security overview with every state, ${colorScheme}`, async ({ browser }) => {
      const page = await overviewPage(browser, FIXED, colorScheme);
      await page.setViewportSize(TALL_SCREEN);
      await opened(page);
      await expect(page.getByText('Protect every administrator')).toBeVisible();
      await picture(page, `admin-security-overview-${colorScheme}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('AdminView: the security overview with the steps that are done hidden', async ({ browser }) => {
    const page = await overviewPage(browser, FIXED);
    await page.setViewportSize(TALL_SCREEN);
    await opened(page, '/admin/security-overview?done=hidden');
    await expect(page.getByText('Have two administrators')).toHaveCount(0);
    await picture(page, 'admin-security-overview-done-hidden');
    await page.context().close();
  });

  test('AdminView: the security overview with every step done and hidden', async ({ browser }) => {
    const page = await overviewPage(browser, ALL_DONE);
    await opened(page, '/admin/security-overview?done=hidden');
    await expect(page.getByText('Every step is done.')).toBeVisible();
    await picture(page, 'admin-security-overview-all-done');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('AdminView: the security overview narrow and right to left', async ({ browser }) => {
    const page = await overviewPage(browser, FIXED);
    await page.setViewportSize(NARROW_SCREEN);
    await opened(page);
    // A narrow screen stacks the sidebar above the section: the picture is of the steps.
    await page.getByRole('heading', { name: 'Steps', level: 2 }).scrollIntoViewIfNeeded();
    await picture(page, 'admin-security-overview-narrow');
    await page.setViewportSize(TALL_SCREEN);
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await picture(page, 'admin-security-overview-rtl');
    await page.context().close();
  });
});

// Spec 111: the virus scanner in the administration, with a file that waits and one rejected.
test.describe('the virus scanner', () => {
  const held = (id: string, extra: Record<string, unknown>) => ({
    id,
    attachment_id: id,
    version: 1,
    space_id: 'b2c3d4e5-0000-4000-8000-000000000001',
    space_name: 'Engineering',
    uploaded_by: 'b2c3d4e5-0000-4000-8000-000000000002',
    uploader_name: 'Robin Example',
    finding: '',
    problem: '',
    attempts: 0,
    queued_at: '2026-12-05T09:00:00Z',
    scanned_at: null,
    trashed: false,
    ...extra,
  });
  const ANSWERING = {
    configured: true,
    protocol: 'clamd',
    answering: true,
    checked_at: '2026-12-05T09:00:00Z',
    counts: { pending: 2, rejected: 1, stuck: 0 },
    files: [
      held('a1b2c3d4-0000-4000-8000-000000000001', {
        filename: 'invoice.pdf',
        state: 'rejected',
        finding: 'Eicar-Test-Signature',
        attempts: 1,
        scanned_at: '2026-12-05T09:01:00Z',
      }),
      held('a1b2c3d4-0000-4000-8000-000000000002', {
        filename: 'minutes.docx',
        state: 'pending',
        problem: 'unreachable',
        attempts: 3,
      }),
      held('a1b2c3d4-0000-4000-8000-000000000003', { filename: 'plan.xlsx', version: 2, state: 'pending' }),
    ],
  };
  const NONE = { ...ANSWERING, configured: false, protocol: '', answering: null, checked_at: null };

  async function scannerPage(browser: Browser, answer: unknown, colorScheme: 'light' | 'dark' = 'light') {
    const email = `${unique('scanner')}@example.com`;
    await createUser(browser, email, 'member', ['use_product', 'administrator']);
    const page = await (
      await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme })
    ).newPage();
    await page.route('**/api/v1/admin/health', (route) => route.fulfill({ json: { checks: [] } }));
    // The part is off on the test installation, so every upload of the other tests opens at once.
    await page.route('**/api/v1/system/capabilities', async (route) => {
      const response = await route.fetch();
      route.fulfill({ response, json: { ...(await response.json()), virus_scanner: true } });
    });
    await page.route('**/api/v1/admin/virus-scanner', (route) => route.fulfill({ json: answer }));
    await login(page, email, PASSWORD);
    await page.goto('/admin/virus-scanner');
    await expect(page.getByRole('heading', { name: 'Virus scanner', level: 1 })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Files in quarantine', level: 2 })).toBeVisible();
    // A relative time changes its width with the day of the run, so its text is fixed.
    await fixText(page.locator('main time'), 'Dec 5, 2026');
    await page.mouse.move(0, 0);
    return page;
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`AdminView: the virus scanner with files in quarantine, ${colorScheme}`, async ({ browser }) => {
      const page = await scannerPage(browser, ANSWERING, colorScheme);
      await expect(page.getByText('Found: Eicar-Test-Signature')).toBeVisible();
      await picture(page, `admin-virus-scanner-${colorScheme}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('AdminView: the virus scanner without a scanner, narrow', async ({ browser }) => {
    const page = await scannerPage(browser, {
      ...NONE,
      counts: { pending: 0, rejected: 0, stuck: 0 },
      files: [],
    });
    await expect(page.getByText('No scanner is set up')).toBeVisible();
    await picture(page, 'admin-virus-scanner-none');
    await page.setViewportSize(NARROW_SCREEN);
    await page.getByRole('heading', { name: 'Files in quarantine', level: 2 }).scrollIntoViewIfNeeded();
    await picture(page, 'admin-virus-scanner-narrow');
    await page.context().close();
  });
});

// Spec 112: the page Cryptography, with a fixed answer so the picture does not follow the clock,
// the keys of the run or what the test servers negotiated.
test.describe('the page Cryptography', () => {
  // Taller than the other pages' 1300: the page has five parts, and the picture shows them all.
  const TALL_SCREEN = { width: 1280, height: 2000 };
  const FIXED = {
    signing: {
      algorithm: 'slh-dsa-shake-256s',
      standard: 'FIPS 205',
      category: 5,
      public_key_bytes: 64,
      signature_bytes: 29792,
      switched: true,
      from_seq: 1204,
      keys: [
        {
          from_seq: 1,
          public_key_start: '3f9a0c',
          installation: true,
          endorsed: true,
          algorithm: 'ed25519',
          id: '3f9a0c71d2e4b856',
          made_at: null,
          read_only: true,
        },
        {
          from_seq: 1204,
          public_key_start: 'b71e44',
          installation: true,
          endorsed: true,
          algorithm: 'slh-dsa-shake-256s',
          id: 'b71e4409aa5c3d12',
          made_at: '2026-12-01T09:00:00Z',
          read_only: false,
        },
      ],
    },
    files: {
      layers: ['aes-256-gcm', 'xchacha20-poly1305'],
      key_commitment: 'hkdf-sha-256',
      writing_cascade: true,
      move: { seen: 412, total: 1890, moved: 398, all_at: null },
    },
    secrets: {
      layers: ['aes-256-gcm', 'xchacha20-poly1305'],
      writing_cascade: true,
      move: { moved: 37, left: 0, checked_at: '2026-12-01T10:05:00Z' },
      file_key_wrap: 'aes-256-gcm+xchacha20-poly1305',
      key_id: '5c2d8e1f',
      keys_loaded: 1,
    },
    passwords: {
      algorithm: 'argon2id',
      memory_kib: 19456,
      time: 2,
      threads: 1,
      salt_bytes: 16,
      key_bytes: 32,
    },
    symmetric: [
      { use: 'session_tokens', algorithm: 'sha-256', bits: 256 },
      { use: 'webhook_signatures', algorithm: 'hmac-sha-256', bits: 256 },
      { use: 'fingerprints', algorithm: 'hmac-sha-256', bits: 256 },
      { use: 'key_derivation', algorithm: 'hkdf-sha-256', bits: 256 },
      { use: 'audit_chain', algorithm: 'sha-256', bits: 256 },
    ],
    outgoing: [
      {
        kind: 'https',
        host: 'hooks.example.com',
        version: 'TLS 1.3',
        key_exchange: 'X25519MLKEM768',
        cipher_suite: 'TLS_AES_128_GCM_SHA256',
        observed_at: '2026-12-01T10:00:00Z',
      },
      {
        kind: 'postgres',
        host: 'db.example.com',
        version: 'TLS 1.3',
        key_exchange: 'X25519',
        cipher_suite: 'TLS_AES_256_GCM_SHA384',
        observed_at: '2026-12-01T10:00:00Z',
      },
      {
        kind: 'smtp',
        host: 'mail.example.com',
        version: 'TLS 1.2',
        key_exchange: 'X25519',
        cipher_suite: 'TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384',
        observed_at: '2026-12-01T10:00:00Z',
      },
    ],
    incoming: { terminated_by: 'proxy', public_https: true, trusted_proxies: 1 },
  };

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`AdminCryptographyView: every part of the page, ${colorScheme}`, async ({ browser }) => {
      const email = `${unique('cryptography')}@example.com`;
      await createUser(browser, email, 'member', ['use_product', 'administrator']);
      const page = await (
        await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme })
      ).newPage();
      await page.route('**/api/v1/admin/health', (route) => route.fulfill({ json: { checks: [] } }));
      await page.route('**/api/v1/admin/cryptography', (route) => route.fulfill({ json: FIXED }));
      await login(page, email, PASSWORD);
      await page.setViewportSize(TALL_SCREEN);
      await page.goto('/admin/cryptography');
      await expect(page.getByRole('heading', { name: 'Cryptography', level: 1 })).toBeVisible();
      await expect(page.getByText('A mail server uses TLS 1.2')).toBeVisible();
      await page.mouse.move(0, 0);
      await picture(page, `admin-cryptography-${colorScheme}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }
});

// Spec 094: what a person without access sees, as the space chose, and where it is chosen.
test.describe('the screen of someone without access', () => {
  test('NoAccess: a page someone may not see, with and without asking, wide and narrow', async ({
    browser,
  }) => {
    const setup = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(setup, ADMIN.email, ADMIN.password);
    const created = await setup.request.post('/api/v1/spaces', {
      data: { key: 'CLOSED', name: 'Closed space' },
    });
    expect(created.status(), await created.text()).toBe(201);
    const space = (await created.json()) as { id: string };
    const page = await publishedPage(setup, space.id, 'Budget 2027', 'Numbers.');
    for (const [answer, name] of [
      ['no_access_ask', 'no-access-ask'],
      ['no_access', 'no-access'],
    ] as const) {
      const set = await setup.request.put(`/api/v1/spaces/${space.id}/access-answer`, { data: { answer } });
      expect(set.ok(), await set.text()).toBeTruthy();
      for (const [viewport, suffix] of [
        [{ width: 1280, height: 720 }, ''],
        [{ width: 360, height: 720 }, '-narrow'],
      ] as const) {
        const context = await browser.newContext({ baseURL: 'http://localhost:8080', viewport });
        const reader = await context.newPage();
        await login(reader, READER.email, PASSWORD);
        await reader.goto(`/pages/${page}`);
        await expect(
          reader.getByRole('heading', { name: "You don't have access to this page" }),
        ).toBeVisible();
        await expect(reader.getByRole('button', { name: 'Ask for access' })).toHaveCount(
          answer === 'no_access_ask' ? 1 : 0,
        );
        // The address is never replaced: the canonical one would hold the key (rule 25).
        expect(new URL(reader.url()).pathname).toBe(`/pages/${page}`);
        await expect(reader.getByText('Budget 2027')).toHaveCount(0);
        await picture(reader, `${name}${suffix}`);
        await checkAccessibility(reader);
        await context.close();
      }
    }
    await setup.goto('/spaces/CLOSED/settings?section=no-access');
    await expect(
      setup.getByRole('heading', { name: 'When someone cannot see this', level: 1 }),
    ).toBeVisible();
    await expect(setup.getByRole('radio', { name: /^No access(?!,)/ })).toBeChecked();
    await picture(setup, 'space-settings-no-access');
    await checkAccessibility(setup);
    await setup.context().close();
  });
});

// The settings of a space as blueprint 03 arranges them (spec 083). One space with a fixed key and
// one person with a fixed name, so the badge, the animal and the pictures of people never change.
test.describe('the settings of a space as blueprint 03 arranges them', () => {
  test.describe.configure({ mode: 'serial' });
  const KEY = 'TIDY';
  const TALL_SCREEN = { width: 1280, height: 1300 };
  const SHORT_SCREEN = { width: 1280, height: 520 };
  const KEEPER = { email: `${unique('keeper')}@example.com`, name: 'Robin Vos' };
  const LOOKER = { email: `${unique('looker')}@example.com`, name: 'Sam de Wit' };
  let spaceId = '';

  test.beforeAll(async ({ browser }) => {
    const keeper = await createNamedUser(browser, KEEPER.email, KEEPER.name);
    const looker = await createNamedUser(browser, LOOKER.email, LOOKER.name);
    const { api, close } = await adminRequest(browser);
    const made = await api.post('/api/v1/spaces', { data: { key: KEY, name: 'Team handbook' } });
    expect(made.status(), await made.text()).toBe(201);
    spaceId = ((await made.json()) as { id: string }).id;
    for (const [id, permissions] of [
      [
        keeper,
        [
          'space.view',
          'space.administer',
          'space.manage_access',
          'space.look',
          'space.statuses',
          'space.approvals',
          'space.labels',
          'space.workflows',
          'space.audit',
          'space.templates',
          'space.automation',
          'page.create',
        ],
      ],
      [looker, ['space.view', 'space.look']],
    ] as const) {
      const res = await api.put(`/api/v1/spaces/${spaceId}/grants`, {
        data: { subject: { type: 'user', id }, permissions },
      });
      expect(res.status(), await res.text()).toBe(204);
    }
    await close();
  });

  async function pageOf(browser: Browser, who: { email: string }): Promise<Page> {
    const page = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(page, who.email, PASSWORD);
    return page;
  }

  /** Opens an entry and waits for its title; the pointer rests outside the sidebar. */
  async function openEntry(page: Page, address: string, title: string) {
    await page.goto(`/spaces/${KEY}${address}`);
    await expect(page.getByRole('heading', { name: title, level: 1 })).toBeVisible();
    await page.mouse.move(900, 600);
  }

  /** Folds or unfolds a group, and waits until the person's preferences hold it. */
  async function toggle(page: Page, group: string) {
    const saved = page.waitForResponse(
      (r) => r.url().includes('/me/preferences') && r.request().method() === 'PUT',
    );
    await page.getByRole('button', { name: group, exact: true }).click();
    await saved;
    await page.mouse.move(900, 600);
  }

  test('SpaceSettingsView: the sidebar, one group shut', async ({ browser }) => {
    const page = await pageOf(browser, KEEPER);
    await page.setViewportSize(TALL_SCREEN);
    await openEntry(page, '/settings?section=features', 'Features');
    await toggle(page, 'Look');
    await picture(page, 'space-settings-sidebar');
    await picture(page, 'space-features');
    await checkAccessibility(page);
    await toggle(page, 'Look');
    await page.context().close();
  });

  test('SpaceSettingsView: the sidebar scrolled to an entry deep in Connections', async ({ browser }) => {
    const page = await pageOf(browser, KEEPER);
    await page.setViewportSize(SHORT_SCREEN);
    await openEntry(page, '/settings/webhooks', 'Webhooks');
    await picture(page, 'space-settings-scrolled');
    await page.context().close();
  });

  test('SpaceSettingsView: the jump field, a match by an old name and none', async ({ browser }) => {
    const page = await pageOf(browser, KEEPER);
    await openEntry(page, '/settings?section=layout', 'Layout');
    await picture(page, 'space-layout');
    const jump = page.getByRole('searchbox', { name: 'Jump to a setting' });
    await jump.fill('key');
    await picture(page, 'space-settings-jump');
    await jump.fill('nothing like this');
    await expect(page.getByText('No setting has that name.')).toBeVisible();
    await picture(page, 'space-settings-jump-none');
    await page.context().close();
  });

  test('SpaceSettingsView: Details at rest, changed, and for someone who sets the look', async ({
    browser,
  }) => {
    const page = await pageOf(browser, KEEPER);
    await openEntry(page, '/settings?section=details', 'Details');
    await expect(page.locator('.avatar-stack')).toBeVisible();
    await picture(page, 'space-details');
    await page.getByText('More details').click();
    await page.getByLabel('Name', { exact: true }).fill('Team handbook, renamed');
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();
    await page.mouse.move(900, 600);
    await picture(page, 'space-details-changed');
    await checkAccessibility(page);
    await page.context().close();
    const looker = await pageOf(browser, LOOKER);
    await openEntry(looker, '/settings?section=details', 'Details');
    await expect(looker.getByLabel('Home page')).toBeVisible();
    await picture(looker, 'space-details-look');
    await looker.context().close();
  });

  test('SpaceSettingsView: Statuses and approvals', async ({ browser }) => {
    const page = await pageOf(browser, KEEPER);
    await openEntry(page, '/settings?section=statuses', 'Statuses and approvals');
    await expect(page.getByRole('heading', { name: 'Approval before publishing' })).toBeVisible();
    await picture(page, 'space-statuses');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('SpaceSettingsView: Archive the space, archived, and Delete the space', async ({ browser }) => {
    const page = await pageOf(browser, KEEPER);
    await openEntry(page, '/settings?section=archive', 'Archive the space');
    await picture(page, 'space-archive');
    const archived = await page.request.post(`/api/v1/spaces/${spaceId}/archive`);
    expect(archived.ok(), await archived.text()).toBeTruthy();
    await openEntry(page, '/settings?section=archive', 'Archive the space');
    await expect(page.getByRole('button', { name: 'Restore the space' })).toBeVisible();
    await picture(page, 'space-archive-restore');
    const restored = await page.request.post(`/api/v1/spaces/${spaceId}/unarchive`);
    expect(restored.ok(), await restored.text()).toBeTruthy();
    await openEntry(page, '/settings?section=delete', 'Delete the space');
    await picture(page, 'space-delete');
    await picture(page, 'space-settings-column-short');
    await page.context().close();
  });

  test('SpaceSettingsView: Pages still to write, with rows and empty', async ({ browser }) => {
    const page = await pageOf(browser, KEEPER);
    await openEntry(page, '/settings?section=placeholders', 'Pages still to write');
    await expect(page.getByText('When a page links to a title')).toBeVisible();
    await picture(page, 'space-placeholders-empty');
    // Rows need pages that link to titles nobody started; the answer is fixed instead.
    const source = { id: '00000000-0000-7000-8000-000000000001', title: 'Onboarding' };
    await page.route('**/api/v1/spaces/*/placeholders', (route) =>
      route.fulfill({
        json: {
          placeholders: [
            { title: 'Expense policy', source },
            { title: 'Meeting notes', source: { ...source, title: 'How we meet' } },
          ],
        },
      }),
    );
    await openEntry(page, '/settings?section=placeholders', 'Pages still to write');
    await expect(page.getByRole('table')).toBeVisible();
    await picture(page, 'space-placeholders');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('SpaceSettingsView: Permissions and Content at full width', async ({ browser }) => {
    const page = await pageOf(browser, KEEPER);
    await openEntry(page, '/content', 'Content');
    await picture(page, 'space-settings-full', [page.locator('table')]);
    await page.context().close();
  });

  test('SpaceSettingsView: Content with restricted pages nobody can open, and Recover', async ({
    browser,
  }) => {
    const page = await pageOf(browser, KEEPER);
    // Nobody left this space; the answer is fixed, and so is the time it is read at (spec 114).
    const now = new Date('2026-12-01T12:00:00Z');
    await page.clock.setFixedTime(now);
    const daysAgo = (days: number) => new Date(now.getTime() - days * 86_400_000).toISOString();
    await page.route('**/api/v1/spaces/*/orphaned-pages', (route) =>
      route.fulfill({
        json: {
          pages: [
            { id: '00000000-0000-7000-8000-0000000000a1', updated_at: daysAgo(3) },
            { id: '00000000-0000-7000-8000-0000000000a2', updated_at: daysAgo(40) },
          ],
        },
      }),
    );
    await openEntry(page, '/content', 'Content');
    await expect(page.getByText('2 restricted pages have nobody left who can open them')).toBeVisible();
    await picture(page, 'space-content-orphaned', [page.locator('table')]);
    await checkAccessibility(page);
    await page.getByRole('button', { name: 'Recover' }).first().click();
    await expect(page.getByRole('dialog', { name: 'Recover a restricted page' })).toBeVisible();
    // Only the times in the table move with the run; a mask over the table would cover the dialog.
    // Their width moves the columns, so they get the text a fresh run shows.
    await fixText(page.locator('table time'), 'now');
    await picture(page, 'space-content-recover', [page.locator('table time')]);
    await checkAccessibility(page);
    await page.context().close();
  });

  test('SpaceSettingsView: People with a kind chosen, and Content with its tool row', async ({ browser }) => {
    const page = await pageOf(browser, KEEPER);
    await openEntry(page, '/settings?section=people&kind=person', 'People');
    await expect(page.getByRole('button', { name: 'Kind: People' })).toBeVisible();
    await expect(page.getByText(LOOKER.name, { exact: true })).toBeVisible();
    await picture(page, 'space-settings-people');
    await checkAccessibility(page);
    // Nothing in this space is restricted: the table keeps its heading row with one sentence.
    await openEntry(page, '/content?label=tidy&restricted=1&sort=changed', 'Content');
    await expect(page.getByText('No page fits these filters.')).toBeVisible();
    await expect(page.getByRole('columnheader', { name: 'Last change' })).toHaveAttribute(
      'aria-sort',
      'descending',
    );
    await picture(page, 'content-filters');
    await checkAccessibility(page);
    await page.context().close();
  });
});

// Spec 089: the installation's header and footer, in the administration and on a page. The
// header and footer are one value for the whole installation, so each test empties them again.
test.describe("the installation's header and footer", () => {
  const BAND = '/api/v1/admin/header-footer';
  const classification = {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        attrs: { align: 'center' },
        content: [
          { type: 'status', attrs: { color: 'blue', text: 'Internal' } },
          { type: 'text', text: ' For staff of this organisation only.' },
        ],
      },
    ],
  };
  const contact = {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        content: [
          { type: 'text', text: 'Questions about this wiki: ' },
          {
            type: 'text',
            text: 'the help desk',
            marks: [{ type: 'link', attrs: { href: 'mailto:help@example.org' } }],
          },
          { type: 'text', text: ' or the ' },
          {
            type: 'text',
            text: 'guide',
            marks: [{ type: 'link', attrs: { href: 'https://help.example.org/wiki' } }],
          },
          { type: 'text', text: '.' },
        ],
      },
    ],
  };

  async function setBand(browser: Browser, header: unknown, footer: unknown) {
    const { api, close } = await adminRequest(browser);
    const res = await api.put(BAND, { data: { header, footer } });
    expect(res.ok(), await res.text()).toBeTruthy();
    await close();
  }

  test.afterEach(async ({ browser }) => setBand(browser, null, null));

  async function administrator(browser: Browser, colorScheme: 'light' | 'dark' = 'light'): Promise<Page> {
    const page = await (
      await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme })
    ).newPage();
    await login(page, ADMIN.email, ADMIN.password);
    return page;
  }

  /** A page of a space made for the picture, with paragraphs of text; the key sets its animal. */
  async function bandPage(page: Page, key: string, paragraphs: string[]) {
    const created = await page.request.post('/api/v1/spaces', {
      data: { key, name: 'Staff handbook' },
    });
    expect(created.status(), await created.text()).toBe(201);
    const space = (await created.json()) as { id: string };
    const id = await publishedPage(page, space.id, 'Opening hours', paragraphs[0] ?? '');
    const document = {
      type: 'doc',
      content: paragraphs.map((text) => ({ type: 'paragraph', content: [{ type: 'text', text }] })),
    };
    const updated = await page.request.post(`/api/v1/pages/${id}/publish`, {
      data: { title: 'Opening hours', document, base_version: 1 },
    });
    expect(updated.ok(), await updated.text()).toBeTruthy();
    return id;
  }

  test('AdminView: header and footer, empty and with a change', async ({ browser }) => {
    const page = await administrator(browser);
    await page.goto('/admin/header-footer');
    await expect(page.getByRole('textbox', { name: 'Header' })).toBeVisible();
    await picture(page, 'admin-header-footer');
    await checkAccessibility(page);
    await page.getByRole('textbox', { name: 'Header' }).click();
    await page.keyboard.type('Internal: for staff of this organisation only.');
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();
    await picture(page, 'admin-header-footer-changed');
    await page.context().close();
  });

  test('AdminView: header and footer refused, with the notice that names the footer', async ({ browser }) => {
    const page = await administrator(browser);
    await page.route(BAND, (route) =>
      route.request().method() === 'PUT'
        ? route.fulfill({
            status: 400,
            json: {
              error: {
                code: 'invalid',
                message: 'Some answers need a change.',
                fields: [
                  {
                    field: 'footer',
                    problem: 'link_not_allowed',
                    message: 'The footer cannot be stored.',
                  },
                ],
              },
            },
          })
        : route.fallback(),
    );
    await page.goto('/admin/header-footer');
    await page.getByRole('textbox', { name: 'Footer' }).click();
    await page.keyboard.type('Questions: the help desk');
    await page.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.getByRole('alert').filter({ hasText: 'The footer was not saved' })).toBeVisible();
    await picture(page, 'admin-header-footer-refused');
    await checkAccessibility(page);
    await page.context().close();
  });

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`PageView: the installation's header and footer on a short page, ${colorScheme}`, async ({
      browser,
    }) => {
      await setBand(browser, classification, contact);
      const page = await administrator(browser, colorScheme);
      await page.goto(
        `/pages/${await bandPage(page, `HFSHORT${colorScheme.toUpperCase()}`, ['We are open from nine to five on working days.'])}`,
      );
      await expect(
        page.getByRole('region', { name: 'Note from this installation, below the page' }),
      ).toBeVisible();
      await picture(page, `page-header-footer-short-${colorScheme}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test("PageView: the installation's header and footer on a long page, and narrow right to left", async ({
    browser,
  }) => {
    await setBand(browser, classification, contact);
    const page = await administrator(browser);
    const lines = Array.from(
      { length: 12 },
      (_, i) => `Paragraph ${i + 1} of the opening hours: who is in, when the doors open, and whom to call.`,
    );
    await page.goto(`/pages/${await bandPage(page, 'HFLONG', lines)}`);
    await expect(
      page.getByRole('region', { name: 'Note from this installation, above the page' }),
    ).toBeVisible();
    await picture(page, 'page-header-footer-long');
    await page.setViewportSize(NARROW_SCREEN);
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await page
      .getByRole('region', { name: 'Note from this installation, below the page' })
      .scrollIntoViewIfNeeded();
    await picture(page, 'page-header-footer-narrow-rtl');
    await page.context().close();
  });
});

// Spec 102: tokens for the person and for the administrator. The answers are fixed and the clock
// stands still, so a date or "2 days ago" never moves a picture.
test.describe('the screens of tokens', () => {
  const NOW = new Date('2026-11-24T12:00:00Z');
  const DAY_MS = 86_400_000;
  const TALL_SCREEN = { width: 1280, height: 1100 };
  const at = (days: number) => new Date(NOW.getTime() + days * DAY_MS).toISOString();
  const LONG_NAME = 'Nightly export of the engineering handbook to the archive server in the basement';
  const MINE = [
    {
      id: '00000000-0000-0000-0000-000000000001',
      name: 'Assistant on my laptop',
      can_write: true,
      scopes: ['content:read', 'content:write', 'people:read', 'account:read'],
      style: 'classic',
      spaces: ['00000000-0000-0000-0000-0000000000a1'],
      assistant: true,
      created_at: at(-3),
      expires_at: at(87),
      last_used_at: at(-2),
    },
    {
      id: '00000000-0000-0000-0000-000000000002',
      name: LONG_NAME,
      can_write: false,
      scopes: ['content:read', 'content:export', 'people:read', 'account:read'],
      style: 'classic',
      spaces: [],
      assistant: false,
      created_at: at(-40),
      expires_at: at(325),
      last_used_at: null,
    },
    {
      id: '00000000-0000-0000-0000-000000000005',
      name: 'comment bot',
      can_write: false,
      scopes: ['page:read', 'comment:read', 'comment:write'],
      style: 'granular',
      spaces: [],
      assistant: false,
      created_at: at(-60),
      expires_at: at(200),
      last_used_at: at(-4),
    },
  ];
  const owner = (name: string, type = 'member', active = true) => ({
    id: '00000000-0000-0000-0000-0000000000b1',
    display_name: name,
    email: `${name.toLowerCase().replaceAll(' ', '.')}@example.com`,
    type,
    active,
  });
  const EVERY = [
    { ...MINE[2], spaces: [], revoked_at: null, ended: false, owner: owner('Anna Visser') },
    {
      ...MINE[1],
      spaces: [],
      revoked_at: null,
      ended: false,
      owner: owner('Anna Visser'),
    },
    {
      ...MINE[0],
      spaces: [{ id: '00000000-0000-0000-0000-0000000000a1', name: 'Engineering Handbook' }],
      revoked_at: null,
      ended: false,
      owner: owner('Bram de Wit'),
    },
    {
      id: '00000000-0000-0000-0000-000000000003',
      name: 'nightly backup check',
      scopes: ['content:read', 'admin:read'],
      style: 'classic',
      spaces: [],
      assistant: false,
      created_at: at(-300),
      expires_at: at(12),
      last_used_at: at(-1),
      revoked_at: null,
      ended: false,
      owner: { ...owner('Backup script', 'service'), email: 'service-1@service.invalid' },
    },
    {
      id: '00000000-0000-0000-0000-000000000004',
      name: 'old deploy key',
      scopes: ['content:read', 'content:write'],
      style: 'classic',
      spaces: [],
      assistant: false,
      created_at: at(-200),
      expires_at: at(100),
      last_used_at: at(-30),
      revoked_at: at(-5),
      ended: true,
      owner: owner('Carla Smit', 'member', false),
    },
  ];

  async function tokensPage(
    browser: Browser,
    perms: string[],
    mine: unknown[],
    colorScheme: 'light' | 'dark' = 'light',
  ): Promise<Page> {
    const email = `${unique('tokens')}@example.com`;
    await createUser(browser, email, 'member', perms);
    const page = await (
      await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme })
    ).newPage();
    await page.clock.setFixedTime(NOW);
    await page.route('**/api/v1/admin/health', (route) => route.fulfill({ json: { checks: [] } }));
    await page.route('**/api/v1/me/tokens', (route) =>
      route.request().method() === 'GET'
        ? route.fulfill({ json: { tokens: mine, limit: 25 } })
        : route.fallback(),
    );
    await page.route('**/api/v1/admin/tokens?*', (route) =>
      route.fulfill({ json: { tokens: EVERY, total: EVERY.length } }),
    );
    await login(page, email, PASSWORD);
    return page;
  }

  async function mine(page: Page) {
    await page.goto('/me/tokens');
    await expect(page.getByRole('heading', { name: 'Tokens', level: 1 })).toBeVisible();
    await page.mouse.move(0, 0);
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`TokensView: your tokens with a long name, an unused token and the two buttons, ${colorScheme}`, async ({
      browser,
    }) => {
      const page = await tokensPage(browser, ['use_product'], MINE, colorScheme);
      await mine(page);
      await expect(page.getByText(LONG_NAME)).toBeVisible();
      await picture(page, colorScheme === 'light' ? 'account-tokens' : 'account-tokens-dark');
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('TokensView: your tokens narrow and right to left', async ({ browser }) => {
    const page = await tokensPage(browser, ['use_product'], MINE);
    await page.setViewportSize(NARROW_SCREEN);
    await mine(page);
    await picture(page, 'account-tokens-narrow');
    await page.setViewportSize(TALL_SCREEN);
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await picture(page, 'account-tokens-rtl');
    await page.context().close();
  });

  test('TokensView: no tokens yet', async ({ browser }) => {
    const page = await tokensPage(browser, ['use_product'], []);
    await mine(page);
    await expect(page.getByText('You have no tokens.')).toBeVisible();
    await picture(page, 'account-tokens-none');
    await page.context().close();
  });

  /** Pictures of what stands on the page, light, dark, narrow and right to left (spec 129). */
  async function fourPictures(page: Page, name: string, height: number) {
    await page.setViewportSize({ width: TALL_SCREEN.width, height });
    await page.mouse.move(0, 0);
    await picture(page, name);
    await page.emulateMedia({ colorScheme: 'dark' });
    await picture(page, `${name}-dark`);
    await page.emulateMedia({ colorScheme: 'light' });
    await page.setViewportSize({ width: NARROW_SCREEN.width, height });
    await picture(page, `${name}-narrow`);
    await page.setViewportSize({ width: TALL_SCREEN.width, height });
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await picture(page, `${name}-rtl`);
    await page.evaluate(() => document.documentElement.removeAttribute('dir'));
  }

  /** The height that shows the whole matrix of granular scopes. */
  const MATRIX_HEIGHT = 3200;

  for (const [who, suffix, perms] of [
    ['a member', '', ['use_product']],
    ['an administrator', '-admin', ['use_product', 'administrator']],
  ] as const) {
    test(`TokensView: the Create token dialog in both styles, as ${who}`, async ({ browser }) => {
      const page = await tokensPage(browser, [...perms], MINE);
      await mine(page);
      await page.getByRole('button', { name: 'Create token' }).click();
      const dialog = page.getByRole('dialog', { name: 'Create token' });
      await expect(dialog.getByRole('radio', { name: /^Classic/ })).toBeChecked();
      await fourPictures(page, `account-token-create${suffix}`, 1500);
      await checkAccessibility(page);
      await dialog.getByRole('radio', { name: /^Granular/ }).check();
      await expect(dialog.getByRole('checkbox', { name: 'Comments: read' })).toBeChecked();
      await expect(dialog.getByRole('checkbox', { name: 'Users: read' })).toHaveCount(suffix ? 1 : 0);
      await fourPictures(page, `account-token-create-granular${suffix}`, MATRIX_HEIGHT);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test("AdminView: the Create token dialog of a service account's token", async ({ browser }) => {
    const page = await tokensPage(browser, ['use_product', 'administrator'], MINE);
    await page.route('**/api/v1/admin/users?type=service', (route) =>
      route.fulfill({
        json: { users: [{ id: '00000000-0000-0000-0000-0000000000c1', display_name: 'Backup script' }] },
      }),
    );
    await page.goto('/admin/service-accounts');
    await page.getByRole('button', { name: 'New token' }).click();
    await expect(page.getByRole('dialog', { name: 'Create token' }).getByLabel('Name')).toHaveValue(
      'Service token',
    );
    await fourPictures(page, 'admin-service-token-create', 1700);
    await checkAccessibility(page);
    await page.context().close();
  });

  test('ConsentView: an app that asks for granular scopes', async ({ browser }) => {
    const asked = ['page:read', 'page:write', 'comment:read', 'comment:write', 'space:read'];
    const page = await tokensPage(browser, ['use_product'], MINE);
    await page.route('**/api/v1/oauth/consent?*', (route) =>
      route.fulfill({
        json: {
          consent: {
            client: {
              id: 'desk',
              name: 'Desk assistant',
              kind: 'registered',
              host: '',
              redirect_host: '127.0.0.1:33418',
              local_only: false,
              trusted_admin: false,
            },
            requested: asked,
            offered: asked,
            read_only: false,
            days: [7, 30, 90],
            default_days: 30,
            ticket: 'picture',
          },
        },
      }),
    );
    await page.goto('/oauth/authorize?client_id=desk');
    await expect(page.getByRole('group', { name: 'Comments' })).toBeVisible();
    await fourPictures(page, 'consent-granular', 1300);
    await checkAccessibility(page);
    await page.context().close();
  });
  test('TokensView: the confirmation of Revoke all tokens', async ({ browser }) => {
    const page = await tokensPage(browser, ['use_product'], MINE);
    await mine(page);
    await page.getByRole('button', { name: 'Revoke all tokens' }).click();
    await expect(page.getByRole('dialog', { name: 'Revoke all tokens' })).toContainText('3 tokens');
    await picture(page, 'account-tokens-revoke-all');
    await page.context().close();
  });

  async function every(page: Page) {
    await page.goto('/admin/tokens');
    await expect(page.getByRole('heading', { name: 'Tokens', level: 1 })).toBeVisible();
    await expect(page.getByText('nightly backup check')).toBeVisible();
    await page.mouse.move(0, 0);
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`AdminView: every token, with an ended one, one that ends soon and a service account's, ${colorScheme}`, async ({
      browser,
    }) => {
      const page = await tokensPage(browser, ['use_product', 'administrator'], MINE, colorScheme);
      await page.setViewportSize(TALL_SCREEN);
      await every(page);
      await picture(page, colorScheme === 'light' ? 'admin-tokens' : 'admin-tokens-dark');
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('AdminView: every token narrow and right to left', async ({ browser }) => {
    const page = await tokensPage(browser, ['use_product', 'administrator'], MINE);
    await page.setViewportSize(NARROW_SCREEN);
    await every(page);
    await page.getByRole('table').scrollIntoViewIfNeeded();
    await picture(page, 'admin-tokens-narrow');
    await page.setViewportSize(TALL_SCREEN);
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await picture(page, 'admin-tokens-rtl');
    await page.context().close();
  });

  test("AdminView: revoking someone else's token", async ({ browser }) => {
    const page = await tokensPage(browser, ['use_product', 'administrator'], MINE);
    await page.setViewportSize(TALL_SCREEN);
    await every(page);
    await page
      .getByRole('row', { name: /Assistant on my laptop/ })
      .getByRole('button', { name: 'Revoke' })
      .click();
    await expect(page.getByRole('dialog', { name: 'Revoke token' })).toContainText('Bram de Wit');
    await picture(page, 'admin-token-revoke');
    await checkAccessibility(page);
    await page.context().close();
  });
});

// Spec 104: the Welcome space and its example people. It is made, pictured and removed in one
// go, so the pictures before and the suites after see an installation without it.
test.describe('the Welcome space', () => {
  test.describe.configure({ mode: 'serial' });

  test('WelcomeSpace: its home, a page people wrote together, its history and the section', async ({
    browser,
  }) => {
    const page = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(page, ADMIN.email, ADMIN.password);
    const made = await page.request.post('/api/v1/admin/example-space');
    expect(made.status(), await made.text()).toBe(201);
    // The dates in the pages are counted from the day of the run; fixed text keeps the picture.
    const fixDates = () => fixText(page.locator('.prose time.date-mark'), 'Dec 5, 2026');
    // The example tells its owner of mentions and tasks while the pictures are taken, so the
    // number on the bell depends on how far the worker got.
    const hideBell = async () => {
      const bell = page.locator('.bell-number');
      await expect(bell).toBeAttached();
      // Through the element itself: the policy of the app allows no style sheet of the test.
      await bell.evaluateAll((all) =>
        all.forEach((element) => ((element as HTMLElement).style.visibility = 'hidden')),
      );
    };

    await page.goto('/spaces/WELCOME');
    await expect(page.getByRole('heading', { level: 1, name: 'Welcome to Kenwerk' })).toBeVisible();
    await checkAccessibility(page);
    await hideBell();
    await picture(page, 'welcome-home');

    const tree = page.getByRole('navigation', { name: 'Pages' });
    await tree.getByRole('link', { name: 'Write together', exact: true }).click();
    await expect(page.getByText('Found it, thank you.')).toBeVisible();
    // Away from the tree, so no card of the row it clicked stays open.
    await page.mouse.move(700, 300);
    await fixDates();
    await checkAccessibility(page);
    await hideBell();
    await picture(page, 'welcome-write-together', [page.locator('time:not(.date-mark)')]);

    await page.goto(`${page.url()}/history`);
    await expect(page.locator('main')).toContainText('Lena Okoro (example person)');
    // The names of the authors stay in the picture; only the times of the run are fixed.
    await fixText(page.locator('td .muted'), 'Nov 1, 2026, 12:00');
    await hideBell();
    await picture(page, 'welcome-history');

    await page.goto('/admin/settings');
    const section = page
      .locator('section')
      .filter({ has: page.getByRole('heading', { name: 'Example space' }) });
    await expect(section.getByRole('button', { name: 'Remove the example space' })).toBeVisible();
    await fixText(section.locator('p').nth(1), 'Added by an administrator on Nov 1, 2026, 12:00.');
    await section.scrollIntoViewIfNeeded();
    await hideBell();
    await picture(page, 'welcome-admin-section');

    // Once it is removed, only Add fits (spec 104).
    const removed = await page.request.delete('/api/v1/admin/example-space');
    expect(removed.status(), await removed.text()).toBe(200);
    await page.goto('/admin/settings');
    await expect(section.getByRole('button', { name: 'Add example space' })).toBeVisible();
    await expect(section.getByRole('button', { name: 'Remove the example space' })).toHaveCount(0);
    await fixText(section.locator('p').nth(1), 'Removed on Nov 1, 2026, 12:00.');
    await section.scrollIntoViewIfNeeded();
    await hideBell();
    await picture(page, 'welcome-admin-section-removed');
    await page.context().close();
  });
});

// Help beside the screen and the way to the administrators (spec 107). One reader with a fixed
// name, so the top bar looks the same in every run. The contact page is one value for the whole
// installation, so it is left as a new installation has it.
test.describe('help and the contact page', () => {
  test.describe.configure({ mode: 'serial' });
  const HELPED = { email: `${unique('helped')}@example.com`, name: 'Kim Bakker' };
  const owned = {
    type: 'doc',
    content: [
      {
        type: 'paragraph',
        content: [
          { type: 'text', text: 'Call the service desk on 1234, or write to ' },
          {
            type: 'text',
            text: 'the help desk',
            marks: [{ type: 'link', attrs: { href: 'mailto:help@example.org' } }],
          },
          { type: 'text', text: '.' },
        ],
      },
    ],
  };

  async function setContact(browser: Browser, message: unknown) {
    const { api, close } = await adminRequest(browser);
    const res = await api.put('/api/v1/admin/contact', { data: { message, form_enabled: true } });
    expect(res.ok(), await res.text()).toBeTruthy();
    await close();
  }

  async function helpedPage(browser: Browser, viewport = { width: 1280, height: 720 }) {
    const context = await browser.newContext({ baseURL: 'http://localhost:8080', viewport });
    const page = await context.newPage();
    await login(page, HELPED.email, PASSWORD);
    return page;
  }

  /** The contact page as if mail were set up, which the test server never has. */
  async function withMail(page: Page) {
    await page.route('**/api/v1/contact', async (route) => {
      const real = await route.fetch();
      await route.fulfill({ response: real, json: { ...(await real.json()), mail_ready: true } });
    });
  }

  test.beforeAll(async ({ browser }) => {
    await createNamedUser(browser, HELPED.email, HELPED.name);
  });
  test.afterAll(async ({ browser }) => setContact(browser, null));

  test('ContactView: the standard message, and the form that waits for mail', async ({ browser }) => {
    await setContact(browser, null);
    const page = await helpedPage(browser);
    await page.goto('/contact');
    await expect(page.getByText(/cannot send mail yet/)).toBeVisible();
    await picture(page, 'contact-standard');
    await page.context().close();
  });

  test("ContactView: the administrators' message and the form, wide and narrow", async ({ browser }) => {
    await setContact(browser, owned);
    for (const [viewport, suffix] of [
      [{ width: 1280, height: 720 }, ''],
      [NARROW_SCREEN, '-narrow'],
    ] as const) {
      const page = await helpedPage(browser, viewport);
      await withMail(page);
      await page.goto('/contact');
      await expect(page.getByRole('button', { name: 'Send' })).toBeDisabled();
      await picture(page, `contact-form${suffix}`);
      await checkAccessibility(page);
      await page.context().close();
    }
  });

  test('HelpPanel: the list of articles, and an article, beside a screen that narrows', async ({
    browser,
  }) => {
    await setContact(browser, null);
    const page = await helpedPage(browser);
    await page.goto('/contact');
    await page.getByRole('button', { name: 'Help', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Help articles' }).click();
    await expect(page.getByRole('complementary', { name: 'Help articles' })).toBeVisible();
    await picture(page, 'help-panel-list');
    await page.getByRole('button', { name: 'Finding things with search' }).click();
    await expect(page.getByRole('heading', { name: 'Filters', level: 3 })).toBeVisible();
    await picture(page, 'help-panel-article');
    await checkAccessibility(page);
    await page.context().close();
    const narrow = await helpedPage(browser, NARROW_SCREEN);
    await narrow.goto('/contact');
    await narrow.getByRole('button', { name: 'Help', exact: true }).click();
    await narrow.getByRole('menuitem', { name: 'Help articles' }).click();
    await narrow.getByRole('button', { name: 'Getting help from the administrators' }).click();
    await expect(narrow.getByRole('heading', { name: 'The contact page', level: 3 })).toBeVisible();
    await picture(narrow, 'help-panel-narrow');
    await narrow.context().close();
  });

  test('ContactUnit: the contact page in General, empty and with a message', async ({ browser }) => {
    const page = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
    await login(page, ADMIN.email, ADMIN.password);
    for (const [message, name] of [
      [null, 'admin-contact-empty'],
      [owned, 'admin-contact'],
    ] as const) {
      await setContact(browser, message);
      await page.goto('/admin/settings');
      const unit = page
        .locator('form.settings-unit')
        .filter({ has: page.getByRole('heading', { name: 'Contact page', level: 2 }) });
      await expect(unit.getByRole('checkbox', { name: 'Show a contact form' })).toBeChecked();
      await useFixedFont(page);
      await page.evaluate(() => document.fonts.ready);
      await expect(unit).toHaveScreenshot(`${name}.png`);
    }
    await page.context().close();
  });
});

// Spec 127, NC1: the connection to an existing Nextcloud and Connected tools. The test installation
// has no Nextcloud, so the screens get fixed answers.
test.describe('the Nextcloud connection', () => {
  const CONNECTION = 'a1b2c3d4-0000-4000-8000-000000000127';
  const WORKING = {
    id: CONNECTION,
    kind: 'nextcloud',
    name: 'Company files',
    address: 'https://cloud.example.com',
    client_id: 'kenwerk',
    client_secret_set: true,
    client_secret_locked: null,
    internal_network: false,
    link_who: 'everyone_but_guests',
    link_groups: null,
    spaces_where: 'every',
    spaces: null,
    allow_copy: true,
    share_links: false,
    share_max_days: 30,
    share_password_required: false,
    status: 'working',
    version: '31.0.2',
    checked_at: '2026-12-20T09:00:00Z',
    linked_accounts: 3,
  };

  async function nextcloudPage(browser: Browser, perms: string[], colorScheme: 'light' | 'dark' = 'light') {
    const email = `${unique('cloud')}@example.com`;
    await createUser(browser, email, 'member', perms);
    const page = await (
      await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme })
    ).newPage();
    await page.route('**/api/v1/admin/health', (route) => route.fulfill({ json: { checks: [] } }));
    // The part is off on the test installation.
    await page.route('**/api/v1/system/capabilities', async (route) => {
      const response = await route.fetch();
      route.fulfill({ response, json: { ...(await response.json()), nextcloud: true } });
    });
    await login(page, email, PASSWORD);
    return page;
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`AdminView: Connections with a working Nextcloud, ${colorScheme}`, async ({ browser }) => {
      const page = await nextcloudPage(
        browser,
        ['use_product', 'administrator', 'system_administrator'],
        colorScheme,
      );
      await page.route('**/api/v1/admin/tool-connections', (route) =>
        route.fulfill({
          json: {
            connections: [WORKING],
            redirect_address: 'https://wiki.example.com/api/v1/tools/nextcloud/callback',
          },
        }),
      );
      await page.goto('/admin/connections');
      await expect(page.getByRole('heading', { name: 'Connections', level: 1 })).toBeVisible();
      await expect(page.getByText('Working', { exact: true })).toBeVisible();
      await page.mouse.move(0, 0);
      await picture(page, `admin-connections-${colorScheme}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('AdminView: Connections before a Nextcloud is added', async ({ browser }) => {
    const page = await nextcloudPage(browser, ['use_product', 'administrator', 'system_administrator']);
    await page.route('**/api/v1/admin/tool-connections', (route) =>
      route.fulfill({
        json: {
          connections: [],
          redirect_address: 'https://wiki.example.com/api/v1/tools/nextcloud/callback',
        },
      }),
    );
    await page.goto('/admin/connections');
    await expect(page.getByRole('heading', { name: 'Add a Nextcloud', level: 2 })).toBeVisible();
    await page.mouse.move(0, 0);
    await picture(page, 'admin-connections-empty');
    await page.context().close();
  });

  test('ConnectedToolsView: linked, under Your account', async ({ browser }) => {
    const page = await nextcloudPage(browser, ['use_product']);
    await page.route('**/api/v1/me/tools', (route) =>
      route.fulfill({
        json: {
          tools: [
            {
              connection_id: CONNECTION,
              name: 'Company files',
              address: 'https://cloud.example.com',
              may_link: true,
              account: {
                remote_user: 'robin',
                linked_at: '2026-12-20T09:00:00Z',
                last_used_at: '2026-12-20T10:00:00Z',
                needs_relink: false,
              },
            },
          ],
        },
      }),
    );
    await page.goto('/me/tools');
    await expect(page.getByRole('heading', { name: 'Connected tools', level: 1 })).toBeVisible();
    await expect(page.getByText('Linked as robin')).toBeVisible();
    await page.mouse.move(0, 0);
    await picture(page, 'connected-tools');
    await checkAccessibility(page);
    await page.setViewportSize(NARROW_SCREEN);
    await picture(page, 'connected-tools-narrow');
    await page.context().close();
  });

  test('ConnectedToolsView: no longer let in, only Unlink', async ({ browser }) => {
    const page = await nextcloudPage(browser, ['use_product']);
    await page.route('**/api/v1/me/tools', (route) =>
      route.fulfill({
        json: {
          tools: [
            {
              connection_id: CONNECTION,
              name: 'Company files',
              address: 'https://cloud.example.com',
              may_link: false,
              account: {
                remote_user: 'robin',
                linked_at: '2026-12-20T09:00:00Z',
                last_used_at: '2026-12-20T10:00:00Z',
                needs_relink: false,
              },
            },
          ],
        },
      }),
    );
    await page.goto('/me/tools');
    await expect(page.getByText('no longer let you use this tool', { exact: false })).toBeVisible();
    await page.mouse.move(0, 0);
    await picture(page, 'connected-tools-barred');
    await checkAccessibility(page);
    await page.context().close();
  });

  test('ConnectedToolsView: back from Nextcloud, to finish linking', async ({ browser }) => {
    const page = await nextcloudPage(browser, ['use_product']);
    await page.route('**/api/v1/me/tools', (route) =>
      route.fulfill({
        json: {
          tools: [
            {
              connection_id: CONNECTION,
              name: 'Company files',
              address: 'https://cloud.example.com',
              may_link: true,
              account: null,
            },
          ],
        },
      }),
    );
    await page.goto('/me/tools?link=confirm');
    await expect(page.getByRole('button', { name: 'Finish linking' })).toBeVisible();
    await page.mouse.move(0, 0);
    await picture(page, 'connected-tools-confirm');
    await checkAccessibility(page);
    await page.context().close();
  });
});

// Spec 127, CR4: the AI model section, with fixed answers because the test installation has no AI.
test.describe('the AI model section', () => {
  const CONNECTED = {
    id: 'a1b2c3d4-0000-4000-8000-000000000129',
    kind: 'openai_compatible',
    name: 'Helper',
    address: 'https://ai.example.com/v1',
    model: 'example-large',
    key_set: true,
    internal_network: false,
    who: 'everyone_but_guests',
    groups: [],
    daily_limit: 50,
    at_once: 4,
    enabled: true,
  };

  async function aiModelPage(browser: Browser, connection: object | null, colorScheme: 'light' | 'dark') {
    const email = `${unique('model')}@example.com`;
    await createUser(browser, email, 'member', ['use_product', 'administrator', 'system_administrator']);
    const page = await (
      await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme })
    ).newPage();
    await page.route('**/api/v1/admin/health', (route) => route.fulfill({ json: { checks: [] } }));
    // The part is off on the test installation.
    await page.route('**/api/v1/system/capabilities', async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), ai: true } });
    });
    await page.route('**/api/v1/admin/ai-connection', (route) =>
      route.fulfill({ json: { connection, key_locked: null } }),
    );
    await login(page, email, PASSWORD);
    await page.goto('/admin/ai-model');
    await expect(page.getByRole('heading', { name: 'AI model', level: 1 })).toBeVisible();
    await page.mouse.move(0, 0);
    return page;
  }

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`AdminView: AI model with a connected AI, ${colorScheme}`, async ({ browser }) => {
      const page = await aiModelPage(browser, CONNECTED, colorScheme);
      await expect(page.getByLabel('People may write with Helper')).toBeChecked();
      await picture(page, `admin-ai-model-${colorScheme}`);
      await checkAccessibility(page);
      await page.context().close();
    });
  }

  test('AdminView: AI model before an AI is connected', async ({ browser }) => {
    const page = await aiModelPage(browser, null, 'light');
    await expect(page.getByRole('button', { name: 'Connect an AI' })).toBeVisible();
    await picture(page, 'admin-ai-model-empty');
    await page.context().close();
  });
});

// Last in this file, in a space of its own, so no tree in another picture changes.
test('the card of a smart link: the plain address, and with a preview', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Garden');
  const made = await page.request.post('/api/v1/pages', {
    data: {
      space_id: space.id,
      parent_id: space.home_page_id,
      title: 'Seasons',
      kind: 'link',
      display: 'card',
      link: 'https://example.com/seasons',
    },
  });
  expect(made.status(), await made.text()).toBe(201);
  const { id } = (await made.json()) as { id: string };
  await page.goto(`/pages/${id}`);
  const card = page.getByRole('region', { name: 'Smart link' });
  await expect(card).toHaveAttribute('aria-busy', 'false');
  await expect(card.getByText('https://example.com/seasons')).toBeVisible();
  await picture(page, 'smart-link-plain');
  await checkAccessibility(page);

  // The gateway of a test installation refuses every address it could reach, so the answer is given here.
  await page.route('**/api/v1/pages/*/preview', (route) =>
    route.fulfill({
      json: {
        preview: {
          title: 'A year in the garden',
          description: 'What to sow, plant and harvest, month by month.',
          site_name: 'Example garden',
          picture: 'c0ffee',
        },
      },
    }),
  );
  await page.route('**/api/v1/pages/*/preview/picture?*', (route) =>
    route.fulfill({ path: 'e2e/fixtures/drawing-outside-image.png' }),
  );
  await page.reload();
  await expect(card.getByText('A year in the garden')).toBeVisible();
  await expect(card.locator('img')).not.toHaveJSProperty('naturalWidth', 0);
  await picture(page, 'smart-link-card');
  await checkAccessibility(page);
});

// Spec 128: the test installation has no drawing service, so a board shows its words. A board cannot
// be made without that service either: a page stands in for it, and the answers about it are fixed.
// In a space of its own as well, for the same reason as the test above.
for (const colorScheme of ['light', 'dark'] as const) {
  test(`PageView: a whiteboard that someone else edits, as words, ${colorScheme}`, async ({ browser }) => {
    const page = await (
      await browser.newContext({ baseURL: 'http://localhost:8080', colorScheme })
    ).newPage();
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Boards');
    const id = await publishedPage(page, space.id, 'Ideas for spring', 'x', space.home_page_id);
    await page.route(`**/api/v1/pages/${id}`, async (route) => {
      const response = await route.fetch();
      const answer = (await response.json()) as Record<string, unknown>;
      await route.fulfill({ response, json: { ...answer, kind: 'whiteboard', document: undefined } });
    });
    await page.route(`**/api/v1/spaces/${space.id}/tree/branches*`, async (route) => {
      const response = await route.fetch();
      const answer = (await response.json()) as { pages: { id: string }[] };
      const pages = answer.pages.map((node) => (node.id === id ? { ...node, kind: 'whiteboard' } : node));
      await route.fulfill({ response, json: { ...answer, pages } });
    });
    await page.route(`**/api/v1/whiteboards/${id}/diagram`, (route) => route.fulfill({ body: '<mxfile/>' }));
    await page.route(`**/api/v1/whiteboards/${id}`, (route) =>
      route.fulfill({
        json: {
          version: 1,
          saved_at: '2026-11-01T11:20:00Z',
          lock: {
            holder: { id: 'a1b2c3d4-0000-4000-8000-000000000128', name: READER.name },
            taken_at: '2026-11-01T11:00:00Z',
            last_saved_at: '2026-11-01T11:20:00Z',
          },
        },
      }),
    );
    await page.route(`**/api/v1/whiteboards/${id}/text`, (route) =>
      route.fulfill({
        json: {
          version: 1,
          pages: [
            {
              name: 'Garden',
              lines: [{ text: 'Sow the peas' }, { text: 'Seed list', link: 'https://example.com/seeds' }],
            },
            { name: 'Kitchen', lines: [{ text: 'Paint the shelves' }] },
          ],
        },
      }),
    );
    await page.goto(`/pages/${id}`);
    await expect(page.getByText('Sow the peas')).toBeVisible();
    await expect(page.getByText(`${READER.name} has been editing this whiteboard`)).toBeVisible();
    await picture(page, `whiteboard-words-${colorScheme}`);
    await checkAccessibility(page);
    await page.context().close();
  });
}
