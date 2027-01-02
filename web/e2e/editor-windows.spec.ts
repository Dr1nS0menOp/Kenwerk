// SPDX-License-Identifier: Apache-2.0
// One person with the same page open for editing in two windows, which share one private draft.
import type { Page } from '@playwright/test';
import {
  ADMIN,
  editorSettled,
  expect,
  login,
  newSpace,
  paragraph,
  publishedPage,
  publishFromEditor,
  test,
} from './helpers';

const AUTOSAVE = { timeout: 10_000 };
const body = (page: Page) => page.locator('.prose.editing');
const status = (page: Page) => page.locator('.edit-status');
const newer = (page: Page) => page.getByText('You saved a newer draft of this page somewhere else');
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });

test.beforeEach(async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
});

async function openEditor(page: Page, id: string) {
  await page.goto(`/pages/${id}/edit`);
  await typeAtEnd(page, '');
}

async function typeAtEnd(page: Page, words: string) {
  await page.bringToFront();
  await body(page).click();
  await editorSettled(page);
  await page.keyboard.press('Control+End');
  await page.keyboard.type(words);
}

/** Two windows opened on the same text; the second one has saved its words. */
async function twoWindows(page: Page) {
  const space = await newSpace(page, 'Two windows');
  const id = await publishedPage(page, space.id, 'Twice', 'start');
  const other = await page.context().newPage();
  await openEditor(page, id);
  await openEditor(other, id);
  await other.keyboard.type(' newer');
  await expect(status(other)).toHaveText('Draft saved', AUTOSAVE);
  await typeAtEnd(page, '');
  return { id, other };
}

async function draftOf(page: Page, id: string): Promise<string> {
  return JSON.stringify(await (await page.request.get(`/api/v1/pages/${id}/draft`)).json());
}

/** Publishes a version as someone in another place does, and leaves every draft alone. */
async function publishElsewhere(page: Page, id: string, text: string) {
  const made = await page.request.post(`/api/v1/pages/${id}/publish?keep_draft=true`, {
    data: { title: 'Twice', document: paragraph(text), base_version: 1 },
  });
  expect(made.ok(), await made.text()).toBeTruthy();
}

async function revertToPublished(page: Page) {
  await button(page, 'Publish…').click();
  await button(page, 'Revert to published').click();
  const ask = page.getByRole('dialog', { name: 'Revert to published' });
  await ask.getByRole('button', { name: 'Revert to published' }).click();
}

const askedAboutColleague = (page: Page) => page.getByRole('dialog', { name: 'Someone else published' });

/** From here on this window finds no room to keep a text in the browser. */
async function fillBrowser(page: Page) {
  await page.evaluate(() => {
    const setItem = Storage.prototype.setItem;
    Storage.prototype.setItem = function (key: string, value: string) {
      if (key.includes('.unsaved.')) throw new DOMException('full', 'QuotaExceededError');
      setItem.call(this, key, value);
    };
  });
}

test('the window that saves last does not replace the newer words of another one', async ({ page }) => {
  const { id } = await twoWindows(page);
  const answered = page.waitForResponse(
    (r) => r.request().method() === 'PUT' && r.url().includes(`/${id}/draft`),
  );
  await page.keyboard.type(' older');
  await answered;
  expect(await draftOf(page, id)).toContain('start newer');
});

test('going on with the draft of another window offers the text of this one back', async ({ page }) => {
  const { id } = await twoWindows(page);
  await page.keyboard.type(' older');
  await expect(newer(page)).toBeVisible(AUTOSAVE);
  await button(page, 'Open the newer draft').click();
  await expect(body(page)).toHaveText('start newer');
  await expect(newer(page)).toHaveCount(0);
  await expect(body(page)).toBeFocused();
  await button(page, 'Put it back').click();
  await expect(body(page)).toHaveText('start older');
  await expect(status(page)).toHaveText('Draft saved', AUTOSAVE);
  expect(await draftOf(page, id)).toContain('start older');
});

test('keeping this text over the draft of another window offers that one back', async ({ page }) => {
  const { id, other } = await twoWindows(page);
  await page.keyboard.type(' older');
  await button(page, 'Keep the text on this screen').click(AUTOSAVE);
  await expect(status(page)).toHaveText('Draft saved', AUTOSAVE);
  await expect(newer(page)).toHaveCount(0);
  await expect(body(page)).toBeFocused();
  expect(await draftOf(page, id)).toContain('start older');
  await expect(page.getByText('This browser keeps the other draft of this page')).toBeVisible();
  await button(page, 'Put it back').click();
  await expect(body(page)).toHaveText('start newer');
  await expect(status(page)).toHaveText('Draft saved', AUTOSAVE);
  // The draft is of this window now, so the other one is asked in its turn.
  await typeAtEnd(other, ' again');
  await expect(newer(other)).toBeVisible(AUTOSAVE);
});

