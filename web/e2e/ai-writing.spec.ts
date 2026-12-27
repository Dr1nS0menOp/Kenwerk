// SPDX-License-Identifier: Apache-2.0
// The AI model and Write with it, in the browser (spec 127, wave CR4). With E2E_AI set the whole path
// runs against the fake AI of fake-ai.mjs, from connecting it to the unpublished page; without it
// that part is skipped, and what remains needs no AI. No test reaches a real provider.
import type { Page } from '@playwright/test';
import {
  ADMIN,
  adminRequest,
  checkAccessibility,
  createUser,
  expect,
  login,
  newSpace,
  PASSWORD,
  publishedPage,
  test,
  totpCode,
  unique,
} from './helpers';

const FAKE = 'http://fake-ai:8090';
const AI_SECTION = '/admin/ai-model';
const CODE = 'Code from your authenticator app, or a recovery code';

interface Seen {
  requests: string[];
  left: number;
}

const seenByTheFake = async (page: Page) => (await (await page.request.get(`${FAKE}/seen`)).json()) as Seen;

/** Opens the menu of the plus in the sidebar. */
async function openCreateMenu(page: Page) {
  await page.getByRole('button', { name: 'Create in this space' }).click();
  await expect(page.getByRole('menuitem', { name: 'Start from template', exact: true })).toBeVisible();
}

// First in this file, because the tests with the fake AI turn the part on.
test('with no AI, only a system administrator is asked to connect one, and is told that the part is off', async ({
  page,
  browser,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'No AI yet');
  await page.goto(`/spaces/${space.key}`);
  await openCreateMenu(page);
  await checkAccessibility(page);
  await page.getByRole('menuitem', { name: 'Connect an AI', exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`${AI_SECTION}$`));
  await expect(page.getByText('Writing with an AI is an experimental part, and it is off')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Open Organising' })).toHaveAttribute(
    'href',
    '/admin/organising',
  );
  expect((await page.request.get('/api/v1/ai')).status()).toBe(404);

  const email = `${unique('writer')}@example.com`;
  await createUser(browser, email, 'member', ['use_product', 'create_space']);
  const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
  const writer = await context.newPage();
  await login(writer, email);
  const own = await newSpace(writer, 'A member');
  await writer.goto(`/spaces/${own.key}`);
  await openCreateMenu(writer);
  await expect(writer.getByRole('menuitem', { name: /AI|Write with/ })).toHaveCount(0);
  await context.close();
});

