// SPDX-License-Identifier: Apache-2.0
// Whiteboards in the real draw.io, self-hosted with the policy of deploy/drawing/drawio.env
// (spec 128). These need the service:
//   E2E_DRAWING=1 scripts/e2e whiteboard.spec.ts
import type { Browser, Page } from '@playwright/test';
import {
  ADMIN,
  checkAccessibilityAround,
  createUser,
  EDITOR,
  expect,
  grant,
  login,
  newSpace,
  pageMenu,
  PASSWORD,
  test,
  unique,
} from './helpers';

/** The real editor starts from a cold container: more than a minute. */
const EDITOR_START_MS = 90_000;
const FIRST_WORDS = 'Start here';

const board = (label: string) =>
  '<mxfile><diagram id="p1" name="Page-1"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>' +
  `<object id="a" label="${label}"><mxCell style="rounded=0;whiteSpace=wrap;html=1;" vertex="1" parent="1">` +
  '<mxGeometry x="200" y="160" width="200" height="100" as="geometry"/></mxCell></object>' +
  '</root></mxGraphModel></diagram></mxfile>';

async function newBoard(page: Page, title: string, diagram = board(FIRST_WORDS)) {
  const space = await newSpace(page, `${title} space`);
  const res = await page.request.post('/api/v1/pages', {
    data: { space_id: space.id, parent_id: null, title, kind: 'whiteboard', diagram },
  });
  expect(res.status(), await res.text()).toBe(201);
  const { id } = (await res.json()) as { id: string };
  return { space, id };
}

const DRAWING_FRAME = 'iframe.drawing-frame';
const editor = (page: Page) => page.frameLocator(DRAWING_FRAME);
const shape = (page: Page, words: string) =>
  editor(page).locator('.geDiagramContainer').getByText(words).last();
const stored = async (page: Page, id: string) =>
  (await page.request.get(`/api/v1/whiteboards/${id}/diagram`)).text();

/** Opens the drawing screen and waits until the board is there and held. */
async function openToDraw(page: Page, id: string, words = FIRST_WORDS) {
  // Through the screen before it, so that Back stays inside the app.
  await page.goto(`/pages/${id}`);
  await page.getByRole('link', { name: 'Edit', exact: true }).click();
  await expect(page).toHaveURL(/\/edit/);
  await expect(shape(page, words)).toBeVisible({ timeout: EDITOR_START_MS });
  await expect(page.getByRole('button', { name: 'Done', exact: true })).toBeEnabled();
}

/** Types into the label of the shape and leaves it open, as someone does who goes on at once. */
async function typeInLabel(page: Page, words: string) {
  await shape(page, FIRST_WORDS).dblclick();
  await expect(editor(page).locator('.mxCellEditor')).toBeVisible();
  await page.keyboard.type(words);
  await expect(editor(page).locator('.mxCellEditor')).toContainText(words);
}

/** The ways to go on while a label is still open; none may lose its words. */
const WAYS: { name: string; go: (page: Page) => Promise<void>; isLeft: boolean }[] = [
  {
    name: 'Done',
    isLeft: true,
    go: (page) => page.getByRole('button', { name: 'Done', exact: true }).click(),
  },
  {
    name: 'Save',
    isLeft: false,
    go: (page) => page.getByRole('button', { name: 'Save', exact: true }).click(),
  },
  { name: 'a link', isLeft: true, go: (page) => page.locator('.top a.brand').click() },
  { name: 'Back', isLeft: true, go: (page) => page.evaluate(() => window.history.back()) },
];

async function keepsTheOpenLabel(page: Page) {
  const { id } = await newBoard(page, 'Open label');
  for (const { name, go, isLeft } of WAYS) {
    await test.step(name, async () => {
      const words = `kept by ${name}`;
      const reset = await page.request.put(`/api/v1/whiteboards/${id}/diagram`, {
        data: { diagram: board(FIRST_WORDS) },
      });
      expect(reset.ok(), await reset.text()).toBe(true);
      await openToDraw(page, id);
      await typeInLabel(page, words);
      await go(page);
      await expect.poll(() => stored(page, id), { timeout: 15_000 }).toContain(words);
      if (isLeft) await expect(page).not.toHaveURL(/\/edit/);
      else await page.getByRole('button', { name: 'Done', exact: true }).click();
      // Nobody holds the board any more, so the next one can draw.
      await expect
        .poll(async () => (await (await page.request.get(`/api/v1/whiteboards/${id}`)).json()).lock)
        .toBeNull();
    });
  }
}

