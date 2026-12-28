// SPDX-License-Identifier: Apache-2.0
// Everything can leave and come in (spec 014), by a person in a real browser.
import { inflateRawSync } from 'node:zlib';
import type { Page } from '@playwright/test';
import { ADMIN, checkAccessibility, expect, login, newSpace, publishedPage, test, pageMenu } from './helpers';
import { LOCAL_HEADER_BYTES, syntheticBackup, ZIP_LOCAL_HEADER } from './zip';

const SITE_ADDRESS = 'https://site.test';
const DEFLATED = 8;

/** Reads a zip without a module: Go wrote it with sizes in a central directory. */
function readZip(data: Buffer): Map<string, Buffer> {
  const files = new Map<string, Buffer>();
  const CENTRAL = 0x02014b50;
  let at = data.lastIndexOf(Buffer.from([0x50, 0x4b, 0x05, 0x06]));
  const count = data.readUInt16LE(at + 10);
  at = data.readUInt32LE(at + 16);
  for (let i = 0; i < count; i++) {
    expect(data.readUInt32LE(at)).toBe(CENTRAL);
    const method = data.readUInt16LE(at + 10);
    const size = data.readUInt32LE(at + 20);
    const nameLength = data.readUInt16LE(at + 28);
    const extra = data.readUInt16LE(at + 30);
    const comment = data.readUInt16LE(at + 32);
    const local = data.readUInt32LE(at + 42);
    const name = data.toString('utf8', at + 46, at + 46 + nameLength);
    expect(data.readUInt32LE(local)).toBe(ZIP_LOCAL_HEADER);
    const start = local + LOCAL_HEADER_BYTES + data.readUInt16LE(local + 26) + data.readUInt16LE(local + 28);
    const body = data.subarray(start, start + size);
    files.set(name, method === DEFLATED ? inflateRawSync(body) : body);
    at += 46 + nameLength + extra + comment;
  }
  return files;
}

const CONTENT_TYPES: Record<string, string> = {
  html: 'text/html',
  css: 'text/css',
  js: 'text/javascript',
  json: 'application/json',
};

/** Shows a built site at its own address, as a web server would. */
async function serveSite(page: Page, files: Map<string, Buffer>) {
  await page.route(`${SITE_ADDRESS}/**`, async (route) => {
    const name = new URL(route.request().url()).pathname.slice(1) || 'index.html';
    const body = files.get(name);
    if (!body) {
      await route.fulfill({ status: 404, body: 'not found' });
      return;
    }
    await route.fulfill({ body, contentType: CONTENT_TYPES[name.split('.').pop() ?? ''] ?? 'text/plain' });
  });
}

test('a page leaves as a file through the dialog, by keyboard', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Exports');
  const id = await publishedPage(page, space.id, 'Leaving', 'words to take along');
  await page.goto(`/pages/${id}`);
  await pageMenu(page, 'Export', 'Plain text');
  const dialog = page.getByRole('dialog', { name: 'Export' });
  // The sub-menu of More chooses the format the dialog starts with.
  await expect(dialog.getByLabel('Format')).toHaveValue('text');
  await checkAccessibility(page);
  await dialog.getByRole('button', { name: 'Export' }).press('Enter');
  const link = dialog.getByRole('link', { name: 'Download' });
  await expect(link).toBeVisible();
  const href = await link.getAttribute('href');
  const res = await page.request.get(href ?? '');
  expect(await res.text()).toContain('words to take along');
});

test('choosing pages says how many, and nothing chosen says why it cannot start', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Choosing');
  const parent = await publishedPage(page, space.id, 'Parent page', 'x');
  await publishedPage(page, space.id, 'Child page', 'y', parent);
  await page.goto(`/pages/${parent}`);
  await pageMenu(page, 'Export', 'Markdown');
  const dialog = page.getByRole('dialog', { name: 'Export' });
  await dialog.getByLabel('Choose pages').first().check();
  await expect(dialog.getByRole('button', { name: 'Export' })).toBeDisabled();
  await expect(dialog.getByText('Choose at least one page.')).toBeVisible();
  await dialog.getByRole('checkbox', { name: 'Parent page' }).check();
  await expect(dialog.getByText('2 pages chosen')).toBeVisible();
  await dialog.getByRole('checkbox', { name: 'Child page' }).uncheck();
  await expect(dialog.getByText('1 page chosen')).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Export' })).toBeEnabled();
});