test.describe('with the fake AI', () => {
  test.describe.configure({ mode: 'serial' });
  test.skip(!process.env.E2E_AI, 'needs E2E_AI=1');

  test('an administrator connects an AI, checks it and turns it on', async ({ browser }) => {
    const { api, close } = await adminRequest(browser);
    const { on } = (await (await api.get('/api/v1/admin/experimental')).json()) as { on: string[] };
    expect((await api.put('/api/v1/admin/experimental', { data: { on: [...on, 'ai'] } })).ok()).toBeTruthy();
    await close();

    const email = `${unique('keeper')}@example.com`;
    await createUser(browser, email, 'member', ['use_product', 'administrator', 'system_administrator']);
    const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
    const page = await context.newPage();
    await login(page, email);
    const setup = await page.request.post('/api/v1/me/totp/begin', { data: { password: PASSWORD } });
    const { secret } = (await setup.json()) as { secret: string };
    const confirmed = await page.request.post('/api/v1/me/totp/confirm', {
      data: { code: totpCode(secret) },
    });
    const { recovery_codes: codes } = (await confirmed.json()) as { recovery_codes: string[] };

    await page.goto(AI_SECTION);
    await page.getByRole('button', { name: 'Connect an AI' }).click();
    await page.getByLabel(/^Name/).fill('Scribe');
    await page.getByLabel(/^Address/).fill(`${FAKE}/v1`);
    await page.getByLabel('The AI is on our own network').check();
    await page.getByLabel(/^Model/).fill('fake-model');
    await page.getByLabel(new RegExp(`^${CODE}`)).fill(codes[0]!);
    await checkAccessibility(page);
    await page.getByRole('button', { name: 'Connect an AI' }).click();

    // Saving turns nothing on.
    const use = page.getByLabel('People may write with Scribe');
    await expect(use).not.toBeChecked();
    await page.getByRole('button', { name: 'Check', exact: true }).click();
    await expect(page.getByText(/^The model fake-model answered in \d+ milliseconds?\.$/)).toBeVisible();
    await use.click();
    await expect(use).toBeChecked();
    await context.close();
  });

  test('a person accepts, chooses a page, follows the text and gets an unpublished page', async ({
    page,
    browser,
  }) => {
    const email = `${unique('writer')}@example.com`;
    await createUser(browser, email, 'member', ['use_product', 'create_space']);
    await login(page, email);
    const space = await newSpace(page, 'Writing');
    const source = unique('Budget');
    await publishedPage(page, space.id, source, 'Numbers of the year');
    const before = await seenByTheFake(page);

    await page.goto(`/spaces/${space.key}`);
    await openCreateMenu(page);
    await checkAccessibility(page);
    await page.getByRole('menuitem', { name: 'Write with Scribe', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Write with Scribe' });
    await expect(dialog.getByText('This goes to fake-ai:8090')).toBeVisible();
    const accept = dialog.getByRole('button', { name: 'Accept and write' });
    await expect(accept).toBeDisabled();
    await dialog.getByLabel('What should Scribe write?').fill('Write a release plan');
    const search = dialog.getByRole('searchbox', { name: /^Base it on/ });
    // The search finds a page a moment after it was published.
    await expect(async () => {
      await search.fill('');
      await search.fill(source);
      await dialog.getByRole('button', { name: source }).click({ timeout: 1000 });
    }).toPass();
    await expect(dialog.getByRole('button', { name: 'Remove' })).toBeVisible();
    await checkAccessibility(page);
    expect((await seenByTheFake(page)).requests).toHaveLength(before.requests.length);

    await accept.click();
    await expect(page).toHaveURL(/\/edit$/);
    await expect(
      page.getByText('Written by Scribe from your request. Read it before you publish.'),
    ).toBeVisible();
    const editor = page.locator('.ProseMirror').first();
    await expect(editor).toContainText('First we test.');
    await expect(editor.locator('img')).toHaveCount(0);
    const { requests } = await seenByTheFake(page);
    expect(requests.at(-1)).toContain('Numbers of the year');

    // The person accepted once; the next request only says Write.
    await page.goto(`/spaces/${space.key}`);
    await openCreateMenu(page);
    await page.getByRole('menuitem', { name: 'Write with Scribe', exact: true }).click();
    await expect(dialog.getByRole('button', { name: 'Write', exact: true })).toBeVisible();
    await expect(dialog.getByText(/^This goes to/)).toHaveCount(0);

    // Stop ends the call to the AI, keeps the request and makes no page.
    await dialog.getByLabel('What should Scribe write?').fill('Please never finish');
    await dialog.getByRole('button', { name: 'Write', exact: true }).click();
    await expect(dialog.getByText('Only the start')).toBeVisible();
    await checkAccessibility(page);
    await dialog.getByRole('button', { name: 'Stop' }).click();
    await expect(dialog.getByText('You stopped the writing. Your request is still here.')).toBeVisible();
    await expect(dialog.getByLabel('What should Scribe write?')).toHaveValue('Please never finish');
    await expect.poll(async () => (await seenByTheFake(page)).left).toBe(before.left + 1);
  });

  test('once it is off, the entry is gone and nothing is sent', async ({ page, browser }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const off = await page.request.put('/api/v1/admin/ai-connection/switch', { data: { enabled: false } });
    expect(off.ok(), await off.text()).toBeTruthy();
    const email = `${unique('writer')}@example.com`;
    await createUser(browser, email, 'member', ['use_product', 'create_space']);
    const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
    const writer = await context.newPage();
    await login(writer, email);
    const space = await newSpace(writer, 'After');
    await writer.goto(`/spaces/${space.key}`);
    await openCreateMenu(writer);
    await expect(writer.getByRole('menuitem', { name: /AI|Write with/ })).toHaveCount(0);
    const refused = await writer.request.post('/api/v1/ai/write', {
      data: { space_id: space.id, parent_id: null, request: 'Write', pages: [] },
    });
    expect(refused.status()).toBe(404);
    await context.close();
  });
});
