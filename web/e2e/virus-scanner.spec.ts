// SPDX-License-Identifier: Apache-2.0
// The virus scanner in the browser (spec 111, wave AV1). scripts/e2e leaves this part off, because
// the test installation has no scanner and every upload would wait; a test that needs it on says so
// through the answers the screen gets. The server side, with a stand-in scanner and EICAR, is
// tested in internal/app/virus_scanner_test.go.
import type { Page } from '@playwright/test';
import { ADMIN, checkAccessibility, expect, login, test } from './helpers';

const FILE = 'a1b2c3d4-0000-4000-8000-000000000009';
const PACKED = 'a1b2c3d4-0000-4000-8000-000000000010';

/** The group Security of the sidebar of the administration. */
const securityGroup = (page: Page) =>
  page
    .locator('.settings-group')
    .filter({ has: page.getByRole('button', { name: 'Security', exact: true }) });

/** Tells the screen the part is on, without turning it on for the other suites. */
async function partOn(page: Page) {
  await page.route('**/api/v1/system/capabilities', async (route) => {
    const response = await route.fetch();
    const on = (await response.json()) as Record<string, boolean>;
    return route.fulfill({ response, json: { ...on, virus_scanner: true } });
  });
}

const WAITING = {
  configured: true,
  protocol: 'icap',
  answering: false,
  checked_at: '2026-12-05T09:00:00Z',
  counts: { pending: 2, rejected: 0, stuck: 2 },
  files: [
    {
      id: FILE,
      attachment_id: FILE,
      filename: 'minutes.docx',
      version: 1,
      space_id: FILE,
      space_name: 'Engineering',
      uploaded_by: FILE,
      uploader_name: 'Robin Example',
      state: 'pending',
      finding: '',
      problem: 'timeout',
      attempts: 2,
      queued_at: '2026-12-05T08:00:00Z',
      scanned_at: null,
      trashed: false,
    },
    {
      id: PACKED,
      attachment_id: PACKED,
      filename: 'packed.zip',
      version: 1,
      space_id: FILE,
      space_name: 'Engineering',
      uploaded_by: FILE,
      uploader_name: 'Robin Example',
      state: 'pending',
      finding: '',
      problem: 'too_large',
      attempts: 1,
      queued_at: '2026-12-05T08:00:00Z',
      scanned_at: null,
      trashed: false,
    },
  ],
};

test.beforeEach(async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
});

test('with the part off, Security has no entry for the scanner and the address says the part is off', async ({
  page,
}) => {
  await page.goto('/admin/virus-scanner');
  await expect(page.getByText(/experimental part, and it is off/)).toBeVisible();
  await expect(securityGroup(page).getByRole('link', { name: /Virus scanner/ })).toHaveCount(0);
  // The server agrees: the route of a part that is off is not there.
  expect((await page.request.get('/api/v1/admin/virus-scanner')).status()).toBe(404);
  await checkAccessibility(page);
});

test('a scanner that does not answer is a warning, and each waiting file says why', async ({ page }) => {
  await partOn(page);
  await page.route('**/api/v1/admin/virus-scanner', (route) => route.fulfill({ json: WAITING }));
  let asked = '';
  await page.route('**/api/v1/admin/virus-scanner/files/*/scan', (route) => {
    asked = route.request().url();
    return route.fulfill({ status: 204 });
  });
  await page.goto('/admin/virus-scanner');
  await expect(page.getByRole('heading', { name: 'Virus scanner', level: 1 })).toBeVisible();
  await expect(securityGroup(page).getByRole('link', { name: /Virus scanner/ })).toBeVisible();
  await expect(page.getByText('The scanner does not answer', { exact: true })).toBeVisible();
  await expect(
    page.getByText('The ICAP scanner did not answer its last check.', { exact: false }),
  ).toBeVisible();
  const row = page.getByRole('row', { name: /minutes\.docx/ });
  await expect(row).toContainText('Waiting');
  await expect(row).toContainText('The scanner did not answer in time.');
  await expect(row).toContainText('2 tries.');
  // A file past the limits of the scanner says so, and that it waits for someone to act.
  const packed = page.getByRole('row', { name: /packed\.zip/ });
  await expect(packed).toContainText('Too large to scan');
  await expect(packed).toContainText('It is not tried again until someone asks.');
  await row.getByRole('button', { name: 'Scan again' }).click();
  await expect.poll(() => asked).toContain(`/api/v1/admin/virus-scanner/files/${FILE}/scan`);
  await expect(page.getByRole('link', { name: 'Read more in the documentation' })).toHaveAttribute(
    'href',
    /operations\/virus-scanner\.md$/,
  );
  await checkAccessibility(page);
});

test('the summary of the administration leads to the scanner when files wait or were rejected', async ({
  page,
}) => {
  await page.route('**/api/v1/admin/attention', async (route) => {
    const response = await route.fetch();
    const answer = (await response.json()) as { items: unknown[] };
    return route.fulfill({
      response,
      json: {
        ...answer,
        items: [...answer.items, { kind: 'files_rejected', count: 2 }, { kind: 'files_waiting', count: 1 }],
      },
    });
  });
  await page.goto('/admin/summary');
  await expect(page.getByText('The virus scanner rejected 2 files. Nobody can open them.')).toBeVisible();
  await expect(page.getByText('1 file has waited more than 15 minutes for the virus scanner.')).toBeVisible();
});