test('an import shows its report first, runs when asked, and can be undone', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Imports');
  await page.goto(`/spaces/${space.key}/settings?section=import`);
  await page
    .locator('label.file-picker', { hasText: 'Import' })
    .locator('input')
    .setInputFiles({
      name: 'Report first.md',
      mimeType: 'text/markdown',
      buffer: Buffer.from('---\nodd: thing\n---\n# Inside\n'),
    });
  await expect(page.getByText('The front matter key "odd" was left out.', { exact: false })).toBeVisible();
  const tree = await page.request.get(`/api/v1/spaces/${space.id}/tree`);
  expect(await tree.text()).not.toContain('Report first');

  await page.getByRole('button', { name: 'Import', exact: true }).click();
  await expect(page.getByText('The import is done.')).toBeVisible();
  await checkAccessibility(page);
  await page.getByRole('button', { name: 'Undo this import' }).click();
  await expect(page.getByText('The import was undone.', { exact: false })).toBeVisible();
});

test('an upload over the import limit says so with both sizes, before it is sent', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const policy = (limit: number) =>
    page.request.put('/api/v1/admin/export-policy', {
      data: { rules: [], limits: { max_export_mib: 100, max_import_mib: limit } },
    });
  expect((await policy(1)).status()).toBe(204);
  try {
    const space = await newSpace(page, 'Too large');
    await page.goto(`/spaces/${space.key}/settings?section=import`);
    let sent = false;
    page.on('request', (request) => {
      if (request.method() === 'POST' && request.url().includes('/imports')) sent = true;
    });
    await page
      .locator('label.file-picker', { hasText: 'Import' })
      .locator('input')
      .setInputFiles({
        name: 'large.zip',
        mimeType: 'application/zip',
        buffer: Buffer.alloc(2 * 1024 * 1024),
      });
    await expect(page.getByRole('alert')).toContainText(
      'This file is 2.0 MiB, and an import takes at most 1.0 MiB.',
    );
    expect(sent).toBe(false);
    await checkAccessibility(page);
  } finally {
    expect((await policy(100)).status()).toBe(204);
  }
});

test.describe('a space backup from Confluence over the import limit', () => {
  const CHOOSE = { hasText: 'Choose a space backup' };
  const TWO_MIB = { name: 'large.zip', mimeType: 'application/zip', buffer: Buffer.alloc(2 * 1024 * 1024) };

  const withLimit = async (page: Page, limit: number, body: () => Promise<void>) => {
    const policy = (value: number) =>
      page.request.put('/api/v1/admin/export-policy', {
        data: { rules: [], limits: { max_export_mib: 100, max_import_mib: value } },
      });
    expect((await policy(limit)).status()).toBe(204);
    try {
      await body();
    } finally {
      expect((await policy(100)).status()).toBe(204);
    }
  };

  test('is refused in the browser, with both sizes', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await withLimit(page, 1, async () => {
      await page.goto('/admin/import-space');
      await page.locator('label.file-picker', CHOOSE).locator('input').setInputFiles(TWO_MIB);
      await expect(page.getByRole('alert')).toContainText(
        'This file is 2.0 MiB, and an import takes at most 1.0 MiB.',
      );
    });
  });

  test('is refused by the server in its own words when the browser did not know the limit', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    await withLimit(page, 1, async () => {
      // The browser is told a limit that is no longer true, as a page left open while an
      // administrator lowers the limit would be, so the server is the one to refuse.
      await page.route('**/api/v1/import-limit', (route) => route.fulfill({ json: { max_import_mib: 100 } }));
      await page.goto('/admin/import-space');
      await page.locator('label.file-picker', CHOOSE).locator('input').setInputFiles(TWO_MIB);
      await expect(page.getByRole('alert')).toContainText('The upload is larger than the limit of 1 MiB.');
    });
  });
});

