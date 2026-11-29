// SPDX-License-Identifier: Apache-2.0
// Spec 016: the home of a space and the example space. Since spec 078 the space's header row
// leads home, and the Spaces panel does the work of the strip of spaces (frame.spec.ts).
import { ADMIN, checkAccessibility, expect, login, newSpace, publishedPage, test, unique } from './helpers';

test.beforeEach(async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
});

test('the home page is marked as home, and is not a row of the tree', async ({ page }) => {
  const name = unique('Hearth');
  const space = await newSpace(page, name);
  const child = await publishedPage(page, space.id, 'Below home', 'x', space.home_page_id);
  // The home page stays at its space's address (spec 094).
  await page.goto(`/spaces/${space.key}`);
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
  await expect(page).toHaveURL(new RegExp(`/spaces/${space.key}$`));

  const home = page.locator('#space-head-link');
  await expect(home).toHaveText(name);
  await expect(home).toHaveAttribute('aria-current', 'page');
  // The path of the home page is the space alone, as the current place (PAG-143).
  await expect(page.locator('.crumbs [aria-current]')).toHaveText(name);

  const tree = page.getByRole('navigation', { name: 'Pages' });
  await expect(tree.getByRole('link', { name: 'Below home' })).toBeVisible();
  await expect(tree.getByRole('link', { name })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Show the current page' })).toHaveCount(0);
  await expect(tree.locator('a[data-row]').first()).toHaveAttribute('tabindex', '0');

  await page.getByLabel('Filter pages').fill(name);
  await expect(tree).toContainText('No page has that in its title.');
  await page.getByLabel('Filter pages').fill('');
  await page.getByRole('button', { name: 'Order and view' }).click();
  await page.getByRole('menuitemradio', { name: 'A to Z' }).click();
  await expect(tree.getByRole('link', { name })).toHaveCount(0);
  await page.getByRole('button', { name: 'Order and view' }).click();
  await page.getByRole('menuitemradio', { name: 'Tree' }).click();
  await checkAccessibility(page);

  await tree.getByRole('link', { name: 'Below home' }).click();
  await expect(page).toHaveURL(new RegExp(`/pages/${child}$`));
  await expect(home).not.toHaveAttribute('aria-current', /./);
  await expect(page.locator('.crumbs [aria-current]')).toHaveCount(0);
  await home.click();
  await expect(page).toHaveURL(new RegExp(`/spaces/${space.key}$`));
});

test('a row can be dropped between top rows that have different parents', async ({ page }) => {
  const space = await newSpace(page, 'Mixed tops');
  const first = await publishedPage(page, space.id, 'Under home', 'x', space.home_page_id);
  await publishedPage(page, space.id, 'Also under home', 'x', space.home_page_id);
  await publishedPage(page, space.id, 'No parent', 'x');
  await page.goto(`/pages/${first}`);

  const tree = page.getByRole('navigation', { name: 'Pages' });
  const rows = tree.locator('a[data-row]');
  await expect(rows).toHaveText(['Under home', 'Also under home', 'No parent']);
  await tree.getByRole('link', { name: 'No parent' }).dragTo(page.getByTestId('gap-Under home'));
  await expect(rows).toHaveText(['No parent', 'Under home', 'Also under home']);
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('an administrator adds the example space, every page of it works, and removes it', async ({ page }) => {
  // Sixteen pages with an accessibility check each took 59.7 s of the 60 s on a busy machine.
  test.setTimeout(180_000);
  await page.goto('/admin/settings');
  await page.getByRole('button', { name: 'Add example space' }).click();
  await expect(page.locator('h1')).toContainText('Welcome to Kenwerk');
  await expect(page.locator('#space-head-link')).toHaveAttribute('aria-current', 'page');

  const tree = page.getByRole('navigation', { name: 'Pages' });
  const titles = [
    'Start here',
    'Write together',
    'Writing a page',
    'Blocks',
    'Tables',
    'Images and files',
    'Code',
    'Find things',
    'Keeping things in order',
    'Keep it safe',
    'Only the owner edits this',
    'Plans for next year',
    'Automate it',
    'Parts that start switched off',
    'A wide page',
    'A long read',
  ];
  // The tree starts folded; the pages below Writing a page and Keep it safe show once open.
  await tree.getByRole('button', { name: 'Writing a page', exact: true }).click();
  await tree.getByRole('button', { name: 'Keep it safe', exact: true }).click();
  for (const title of titles) {
    await tree.getByRole('link', { name: title, exact: true }).click();
    await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible();
    await expect(page.locator('.prose').first()).toBeVisible();
    await checkAccessibility(page);
  }

  await tree.getByRole('link', { name: 'Images and files', exact: true }).click();
  await expect(page.locator('.page-header-image')).toBeVisible();
  await expect(page.locator('figure.doc-image img').first()).toHaveJSProperty('complete', true);
  await expect(page.locator('.file-tile')).toContainText('team-notes.txt');

  await tree.getByRole('link', { name: 'Blocks', exact: true }).click();
  await expect(page.locator('.panel')).toHaveCount(7);
  await expect(page.locator('.decision')).toBeVisible();

  await tree.getByRole('link', { name: 'A long read', exact: true }).click();
  await expect(page.locator('.byline')).toBeVisible();
  await expect(tree.locator('.node-mark').first()).toBeVisible();

  // Write together: people answered each other, and its history has several authors (spec 104).
  await tree.getByRole('link', { name: 'Write together', exact: true }).click();
  // The page's own text is the first editor; comments render in editors of their own.
  await expect(page.locator('.prose').first()).toContainText('Mira Holt (example person)');
  await expect(page.getByText('Where do I find the tasks someone gave me?')).toBeVisible();
  await expect(page.getByText('Found it, thank you.')).toBeVisible();
  const together = page.url().split('/pages/')[1];
  await page.goto(`/pages/${together}/history`);
  await expect(page.locator('main')).toContainText('Lena Okoro (example person)');
  await expect(page.locator('main')).toContainText('Jonas Arden (example person)');
  await checkAccessibility(page);

  // While it exists, only Remove fits: a second one would have no key left (spec 104).
  await page.goto('/admin/settings');
  await expect(page.getByRole('button', { name: 'Remove the example space' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Add example space' })).toHaveCount(0);

  // Removing asks first, and takes the example people along.
  await page.getByRole('button', { name: 'Remove the example space' }).click();
  const dialog = page.getByRole('dialog', { name: 'Remove the example space' });
  await expect(dialog).toContainText('4 example people');
  await checkAccessibility(page);
  await dialog.getByRole('button', { name: 'Remove the example space' }).click();
  await expect(page.getByText(/^Removed on /)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Remove the example space' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Add example space' })).toBeVisible();
  const gone = await page.request.get('/api/v1/space-keys/WELCOME');
  expect(gone.status()).toBe(404);
});
