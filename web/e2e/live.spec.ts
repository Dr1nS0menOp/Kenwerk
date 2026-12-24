// SPDX-License-Identifier: Apache-2.0
// Live documents (spec 127, wave CR3), in a real browser with the editing service:
//   E2E_COLLAB=1 scripts/e2e live.spec.ts
import type { Page } from '@playwright/test';
import {
  ADMIN,
  checkAccessibility,
  expect,
  login,
  needsEditingService,
  newSpace,
  publishedPage,
  test,
} from './helpers';

const SYNC = { timeout: 15_000 };
// A version is made two minutes after the last change, by a task that looks every half minute.
const AUTOMATIC_VERSION = { timeout: 200_000, intervals: [5_000] };

async function typeInEditor(page: Page, text: string) {
  await expect(page.getByText('Saved for everyone')).toBeVisible(SYNC);
  await page.locator('.prose.editing').click();
  await page.keyboard.type(text);
}

test.beforeEach(async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Service');
  await needsEditingService(page, await publishedPage(page, space.id, 'Service', 'Start.'));
});

test('a live document is made from the menu, and its text reaches readers by itself', async ({ page }) => {
  test.setTimeout(260_000);
  const space = await newSpace(page, 'Live');
  await page.goto(`/spaces/${space.key}`);
  await page.getByRole('button', { name: 'Create in this space' }).click();
  await page.getByRole('menuitem', { name: 'Live document' }).click();
  const dialog = page.getByRole('dialog', { name: 'New live document' });
  await dialog.getByLabel('Title').fill('Stand-up notes');
  await dialog.getByRole('button', { name: 'Create' }).click();
  await typeInEditor(page, 'Coffee first');
  await expect(page.locator('.edit-bar').getByText('Live', { exact: true })).toBeVisible();

  await page.getByRole('link', { name: 'Close' }).click();
  await expect(page.locator('.page-actions').getByText('Live', { exact: true })).toBeVisible();
  await expect
    .poll(async () => {
      await page.reload();
      return page.locator('article.page').innerText();
    }, AUTOMATIC_VERSION)
    .toContain('Coffee first');
  await expect(page.locator('.byline').getByText('Automatic version')).toBeVisible();
  await checkAccessibility(page);
});

test('a page with unpublished text is turned into a live document only after a second yes', async ({
  page,
}) => {
  const space = await newSpace(page, 'Convert');
  const id = await publishedPage(page, space.id, 'Minutes', 'Published words');
  await page.goto(`/pages/${id}/edit`);
  await typeInEditor(page, ' and more');
  await page.goto(`/pages/${id}`);
  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Convert' }).click();
  await page.getByRole('menuitem', { name: 'Live document' }).click();
  const dialog = page.getByRole('dialog', { name: 'Turn into live document' });
  await dialog.getByRole('button', { name: 'Turn into live document' }).click();
  await expect(dialog.getByText('There is text that readers do not see yet.')).toBeVisible();
  await dialog.getByRole('button', { name: 'Publish and turn into live document' }).click();
  await expect(page.locator('.page-actions').getByText('Live', { exact: true })).toBeVisible();
  await expect(page.locator('article.page')).toContainText('and more');
});

test('proposals wait in a live document too, and an accepted one is part of the text for everyone', async ({
  page,
}) => {
  const space = await newSpace(page, 'Proposed');
  const id = await publishedPage(page, space.id, 'Agenda', 'Start.');
  await page.goto(`/pages/${id}`);
  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Convert' }).click();
  await page.getByRole('menuitem', { name: 'Live document' }).click();
  const dialog = page.getByRole('dialog', { name: 'Turn into live document' });
  await dialog.getByRole('button', { name: 'Turn into live document' }).click();
  await expect(page.locator('.page-actions').getByText('Live', { exact: true })).toBeVisible();

  await page.goto(`/pages/${id}/edit?panel=proposals`);
  await expect(page.getByText('Saved for everyone')).toBeVisible(SYNC);
  await page.locator('.prose.editing').click();
  await page.keyboard.press('Control+F8');
  await expect(page.locator('.edit-bar').getByText('Suggesting', { exact: true })).toBeVisible();
  await page.keyboard.press('Control+End');
  await page.keyboard.type(' Proposed.');
  const panel = page.getByRole('complementary', { name: 'Proposals' });
  await expect(panel.locator('.proposal-row')).toHaveCount(1);
  const listed = async (state: string) => {
    const res = await page.request.get(`/api/v1/pages/${id}/proposals?state=${state}`);
    return ((await res.json()) as { proposals: { state: string }[] }).proposals.map((p) => p.state);
  };
  // One that was decided before the first store saw it leaves no record.
  await expect.poll(() => listed('open'), SYNC).toEqual(['open']);
  await panel.getByRole('button', { name: 'Accept', exact: true }).click();
  await expect(page.locator('.prose.editing ins.diff-ins')).toHaveCount(0);
  await expect(page.locator('.prose.editing')).toHaveText('Start. Proposed.');
  await expect.poll(() => listed('decided'), SYNC).toEqual(['accepted']);
});
