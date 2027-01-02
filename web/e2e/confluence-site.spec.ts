// SPDX-License-Identifier: Apache-2.0
// Reading a space from a Confluence Cloud site (spec 125, wave CI2a). The test installation calls no
// other host, so the answers about the site are routed; the server's own behaviour with a site that
// is served from this machine is proved by the Go tests. Everything here is invented.
import type { Page } from '@playwright/test';
import { ADMIN, checkAccessibility, expect, login, test } from './helpers';

const CONNECTION = '11111111-1111-4111-8111-111111111111';
const FAKE_TOKEN = 'invented-token-for-the-form';

const run = {
  id: CONNECTION,
  kind: 'confluence',
  state: 'ready',
  source: 'site',
  filename: 'INV (site)',
  space_id: null,
  touched: null,
  report: {
    pages: 3,
    files: 1,
    comments: 1,
    versions: 3,
    tree: [
      { title: 'Invented home', depth: 0 },
      { title: 'Invented guide', depth: 1 },
      { title: 'An invented board', depth: 1 },
    ],
    warnings: ['1 items could not be read with this token, and stay out.'],
    confluence: { space: { key: 'INV', name: 'Invented space' }, closed_pages: 0 },
  },
};

/** Answers the routes of a connection as the server would for an invented site. */
async function routeInventedSite(page: Page) {
  const asked: { connect: { allow_hosts: boolean; token: string }[] } = { connect: [] };
  await page.route('**/api/v1/admin/confluence-connections', async (route) => {
    const body = route.request().postDataJSON() as { allow_hosts: boolean; token: string };
    asked.connect.push(body);
    if (!body.allow_hosts) {
      await route.fulfill({
        status: 409,
        contentType: 'application/json',
        body: JSON.stringify({
          error: {
            code: 'outward_host_missing',
            message: 'This installation does not call invented.example yet. Confirm that it may.',
          },
        }),
      });
      return;
    }
    await route.fulfill({
      status: 201,
      contentType: 'application/json',
      body: JSON.stringify({
        id: CONNECTION,
        account: 'Invented Reader',
        host: 'invented.example',
        scopes: [],
      }),
    });
  });
  await page.route(`**/api/v1/admin/confluence-connections/${CONNECTION}/spaces`, (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        spaces: [
          { id: '9001', key: 'INV', name: 'Invented space', type: 'global' },
          { id: '9002', key: 'OTH', name: 'Another invented space', type: 'global' },
        ],
      }),
    }),
  );
  await page.route(`**/api/v1/admin/confluence-connections/${CONNECTION}/imports`, (route) =>
    route.fulfill({ status: 202, contentType: 'application/json', body: JSON.stringify(run) }),
  );
  await page.route(`**/api/v1/imports/${CONNECTION}`, (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(run) }),
  );
  return asked;
}

test('a space of a site is read, and imported once the token is given again', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const asked = await routeInventedSite(page);
  const sent: { url: string; body: unknown }[] = [];
  const keep = (url: string, body: unknown) => sent.push({ url, body });
  await page.route(`**/api/v1/imports/${CONNECTION}/mapping`, async (route) => {
    if (route.request().method() === 'PUT') {
      keep('mapping', route.request().postDataJSON());
      await route.fulfill({ json: run });
      return;
    }
    await route.fulfill({ json: { space_key: 'INV' } });
  });
  await page.route(`**/api/v1/admin/confluence-connections/${CONNECTION}`, async (route) => {
    keep('token', route.request().postDataJSON());
    await route.fulfill({ json: { id: CONNECTION, account: 'Invented Reader', host: 'invented.example' } });
  });
  await page.route(`**/api/v1/imports/${CONNECTION}/run`, async (route) => {
    keep('run', null);
    await route.fulfill({ status: 202, json: run });
  });
  await page.goto('/admin/import-space');
  await expect(page.getByRole('heading', { name: 'From a Confluence Cloud site' })).toBeVisible();
  // Every scope is a read scope, and they are listed for whoever makes the token.
  await page.getByText('The read scopes a token with scopes needs').click();
  await expect(page.getByText('read:page:confluence')).toBeVisible();
  await page.getByLabel(/^Address of the site/).fill('https://invented.example');
  await page.getByLabel('E-mail address of the token').fill('reader@example.com');
  const token = page.getByLabel('Token', { exact: true });
  await expect(token).toHaveAttribute('type', 'password');
  await token.fill(FAKE_TOKEN);
  await page.getByRole('button', { name: 'Connect' }).click();
  await expect(page.locator('.notice-warning')).toContainText(
    'This installation does not call this site yet',
  );
  await checkAccessibility(page);
  await page.getByRole('button', { name: 'Allow this host and connect' }).click();
  await expect(page.getByText('Connected to invented.example as Invented Reader.')).toBeVisible();
  // The token went to the server twice, once for each answer, and the form holds none any more.
  expect(asked.connect.map((c) => c.allow_hosts)).toEqual([false, true]);
  expect(await page.content()).not.toContain(FAKE_TOKEN);
  await page.getByRole('combobox', { name: 'Space' }).selectOption('9001');
  await page.getByRole('button', { name: 'Read this space' }).click();
  await expect(page.getByText('Space INV: Invented space')).toBeVisible();
  await expect(page.getByText('Invented guide')).toBeVisible();
  await expect(page.getByText('1 items could not be read with this token, and stay out.')).toBeVisible();
  // Nothing is written without the token, which the read wiped.
  const go = page.getByRole('button', { name: 'Import', exact: true });
  await expect(go).toBeDisabled();
  await checkAccessibility(page);
  // The e-mail address of the form before is there again; the token is not.
  await expect(page.getByLabel('E-mail address of the token')).toHaveValue('reader@example.com');
  await expect(page.getByLabel('Token', { exact: true })).toHaveValue('');
  await page.getByLabel('Also bring older versions of files').check();
  await page.getByLabel('Token', { exact: true }).fill(FAKE_TOKEN);
  await go.click();
  await expect.poll(() => sent.map((s) => s.url)).toEqual(['mapping', 'token', 'run']);
  expect(sent[0]?.body).toEqual({ older_file_versions: true });
  expect(await page.content()).not.toContain(FAKE_TOKEN);
});

test('a connection to a site can be removed before a space is read', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await routeInventedSite(page);
  let removed = false;
  await page.route(`**/api/v1/admin/confluence-connections/${CONNECTION}`, async (route) => {
    if (route.request().method() === 'DELETE') {
      removed = true;
      await route.fulfill({ status: 204 });
      return;
    }
    await route.fallback();
  });
  await page.goto('/admin/import-space');
  await page.getByLabel(/^Address of the site/).fill('https://invented.example');
  await page.getByLabel('Token', { exact: true }).fill(FAKE_TOKEN);
  await page.getByRole('button', { name: 'Connect' }).click();
  await page.getByRole('button', { name: 'Allow this host and connect' }).click();
  await page.getByRole('button', { name: 'Remove the connection' }).click();
  await expect(page.getByLabel(/^Address of the site/)).toBeVisible();
  expect(removed).toBe(true);
});
