// SPDX-License-Identifier: Apache-2.0
// Tokens for the person and for the administrator (spec 102): the table and the Create dialog of
// Your account, Revoke all tokens with a fresh login, the limit, and Administration, Tokens with
// its filters and revoking someone's token with a reason and a second factor.
import type { Browser, Page } from '@playwright/test';
import { checkAccessibility, createUser, expect, login, PASSWORD, test, totpCode, unique } from './helpers';

const BASE_URL = process.env.BASE_URL ?? 'http://localhost:8080';
const LIMIT = 25;
const DAY_MS = 86_400_000;

async function signedIn(page: Page, browser: Browser, perms?: string[]) {
  const email = `${unique('tokens')}@example.com`;
  await createUser(browser, email, 'member', perms);
  await login(page, email);
  return email;
}

/** Makes a token through the API of the signed-in page and gives its id and secret. */
async function makeToken(page: Page, name: string) {
  const made = await page.request.post('/api/v1/me/tokens', {
    // The word read holds account:read too, so the token can ask for its own person.
    data: { name, scopes: ['read'], expires_at: new Date(Date.now() + 30 * DAY_MS).toISOString() },
  });
  expect(made.status(), await made.text()).toBe(201);
  const body = (await made.json()) as { token: { id: string }; secret: string };
  return { id: body.token.id, secret: body.secret };
}

/** The status a request with a token gets, from a context without a session. */
async function statusWith(browser: Browser, secret: string) {
  const anonymous = await browser.newContext({ baseURL: BASE_URL });
  const res = await anonymous.request.get('/api/v1/me', { headers: { Authorization: `Bearer ${secret}` } });
  await anonymous.close();
  return res.status();
}

/** Recovery codes for the signed-in page's person, after setting up an authenticator app. */
async function recoveryCodes(page: Page) {
  const setup = await page.request.post('/api/v1/me/totp/begin', { data: { password: PASSWORD } });
  const { secret } = (await setup.json()) as { secret: string };
  const confirm = await page.request.post('/api/v1/me/totp/confirm', { data: { code: totpCode(secret) } });
  expect(confirm.ok(), await confirm.text()).toBeTruthy();
  return ((await confirm.json()) as { recovery_codes: string[] }).recovery_codes;
}

const table = (page: Page) => page.getByRole('table', { name: 'Your tokens' });

test('the table lists tokens newest first, and the Create dialog shows the secret once', async ({
  page,
  browser,
}) => {
  await signedIn(page, browser);
  await page.goto('/me/tokens');
  await expect(table(page).getByText('You have no tokens.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Revoke all tokens' })).toHaveCount(0);
  await expect(table(page).getByRole('columnheader')).toHaveText([
    'Name',
    'Scope',
    'Created',
    'Expires',
    'Last used',
    'Actions',
  ]);
  await checkAccessibility(page);

  await page.getByRole('button', { name: 'Create token' }).click();
  const dialog = page.getByRole('dialog', { name: 'Create token' });
  await expect(dialog.getByText('Administration, read only')).toHaveCount(0);
  await checkAccessibility(page);
  await dialog.getByLabel('Name').fill('first script');
  await dialog.getByRole('button', { name: 'Create token' }).click();
  await expect(dialog.getByTestId('token-secret')).toContainText('kenwerk_');
  const secret = (await dialog.getByTestId('token-secret').textContent()) ?? '';
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('button', { name: 'Create token' })).toBeFocused();

  const long = `a token with a very long name that keeps going ${'and going '.repeat(3)}`.trim();
  await makeToken(page, long);
  await page.reload();
  const rows = table(page).getByRole('row');
  await expect(rows.nth(1)).toContainText(long);
  await expect(rows.nth(2)).toContainText('first script');
  await expect(rows.nth(2)).toContainText('Read');
  await expect(rows.nth(2)).toContainText('Never');
  await expect(page.getByText('You hold 2 tokens that still work, of at most 25.')).toBeVisible();
  expect(await page.content()).not.toContain(secret);
});

test('an administrator is offered the scope of Administration, a member is not', async ({
  page,
  browser,
}) => {
  await signedIn(page, browser, ['use_product', 'administrator']);
  await page.goto('/me/tokens');
  await page.getByRole('button', { name: 'Create token' }).click();
  await expect(page.getByRole('dialog').getByLabel('Administration, read only')).toBeVisible();
});