test('a window that holds the same words as the newer draft asks nothing', async ({ page }) => {
  const { id } = await twoWindows(page);
  const refused = page.waitForResponse(
    (r) => r.request().method() === 'PUT' && r.url().includes(`/${id}/draft`),
  );
  await page.keyboard.type(' newer');
  expect((await refused).status()).toBe(409);
  await expect(status(page)).toHaveText('Draft saved', AUTOSAVE);
  await expect(newer(page)).toHaveCount(0);
});

test('the editor of the next page does not take the focus that opening a newer draft gave', async ({
  page,
}) => {
  await twoWindows(page);
  await page.keyboard.type(' older');
  await button(page, 'Open the newer draft').click(AUTOSAVE);
  await expect(body(page)).toBeFocused();
  await button(page, 'Create in this space').click();
  await page.getByRole('menuitem', { name: 'Page', exact: true }).click();
  const naming = page.getByRole('dialog');
  await naming.getByLabel('Title', { exact: true }).fill('Next');
  await naming.getByRole('button', { name: 'Create' }).click();
  await expect(page.locator('.title-input')).toHaveValue('Next');
  await expect(body(page)).toBeVisible();
  // The focus comes once the editor is ready, so a look at this very moment would prove nothing.
  await page.evaluate(() => new Promise((done) => setTimeout(done, 500)));
  expect(await body(page).evaluate((text) => text.contains(document.activeElement))).toBe(false);
});

test('a publish does not remove a newer draft of another window unasked', async ({ page }) => {
  const { id } = await twoWindows(page);
  await publishFromEditor(page);
  await expect(newer(page)).toBeVisible(AUTOSAVE);
  expect(await draftOf(page, id)).toContain('start newer');
  await button(page, 'Open the newer draft').click();
  await expect(body(page)).toHaveText('start newer');
  // This window held the published text, which the history has.
  await expect(button(page, 'Put it back')).toHaveCount(0);
  await publishFromEditor(page);
  await expect(page.locator('article.page')).toContainText('start newer');
});

test('who chooses neither and leaves is offered this text at the next visit', async ({ page }) => {
  const { id } = await twoWindows(page);
  await page.keyboard.type(' older');
  await expect(newer(page)).toBeVisible(AUTOSAVE);
  await page.keyboard.type(' and more');
  await page.getByRole('link', { name: 'Close', exact: true }).click();
  const ask = page.getByRole('dialog', { name: 'Your text is not saved' });
  await expect(ask).toContainText('You saved a newer draft of this page somewhere else');
  await button(page, 'Close anyway').click();
  await expect(page.locator('article.page')).toContainText('start');
  await page.goto(`/pages/${id}/edit`);
  await expect(body(page)).toHaveText('start newer');
  await button(page, 'Put it back').click();
  await expect(body(page)).toHaveText('start older and more');
});

test('the choice goes away once the other window published its draft', async ({ page }) => {
  const { id, other } = await twoWindows(page);
  await page.keyboard.type(' older');
  await expect(newer(page)).toBeVisible(AUTOSAVE);
  await other.bringToFront();
  await publishFromEditor(other);
  await expect(other.locator('article.page')).toContainText('start newer');
  await typeAtEnd(page, ' and more');
  await expect(status(page)).toHaveText('Draft saved', AUTOSAVE);
  await expect(newer(page)).toHaveCount(0);
  expect(await draftOf(page, id)).toContain('start older and more');
  // The version of the other window is newer than this text, so publishing asks.
  await publishFromEditor(page);
  await expect(page.getByRole('dialog', { name: 'Someone else published' })).toBeVisible();
});

test('a full browser replaces no text of another window, and asks before it drops this one', async ({
  page,
}) => {
  const { id } = await twoWindows(page);
  await page.keyboard.type(' older');
  await expect(newer(page)).toBeVisible(AUTOSAVE);
  await fillBrowser(page);
  await button(page, 'Keep the text on this screen').click();
  await expect(page.getByText('This browser has no room to keep the other draft').first()).toBeVisible();
  await expect(newer(page)).toBeVisible();
  expect(await draftOf(page, id)).toContain('start newer');

  await button(page, 'Open the newer draft').click();
  const ask = page.getByRole('dialog', { name: 'Replace your text?' });
  await ask.getByRole('button', { name: 'Keep editing' }).click();
  await expect(body(page)).toHaveText('start older');
  await button(page, 'Open the newer draft').click();
  await ask.getByRole('button', { name: 'Replace it' }).click();
  await expect(body(page)).toHaveText('start newer');
});