test('an upload that something in front of the server refuses for size says so in words', async ({
  page,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Refused early');
  // A reverse proxy with a limit of its own answers 413 with no words, as HTTP/2 does with no status text.
  await page.route('**/api/v1/spaces/*/imports*', (route) =>
    route.fulfill({ status: 413, contentType: 'text/plain', body: '' }),
  );
  await page.goto(`/spaces/${space.key}/settings?section=import`);
  await page
    .locator('label.file-picker', { hasText: 'Import' })
    .locator('input')
    .setInputFiles({ name: 'small.zip', mimeType: 'application/zip', buffer: Buffer.alloc(1024) });
  await expect(page.getByRole('alert')).toContainText(
    'The upload was refused because the file is too large.',
  );
  await checkAccessibility(page);
});

test('a space backup from Confluence comes in as a new space, after its report', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const key = `CF${Date.now().toString(36).toUpperCase()}`;
  await page.goto('/admin/import-space');
  await expect(page.getByRole('heading', { name: 'From Confluence' })).toBeVisible();
  await page
    .locator('label.file-picker', { hasText: 'Choose a space backup' })
    .locator('input')
    .setInputFiles({ name: 'backup.zip', mimeType: 'application/zip', buffer: syntheticBackup(key) });
  await expect(page.getByText(`Space ${key}: Invented space`)).toBeVisible();
  await expect(page.getByText('Invented child')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Undo this import' })).toHaveCount(0);
  await checkAccessibility(page);
  await page.getByRole('button', { name: 'Import', exact: true }).click();
  await expect(page.getByText('The import is done.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Undo this import' })).toHaveCount(0);
  const spaces = await page.request.get('/api/v1/spaces');
  expect(await spaces.text()).toContain(key);
});

test('an account of a Confluence backup gets a name or a person before the import runs', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const key = `CP${Date.now().toString(36).toUpperCase()}`;
  const group = `Readers ${key}`;
  const made = await page.request.post('/api/v1/admin/groups', { data: { name: group } });
  expect(made.ok(), await made.text()).toBeTruthy();
  await page.goto('/admin/import-space');
  const uploaded = page.waitForResponse(
    (r) => r.url().includes('/api/v1/admin/confluence-imports') && r.request().method() === 'POST',
  );
  await page
    .locator('label.file-picker', { hasText: 'Choose a space backup' })
    .locator('input')
    .setInputFiles({ name: 'backup.zip', mimeType: 'application/zip', buffer: syntheticBackup(key, group) });
  const runId = ((await (await uploaded).json()) as { id: string }).id;
  const table = page.getByRole('table', { name: 'Accounts in this backup' });
  await expect(table.getByRole('rowheader', { name: 'invented.user' })).toBeVisible();
  await expect(
    page.getByText('Accounts: 1. Matched to a person: 0. Given a name: 0. Not matched: 1.'),
  ).toBeVisible();
  await table.getByLabel('Display name for invented.user').fill('Invented Person');
  await page.getByLabel('New key for the space').fill(key);
  await expect(page.getByText('1 macro uses this site.')).toBeVisible();
  await page.getByLabel('Address of Jira site invented-server').fill('https://jira.invented.example');
  await checkAccessibility(page);
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(
    page.getByText('Accounts: 1. Matched to a person: 0. Given a name: 1. Not matched: 0.'),
  ).toBeVisible();
  const person = table.getByRole('combobox', { name: 'Find the person for invented.user' });
  await person.click();
  await page.getByRole('option').first().click();
  await expect(table.getByLabel('Display name for invented.user')).toBeDisabled();
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(
    page.getByText('Accounts: 1. Matched to a person: 1. Given a name: 0. Not matched: 0.'),
  ).toBeVisible();
  // A group is offered by its name and matched only when it is confirmed; a group nobody made
  // here has nothing to confirm and stays closed.
  const groups = page.getByRole('table', { name: 'Groups in this backup' });
  await expect(groups.getByRole('rowheader', { name: group })).toBeVisible();
  await expect(groups.getByText('No group of this name here')).toBeVisible();
  const confirm = groups.getByRole('checkbox', { name: `Use the group ${group}` });
  await expect(confirm).not.toBeChecked();
  await confirm.check();
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(confirm).toBeChecked();
  // The report was made with no choices, so it counts the page of the group as closed. Counted
  // again with the group confirmed, it counts none.
  await expect(
    page.getByText(/With the choices this report was made with, 1 page stays closed/),
  ).toBeVisible();
  await page.getByRole('button', { name: 'Count the closed pages again' }).click();
  await expect
    .poll(async () => {
      const run = await page.request.get(`/api/v1/imports/${runId}`);
      const body = (await run.json()) as { state: string; report: { confluence: { closed_pages: number } } };
      return body.state === 'ready' ? body.report.confluence.closed_pages : -1;
    })
    .toBe(0);
  await expect(groups).toBeVisible();
  await expect(confirm).toBeChecked();
  await expect(page.getByText(/stays? closed to you because of/)).toHaveCount(0);
  const mapping = await page.request.get(`/api/v1/imports/${runId}/mapping`);
  expect(((await mapping.json()) as { groups?: Record<string, string> }).groups).toEqual({
    [group.toLowerCase()]: (await made.json()).id,
  });
});