test('Revoke all tokens names the count, asks for a fresh login, and every token stops', async ({
  page,
  browser,
}) => {
  await signedIn(page, browser);
  const first = await makeToken(page, 'one');
  const second = await makeToken(page, 'two');
  // A fresh login is a fresh proof, so the server's answer for an older one stands in for it.
  let asked = false;
  await page.route('**/api/v1/me/tokens/revoke-all', async (route) => {
    if (asked) return route.fallback();
    asked = true;
    return route.fulfill({
      status: 403,
      json: { error: { code: 'reauth_required', message: 'Confirm who you are to do this.' } },
    });
  });
  await page.goto('/me/tokens');
  await page.getByRole('button', { name: 'Revoke all tokens' }).click();
  const confirm = page.getByRole('dialog', { name: 'Revoke all tokens' });
  await expect(confirm).toContainText('2 tokens will stop working at once');
  await checkAccessibility(page);
  await confirm.getByRole('button', { name: 'Revoke all tokens' }).click();
  const reauth = page.getByRole('dialog', { name: 'Confirm it is you' });
  await reauth.getByLabel('Password').fill(PASSWORD);
  await reauth.getByRole('button', { name: 'Confirm' }).click();
  await expect(table(page).getByText('You have no tokens.')).toBeVisible();
  await expect(page.getByText('2 tokens revoked.')).toBeVisible();
  expect(await statusWith(browser, first.secret)).toBe(401);
  expect(await statusWith(browser, second.secret)).toBe(401);
});

test('at the limit Create token is inactive and says why', async ({ page, browser }) => {
  await signedIn(page, browser);
  for (let i = 0; i < LIMIT; i++) await makeToken(page, `t${i}`);
  await page.goto('/me/tokens');
  await expect(page.getByRole('button', { name: 'Create token' })).toBeDisabled();
  await expect(page.getByText('You hold 25 tokens that still work, the most there can be.')).toBeVisible();
});

test('Administration, Tokens lists every token, filters in the address, and revokes with a second factor', async ({
  page,
  browser,
}) => {
  const owner = await browser.newPage({ baseURL: BASE_URL });
  const ownerEmail = await signedIn(owner, browser);
  const name = unique('laptop');
  const token = await makeToken(owner, name);

  await signedIn(page, browser, ['use_product', 'administrator']);
  const codes = await recoveryCodes(page);
  await page.goto('/admin/tokens');
  await expect(page.getByRole('heading', { name: 'Tokens', level: 1 })).toBeVisible();
  await page.getByRole('searchbox', { name: 'Search by token, name or e-mail' }).fill(name);
  await expect(page).toHaveURL(new RegExp(`q=${name}`));
  const row = page.getByRole('row', { name: new RegExp(name) });
  await expect(row).toContainText(ownerEmail);
  await expect(page.getByText('1 token', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'State' }).click();
  await page.getByRole('menuitemradio', { name: 'Still works' }).click();
  await expect(page).toHaveURL(/state=live/);
  await expect(row).toBeVisible();
  await checkAccessibility(page);

  await row.getByRole('button', { name: 'Revoke' }).click();
  const dialog = page.getByRole('dialog', { name: 'Revoke token' });
  await expect(dialog).toContainText('gets a mail');
  await checkAccessibility(page);
  await dialog.getByLabel('Reason').fill('Left the project');
  await dialog.getByRole('button', { name: 'Revoke token' }).click();
  await expect(dialog.getByText('Confirm with a code from your authenticator app')).toBeVisible();
  expect(await statusWith(browser, token.secret)).toBe(200);
  await dialog.getByLabel('Code from your authenticator app, or a recovery code').fill(codes[0] ?? '');
  await dialog.getByRole('button', { name: 'Revoke token' }).click();
  await expect(dialog).toHaveCount(0);
  expect(await statusWith(browser, token.secret)).toBe(401);

  await page.getByRole('button', { name: 'State: Still works' }).click();
  await page.getByRole('menuitemradio', { name: 'Ended' }).click();
  await expect(page.getByRole('row', { name: new RegExp(name) })).toContainText('Ended');
  await owner.close();
});

test('a member who opens Administration, Tokens sees no list', async ({ page, browser }) => {
  await signedIn(page, browser);
  await page.goto('/admin/tokens');
  await expect(page.getByRole('table')).toHaveCount(0);
  const res = await page.request.get('/api/v1/admin/tokens');
  expect(res.status()).toBe(403);
});
