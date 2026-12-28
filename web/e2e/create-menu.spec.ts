// SPDX-License-Identifier: Apache-2.0
// Spec 127, wave CR1 (SPC-163, SPC-164): one catalogue feeds the create menu of the Content
// heading and the arrow of the top bar, in groups divided by lines.
import AxeBuilder from '@axe-core/playwright';
import type { Locator, Page } from '@playwright/test';
import { ADMIN, checkAccessibility, expect, login, newSpace, publishedPage, test } from './helpers';

const LINE = '---';

/** The names of a menu from top to bottom, with a line where the menu draws one. */
async function entriesOf(menu: Locator): Promise<string[]> {
  return menu
    .locator('[role=menuitem], [role=separator]')
    .evaluateAll((items) =>
      items.map((item) =>
        item.getAttribute('role') === 'separator' ? '---' : (item.textContent ?? '').trim(),
      ),
    );
}

async function openContentMenu(page: Page): Promise<Locator> {
  await page.getByRole('button', { name: 'Create in this space' }).click();
  const menu = page.getByRole('menu', { name: 'Create in this space' });
  await expect(menu).toBeVisible();
  return menu;
}

test('the plus of the Content heading offers the entries in groups, and nothing is wrong with it', async ({
  page,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Menu order');
  await page.goto(`/spaces/${space.key}`);
  const menu = await openContentMenu(page);
  expect(await entriesOf(menu)).toEqual([
    'Connect an AI',
    'Start from template',
    LINE,
    'Page',
    'Database',
    'Smart link',
    LINE,
    'Folder',
    'Link',
  ]);
  await checkAccessibility(page);
  await page.keyboard.press('Escape');
  await expect(menu).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Create in this space' })).toBeFocused();
});

test('the arrow of the top bar offers the same entries, then Blog post and New space', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Bar order');
  await page.goto(`/spaces/${space.key}`);
  await page.getByRole('button', { name: 'More to create' }).click();
  const menu = page.getByRole('menu', { name: 'More to create' });
  expect(await entriesOf(menu)).toEqual([
    'Connect an AI',
    'Start from template',
    LINE,
    'Page',
    'Database',
    'Smart link',
    LINE,
    'Folder',
    'Link',
    LINE,
    'Blog post',
    'New space',
  ]);
  // The open menu floats over small buttons of the screen under it (the star, Share), which any
  // menu does; the check is of the menu itself.
  const results = await new AxeBuilder({ page })
    .include('[role=menu]')
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
    .analyze();
  expect(results.violations.map((v) => v.id)).toEqual([]);
});

test('a folder is made from the plus and shows in the tree at once', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Folder space');
  await page.goto(`/spaces/${space.key}`);
  await (await openContentMenu(page)).getByRole('menuitem', { name: 'Folder', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'New folder' });
  await expect(dialog).toBeVisible();
  await checkAccessibility(page);
  await dialog.getByLabel('Name').fill('Policies');
  await dialog.getByRole('button', { name: 'Create' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'Pages' }).getByText('Policies')).toBeVisible();

  const tree = await page.request.get(`/api/v1/spaces/${space.id}/tree`);
  expect(tree.status()).toBe(200);
  const made = (
    (await tree.json()) as { pages: { title: string; kind: string; status: string }[] }
  ).pages.find((p) => p.title === 'Policies');
  expect(made).toMatchObject({ kind: 'folder', status: 'published' });
});

test('a link entry is made from the top bar below the page you are reading', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Link space');
  const parent = await publishedPage(page, space.id, 'Reading', 'x', space.home_page_id);
  await page.goto(`/pages/${parent}`);
  await page.getByRole('button', { name: 'More to create' }).click();
  await page.getByRole('menuitem', { name: 'Link', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Add a link' });
  await dialog.getByLabel('Title', { exact: true }).fill('Our shop');
  await dialog.getByLabel('Address').fill('https://example.com/shop');
  await dialog.getByRole('button', { name: 'Create' }).click();
  await expect(dialog).toHaveCount(0);

  const tree = await page.request.get(`/api/v1/spaces/${space.id}/tree`);
  const made = (
    (await tree.json()) as { pages: { title: string; kind: string; parent_id: string | null }[] }
  ).pages.find((p) => p.title === 'Our shop');
  expect(made).toMatchObject({ kind: 'link', parent_id: parent });
});

test('Start from template in the plus opens the gallery for this space', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Gallery space');
  await page.goto(`/spaces/${space.key}`);
  await (await openContentMenu(page)).getByRole('menuitem', { name: 'Start from template' }).click();
  await expect(page.getByRole('dialog', { name: 'Start from a template' })).toBeVisible();
});
