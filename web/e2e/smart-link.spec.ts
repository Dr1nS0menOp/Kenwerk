// SPDX-License-Identifier: Apache-2.0
// Spec 127, wave CR2 (EDT-067): a smart link is an item with a card of an outside page. That the
// gateway itself fetches and refuses rightly is tested in Go, against a site of its own.
import type { Page } from '@playwright/test';
import { ADMIN, checkAccessibility, expect, login, newSpace, test } from './helpers';

const ADDRESS = 'https://example.com/seasons';

async function smartLink(page: Page, spaceId: string, title: string, link: string): Promise<string> {
  const made = await page.request.post('/api/v1/pages', {
    data: { space_id: spaceId, title, kind: 'link', display: 'card', link },
  });
  expect(made.status(), await made.text()).toBe(201);
  return ((await made.json()) as { id: string }).id;
}

test('with no domain allowed a smart link is named after its site and shows the plain address', async ({
  page,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Smart links');
  await page.goto(`/spaces/${space.key}`);
  await page.getByRole('button', { name: 'Create in this space' }).click();
  await page.getByRole('menuitem', { name: 'Smart link', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'New smart link' });
  await expect(dialog).toBeVisible();
  await checkAccessibility(page);
  await dialog.getByLabel('Address').fill(ADDRESS);
  await dialog.getByRole('button', { name: 'Create' }).click();
  await expect(dialog).toHaveCount(0);

  await expect(page.getByRole('heading', { level: 1, name: 'example.com' })).toBeVisible();
  const card = page.getByRole('region', { name: 'Smart link' });
  await expect(card).toHaveAttribute('aria-busy', 'false');
  await expect(card.getByText(ADDRESS)).toBeVisible();
  await expect(card.locator('img')).toHaveCount(0);
  const open = card.getByRole('link', { name: /^Open/ });
  await expect(open).toHaveAttribute('href', ADDRESS);
  await expect(open).toHaveAttribute('rel', 'noopener noreferrer');
  // In the tree it is a page of Kenwerk, not a way out.
  const row = page.getByRole('navigation', { name: 'Pages' }).getByRole('link', { name: 'example.com' });
  await expect(row).toHaveAttribute('href', /\/pages\//);
});

test('a preview shows as text, with its picture from Kenwerk, and a lost picture breaks nothing', async ({
  page,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Previews');
  const id = await smartLink(page, space.id, 'Seasons', ADDRESS);
  await page.route('**/api/v1/pages/*/preview', (route) =>
    route.fulfill({
      json: {
        preview: { title: '<b>A year</b>', description: 'By month.', site_name: '', picture: 'c0ffee' },
      },
    }),
  );
  await page.route('**/api/v1/pages/*/preview/picture?*', (route) =>
    route.fulfill({ path: 'e2e/fixtures/drawing-outside-image.png' }),
  );
  await page.goto(`/pages/${id}`);
  const card = page.getByRole('region', { name: 'Smart link' });
  await expect(card.getByText('<b>A year</b>')).toBeVisible();
  await expect(card.getByText('By month.')).toBeVisible();
  await expect(card.locator('img')).toHaveAttribute(
    'src',
    new RegExp(`^/api/v1/pages/${id}/preview/picture`),
  );

  await page.unroute('**/api/v1/pages/*/preview/picture?*');
  await page.route('**/api/v1/pages/*/preview/picture?*', (route) => route.fulfill({ status: 404 }));
  await page.reload();
  await expect(card.getByText('<b>A year</b>')).toBeVisible();
  await expect(card.locator('img')).toHaveCount(0);
});

test('a smart link to a page here shows that page, and turns into a link and back', async ({
  page,
  baseURL,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Inside');
  const id = await smartLink(page, space.id, 'Our home', `${baseURL}/pages/${space.home_page_id}`);
  await page.goto(`/pages/${id}`);
  const card = page.getByRole('region', { name: 'Smart link' });
  await expect(card.getByRole('link', { name: 'Open' })).toHaveAttribute(
    'href',
    `/pages/${space.home_page_id}`,
  );

  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Convert' }).click();
  await page.getByRole('menuitem', { name: 'To a link' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Turn into link' }).click();
  await expect(card).toHaveCount(0);
  const row = page.getByRole('navigation', { name: 'Pages' }).getByRole('link', { name: 'Our home' });
  await expect(row).toHaveAttribute('target', '_blank');

  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Convert' }).click();
  await page.getByRole('menuitem', { name: 'To a smart link' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Turn into smart link' }).click();
  await expect(card).toBeVisible();
});

test('an administrator allows a domain and takes it off again', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/outgoing');
  await expect(page.getByRole('heading', { name: 'Domains that smart links may show' })).toBeVisible();
  const domain = page.getByLabel('Domain', { exact: true });
  await domain.fill('localhost');
  await page.getByRole('button', { name: 'Allow this domain' }).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await domain.fill('Example.COM.');
  await page.getByRole('button', { name: 'Allow this domain' }).click();
  const remove = page.getByRole('button', { name: 'Remove example.com' });
  await expect(remove).toBeVisible();
  await expect(domain).toHaveValue('');
  await remove.click();
  await expect(remove).toHaveCount(0);
});