test('a public site goes through a preview, and works by keyboard without the wiki', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const on = await page.request.put('/api/v1/admin/export-policy', {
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
  const space = await newSpace(page, 'Open space');
  const shown = await publishedPage(page, space.id, 'Shown to the world', 'a findable word');
  await publishedPage(page, space.id, 'Left inside', 'plantedsecret');

  await page.goto(`/spaces/${space.key}/sites`);
  await page.getByLabel('Name').last().fill('Our docs');
  await page.getByRole('button', { name: 'Create site' }).click();
  await page.getByRole('checkbox', { name: 'Shown to the world' }).check();
  await page.getByRole('button', { name: 'Save' }).nth(1).click();
  await page.getByRole('button', { name: 'Show what would change' }).click();
  await expect(page.getByRole('heading', { name: 'Added' })).toBeVisible();
  await checkAccessibility(page);
  const publish = page.getByRole('button', { name: 'Publish', exact: true });
  await expect(publish).toBeDisabled();
  await page.getByLabel('Type Our docs to publish for the first time').fill('Our docs');
  await publish.click();
  await expect(page.getByRole('link', { name: 'Download as zip' })).toBeVisible();

  const sites = await page.request.get(`/api/v1/spaces/${space.id}/sites`);
  const { sites: list } = (await sites.json()) as { sites: { id: string }[] };
  const zip = await page.request.get(`/api/v1/sites/${list[0]?.id}/download`);
  const files = readZip(await zip.body());
  expect(files.get('search.json')?.toString()).not.toContain('plantedsecret');

  await serveSite(page, files);
  await page.goto(`${SITE_ADDRESS}/index.html`);
  await expect(page.getByRole('link', { name: 'Shown to the world' }).first()).toBeVisible();
  await checkAccessibility(page);
  await page.getByLabel('Search this site').focus();
  await page.keyboard.type('findable');
  const hit = page.getByRole('status').getByRole('link', { name: 'Shown to the world' });
  await expect(hit).toBeVisible();
  // The results are drawn again after each letter, so on a slow machine the focused link can be
  // replaced before Enter lands. Enter on the link must still open the page.
  await expect(async () => {
    await hit.focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('heading', { name: 'Shown to the world', level: 1 })).toBeVisible({
      timeout: 2000,
    });
  }).toPass();
  await checkAccessibility(page);

  await page.goto(`/pages/${shown}`);
  await expect(page.getByText('Public', { exact: true })).toBeVisible();
});

test('the address of a public link is shown once, when it is made', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const on = await page.request.put('/api/v1/admin/export-policy', {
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
  const space = await newSpace(page, 'Linked space');
  const id = await publishedPage(page, space.id, 'Linked page', 'for everyone');
  const openDialog = async () => {
    await page.goto(`/pages/${id}`);
    await page.getByRole('button', { name: 'Share' }).click();
    await page.getByRole('button', { name: 'Public link' }).click();
    return page.getByRole('dialog', { name: 'Public link' });
  };

  let dialog = await openDialog();
  await dialog.getByRole('button', { name: 'Make a public link' }).click();
  const address = dialog.locator('code');
  await expect(address).toHaveText(/^\/links\/[0-9a-f]{32}\/$/);
  await expect(dialog.getByText('it is shown only this once')).toBeVisible();
  await checkAccessibility(page);
  const token = ((await address.textContent()) ?? '').split('/')[2] ?? '';

  dialog = await openDialog();
  await expect(dialog.getByText('Its address was shown once')).toBeVisible();
  await expect(dialog.locator('code')).toHaveCount(0);
  await expect(dialog).not.toContainText(token);
  await checkAccessibility(page);
  await dialog.getByRole('button', { name: 'Make a new link' }).click();
  await expect(dialog.locator('code')).toHaveText(/^\/links\/[0-9a-f]{32}\/$/);
  await expect(dialog.locator('code')).not.toHaveText(`/links/${token}/`);

  // Once withdrawn, the dialog no longer says that the page is public.
  await dialog.getByRole('button', { name: 'Withdraw' }).click();
  await expect(dialog.getByRole('button', { name: 'Make a public link' })).toBeVisible();
  await expect(dialog.getByText('is public on the public host')).toHaveCount(0);
});