test.beforeEach(async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const origin = (await (await page.request.get('/api/v1/me')).json()).drawing_origin as string;
  if (process.env.E2E_DRAWING)
    expect(origin, 'E2E_DRAWING is set, but the API knows no drawing service').toBeTruthy();
  test.skip(!origin, 'the drawing service is not running');
});

test('a whiteboard is made from Create, and read as text', async ({ page }) => {
  test.setTimeout(180_000);
  const space = await newSpace(page, 'Board space');
  await page.goto(`/spaces/${space.key}`);
  await page.getByRole('button', { name: 'More to create' }).click();
  await page.getByRole('menuitem', { name: 'Whiteboard', exact: true }).click();
  await page.getByLabel('Title').fill('Ideas');
  await page.getByRole('dialog').getByRole('button', { name: 'Create' }).click();
  await expect(page).toHaveURL(/\/edit/);
  await expect(page.getByRole('button', { name: 'Done', exact: true })).toBeEnabled({
    timeout: EDITOR_START_MS,
  });
  await page.getByRole('button', { name: 'Done', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Ideas', level: 1 })).toBeVisible();

  const { id } = await newBoard(page, 'With words');
  await page.goto(`/pages/${id}`);
  await expect(shape(page, FIRST_WORDS)).toBeVisible({ timeout: EDITOR_START_MS });
  await pageMenu(page, 'Board as text');
  const panel = page.getByRole('complementary', { name: 'Board as text' });
  await expect(panel).toContainText(FIRST_WORDS);
  await expect(panel.getByRole('heading', { name: 'Board as text' })).toBeFocused();
  // The toolbar inside the frame is of draw.io itself.
  await checkAccessibilityAround(page, DRAWING_FRAME);

  // The panel lies over the end of the page, as Details does.
  await page.keyboard.press('Escape');
  await expect(panel).toHaveCount(0);
  const download = page.waitForEvent('download');
  await pageMenu(page, 'Download', 'Picture (SVG)');
  expect((await download).suggestedFilename()).toBe('With words.svg');
});

// What the server says is given here, for a lease that really runs out takes a minute and a half.
test('a board restored while the lock had run out shows on the screen, also as it was at first', async ({
  page,
}) => {
  test.setTimeout(240_000);
  const { id } = await newBoard(page, 'Restored');
  await openToDraw(page, id);
  await typeInLabel(page, 'Drawn since');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect.poll(() => stored(page, id), { timeout: 15_000 }).toContain('Drawn since');
  await expect(shape(page, 'Drawn since')).toBeVisible();

  await page.route(`**/api/v1/whiteboards/${id}/lock`, (route) =>
    route.request().method() === 'PUT'
      ? route.fulfill({ status: 409, json: { error: { code: 'lock_expired', message: 'It ran out.' } } })
      : route.fulfill({
          json: {
            token: '00000000-0000-4000-8000-000000000128',
            version: 2,
            saved_at: '2026-12-28T10:00:00.123456Z',
            diagram: board(FIRST_WORDS),
            pictures: [],
          },
        }),
  );
  await expect(shape(page, FIRST_WORDS)).toBeVisible({ timeout: 45_000 });
  await expect(shape(page, 'Drawn since')).toHaveCount(0);
});

test('a drawing kept in this browser is offered back, and asks before it goes over newer work', async ({
  page,
}) => {
  test.setTimeout(240_000);
  const { id } = await newBoard(page, 'Kept');
  await openToDraw(page, id);
  await page.route(`**/api/v1/whiteboards/${id}/working`, (route) => route.abort());
  await typeInLabel(page, 'Kept words');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('No connection')).toBeVisible();
  await page.locator('.top a.brand').click();
  await expect(page.getByText('Your changes are kept in this browser.')).toBeVisible();
  await page.unroute(`**/api/v1/whiteboards/${id}/working`);
  const newer = await page.request.put(`/api/v1/whiteboards/${id}/diagram`, {
    data: { diagram: board('Newer words') },
  });
  expect(newer.ok(), await newer.text()).toBe(true);

  await page.goto(`/pages/${id}/edit`);
  await expect(shape(page, 'Newer words')).toBeVisible({ timeout: EDITOR_START_MS });
  await page.getByRole('button', { name: 'Restore', exact: true }).click();
  const question = page.getByRole('dialog', { name: 'Put your copy over this whiteboard?' });
  await question.getByRole('button', { name: 'Cancel' }).click();
  expect(await stored(page, id)).toContain('Newer words');
  await page.getByRole('button', { name: 'Restore', exact: true }).click();
  await question.getByRole('button', { name: 'Restore' }).click();
  await expect(shape(page, 'Kept words')).toBeVisible();
  await expect.poll(() => stored(page, id), { timeout: 15_000 }).toContain('Kept words');

  // It is stored now, so it is not offered again.
  await page.getByRole('button', { name: 'Done', exact: true }).click();
  await openToDraw(page, id, 'Kept words');
  await expect(page.getByRole('button', { name: 'Restore', exact: true })).toHaveCount(0);
});

test('words in an open label are kept by every way to go on, in Chromium', async ({ page }) => {
  test.setTimeout(300_000);
  await keepsTheOpenLabel(page);
});

test('words in an open label are kept by every way to go on, in Firefox', async ({ playwright, baseURL }) => {
  test.setTimeout(300_000);
  const firefox: Browser = await playwright.firefox.launch();
  try {
    const page = await (await firefox.newContext({ baseURL, locale: 'en-GB' })).newPage();
    await login(page, ADMIN.email, ADMIN.password);
    await keepsTheOpenLabel(page);
  } finally {
    await firefox.close();
  }
});

test('a board that is taken over stays with the new holder', async ({ page, browser, baseURL }) => {
  test.setTimeout(240_000);
  const { space, id } = await newBoard(page, 'Taken over');
  const email = `${unique('drawer')}@example.com`;
  await grant(page, space.id, { type: 'user', id: await createUser(browser, email) }, EDITOR);
  await openToDraw(page, id);

  const other = await (await browser.newContext({ baseURL, locale: 'en-GB' })).newPage();
  await login(other, email, PASSWORD);
  await other.goto(`/pages/${id}/edit`);
  await other.getByRole('button', { name: 'Take over' }).click();
  await other.getByRole('dialog').getByRole('button', { name: 'Take over' }).click();
  await expect(other.getByRole('button', { name: 'Done', exact: true })).toBeEnabled({
    timeout: EDITOR_START_MS,
  });

  // The first screen learns of it with its next renewal, and keeps its own drawing in view.
  await expect(page.getByText('You are no longer editing')).toBeVisible({ timeout: 45_000 });
  await expect(page.getByRole('button', { name: 'Done', exact: true })).toHaveCount(0);
  await expect(shape(page, FIRST_WORDS)).toBeVisible({ timeout: EDITOR_START_MS });

  // A reader is told of a newer save, and gets it only on request.
  await page.goto(`/pages/${id}`);
  await expect(shape(page, FIRST_WORDS)).toBeVisible({ timeout: EDITOR_START_MS });
  await typeInLabel(other, 'Second words');
  await other.getByRole('button', { name: 'Done', exact: true }).click();
  await expect(page.getByText('There is a newer version of this whiteboard.')).toBeVisible({
    timeout: 45_000,
  });
  await expect(shape(page, FIRST_WORDS)).toBeVisible();
  await page.getByRole('button', { name: 'Show latest' }).click();
  await expect(shape(page, 'Second words')).toBeVisible({ timeout: 30_000 });
  await other.context().close();
});

// The title stands in the header of Kenwerk (D100).
test('the frame gets the drawing and nothing else of the item', async ({ page }) => {
  test.setTimeout(240_000);
  await page.addInitScript((kenwerk) => {
    const told: string[] = [];
    Object.assign(window, { told });
    window.addEventListener('message', (event) => {
      if (event.origin === kenwerk) told.push(String(event.data));
    });
  }, new URL(page.url()).origin);
  const { id } = await newBoard(page, 'Plans of the garden club');
  for (const address of [`/pages/${id}`, `/pages/${id}/edit`]) {
    await page.goto(address);
    await expect(shape(page, FIRST_WORDS)).toBeVisible({ timeout: EDITOR_START_MS });
    const told = await editor(page)
      .locator('body')
      .evaluate(() => (window as unknown as { told: string[] }).told);
    expect(told.some((message) => message.includes(FIRST_WORDS))).toBe(true);
    expect(told.filter((message) => message.includes('garden club'))).toEqual([]);
  }
});