test('an editor whose save got no answer goes on with its own draft', async ({ page }) => {
  const space = await newSpace(page, 'Lost answer');
  const id = await publishedPage(page, space.id, 'Lost', 'start');
  let saves = 0;
  await page.route(`**/api/v1/pages/${id}/draft*`, async (route) => {
    if (route.request().method() !== 'PUT' || ++saves > 1) return route.continue();
    await route.fetch();
    return route.abort();
  });
  await openEditor(page, id);
  await page.keyboard.type(' first');
  await expect(status(page)).toHaveText('The draft could not be saved.', AUTOSAVE);
  expect(await draftOf(page, id)).toContain('start first');
  await page.keyboard.type(' second');
  await expect(status(page)).toHaveText('Draft saved', AUTOSAVE);
  await expect(newer(page)).toHaveCount(0);
  expect(await draftOf(page, id)).toContain('start first second');
});

test('going back to the published page does not throw away a newer draft nobody saw here', async ({
  page,
}) => {
  const space = await newSpace(page, 'Two places');
  const id = await publishedPage(page, space.id, 'Twice', 'start');
  const home = await page.context().newPage();
  await openEditor(page, id);
  await page.keyboard.type(' office');
  await expect(status(page)).toHaveText('Draft saved', AUTOSAVE);
  await openEditor(home, id);
  await home.keyboard.type(' evening');
  await expect(status(home)).toHaveText('Draft saved', AUTOSAVE);
  await page.bringToFront();
  await revertToPublished(page);
  await expect(newer(page)).toBeVisible(AUTOSAVE);
  expect(await draftOf(page, id)).toContain('start office evening');

  await button(page, 'Open the newer draft').click();
  await expect(body(page)).toHaveText('start office evening');
  await revertToPublished(page);
  await expect(page.locator('article.page')).toContainText('start');
  expect((await page.request.get(`/api/v1/pages/${id}/draft`)).status()).toBe(404);
});

test('a text put back after a failed save does not go over what a colleague published since', async ({
  page,
}) => {
  const space = await newSpace(page, 'Failed save');
  const id = await publishedPage(page, space.id, 'Twice', 'start');
  await page.route(`**/api/v1/pages/${id}/draft*`, (route) => route.abort());
  await openEditor(page, id);
  await page.keyboard.type(' mine');
  await expect(status(page)).toHaveText('The draft could not be saved.', AUTOSAVE);
  await page.getByRole('link', { name: 'Close', exact: true }).click();
  await button(page, 'Close anyway').click();
  await expect(page.locator('article.page')).toContainText('start');
  await page.unroute(`**/api/v1/pages/${id}/draft*`);
  await publishElsewhere(page, id, 'of a colleague');
  await page.goto(`/pages/${id}/edit`);
  await expect(body(page)).toHaveText('of a colleague');
  await button(page, 'Put it back').click();
  await expect(body(page)).toHaveText('start mine');
  await expect(status(page)).toHaveText('Draft saved', AUTOSAVE);
  await publishFromEditor(page);
  await expect(askedAboutColleague(page)).toBeVisible();
});

test('a text put back after the newer draft does not go over what a colleague published since', async ({
  page,
}) => {
  const space = await newSpace(page, 'Two bases');
  const id = await publishedPage(page, space.id, 'Twice', 'start');
  const other = await page.context().newPage();
  await openEditor(page, id);
  await publishElsewhere(page, id, 'of a colleague');
  await openEditor(other, id);
  await other.keyboard.type(' newer');
  await expect(status(other)).toHaveText('Draft saved', AUTOSAVE);
  await typeAtEnd(page, ' older');
  await button(page, 'Open the newer draft').click(AUTOSAVE);
  await expect(body(page)).toHaveText('of a colleague newer');
  await button(page, 'Put it back').click();
  await expect(body(page)).toHaveText('start older');
  await expect(status(page)).toHaveText('Draft saved', AUTOSAVE);
  await publishFromEditor(page);
  await expect(askedAboutColleague(page)).toBeVisible();
});

test('two quick clicks keep one copy of the other draft', async ({ page }) => {
  const { id } = await twoWindows(page);
  await page.keyboard.type(' older');
  await expect(newer(page)).toBeVisible(AUTOSAVE);
  let letGo = () => {};
  const held = new Promise<void>((resolve) => (letGo = resolve));
  await page.route(`**/api/v1/pages/${id}/draft*`, async (route) => {
    if (route.request().method() === 'GET') await held;
    await route.continue();
  });
  const keep = button(page, 'Keep the text on this screen');
  await keep.dblclick();
  await expect(keep).toBeDisabled();
  await expect(button(page, 'Open the newer draft')).toBeDisabled();
  letGo();
  await expect(status(page)).toHaveText('Draft saved', AUTOSAVE);
  const copies = await page.evaluate(
    () => Object.values(localStorage).filter((text) => String(text).includes('start newer')).length,
  );
  expect(copies).toBe(1);
});
