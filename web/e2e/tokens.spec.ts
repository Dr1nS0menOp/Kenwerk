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
  await expect(dialog.getByText('Read Administration')).toHaveCount(0);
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
  await expect(page.getByRole('dialog').getByLabel('Read Administration')).toBeVisible();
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

/** What a request with a token gets, from a context without a session. */
async function withToken(browser: Browser, secret: string) {
  const anonymous = await browser.newContext({
    baseURL: BASE_URL,
    extraHTTPHeaders: { Authorization: `Bearer ${secret}` },
  });
  return anonymous.request;
}

test('a granular token comments and reads, and an edit is refused with the scope it lacks', async ({
  page,
  browser,
}) => {
  await signedIn(page, browser, ['use_product', 'create_space']);
  const space = await page.request.post('/api/v1/spaces', {
    data: { key: unique('TK').replace(/\W/g, '').slice(-8).toUpperCase(), name: unique('Scopes') },
  });
  expect(space.status(), await space.text()).toBe(201);
  const { home_page_id: home } = (await space.json()) as { home_page_id: string };

  await page.goto('/me/tokens');
  await page.getByRole('button', { name: 'Create token' }).click();
  const dialog = page.getByRole('dialog', { name: 'Create token' });
  await dialog.getByLabel('Name').fill('comment bot');
  await dialog.getByRole('radio', { name: /^Granular/ }).check();
  // Classic read is carried over; taking every box off leaves nothing to create.
  // One at a time: a list of the checked boxes would shift under the loop.
  const ticked = dialog.getByRole('checkbox', { checked: true });
  while ((await ticked.count()) > 0) await ticked.first().uncheck();
  await expect(dialog.getByRole('button', { name: 'Create token' })).toBeDisabled();
  await dialog.getByRole('checkbox', { name: 'Comments: write' }).check();
  await expect(dialog.getByRole('checkbox', { name: 'Comments: read' })).toBeChecked();
  await dialog.getByRole('checkbox', { name: 'Pages: read' }).check();
  // The whole matrix in view: a box half under the dialog's foot counts as too small a target,
  // though scrolling brings it out.
  await page.setViewportSize({ width: 1280, height: 3200 });
  await checkAccessibility(page);
  await dialog.getByRole('button', { name: 'Create token' }).click();
  const secret = (await dialog.getByTestId('token-secret').textContent()) ?? '';
  await dialog.getByRole('button', { name: 'Close' }).click();
  const row = table(page).getByRole('row', { name: /comment bot/ });
  await expect(row).toContainText('Read and write');
  await expect(row.getByText('Granular', { exact: true })).toBeVisible();

  const api = await withToken(browser, secret);
  expect((await api.get(`/api/v1/pages/${home}`)).status()).toBe(200);
  const comment = await api.post(`/api/v1/pages/${home}/comments`, {
    data: {
      body: { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hi' }] }] },
    },
  });
  expect(comment.status(), await comment.text()).toBe(201);
  const edit = await api.put(`/api/v1/pages/${home}/draft`, { data: {} });
  expect(edit.status()).toBe(403);
  expect(await edit.text()).toContain('page:write');
});

test('switching style carries the choice and says what does not fit', async ({ page, browser }) => {
  await signedIn(page, browser);
  await page.goto('/me/tokens');
  await page.getByRole('button', { name: 'Create token' }).click();
  const dialog = page.getByRole('dialog', { name: 'Create token' });
  await dialog.getByRole('radio', { name: /^Granular/ }).check();
  await expect(dialog.getByRole('checkbox', { name: 'Pages: read' })).toBeChecked();
  await dialog.getByRole('checkbox', { name: 'Pages: write' }).check();
  await dialog.getByRole('radio', { name: /^Classic/ }).check();
  await expect(dialog.getByText('Some granular choices do not fit a classic scope')).toBeVisible();
  await expect(
    dialog.getByLabel('Write and edit pages, comments, files and everything people write'),
  ).not.toBeChecked();
  await dialog.getByRole('radio', { name: /^Granular/ }).check();
  await dialog.getByRole('button', { name: 'Tick every read' }).click();
  await expect(dialog.getByRole('checkbox', { name: 'Trash: read' })).toBeChecked();
});

test('chosen spaces take Administration out of both styles, and say why', async ({ page, browser }) => {
  await signedIn(page, browser, ['use_product', 'administrator']);
  await page.goto('/me/tokens');
  await page.getByRole('button', { name: 'Create token' }).click();
  const dialog = page.getByRole('dialog', { name: 'Create token' });
  await dialog.getByLabel('Read Administration').check();
  await dialog.getByLabel('Only chosen spaces').check();
  await expect(dialog.getByLabel('Read Administration')).not.toBeChecked();
  await expect(dialog.getByLabel('Read Administration')).toBeDisabled();
  await expect(dialog.getByText('cannot reach Administration')).toBeVisible();
  await dialog.getByRole('radio', { name: /^Granular/ }).check();
  await expect(dialog.getByRole('checkbox', { name: 'Users: read' })).toBeDisabled();
});

test('an administrator makes a granular token for a service account and filters on the style', async ({
  page,
  browser,
}) => {
  await signedIn(page, browser, ['use_product', 'administrator']);
  const name = unique('robot');
  const made = await page.request.post('/api/v1/admin/service-accounts', { data: { name } });
  expect(made.status(), await made.text()).toBe(201);
  await page.goto('/admin/service-accounts');
  await page
    .getByRole('row', { name: new RegExp(name) })
    .getByRole('button', { name: 'New token' })
    .click();
  const dialog = page.getByRole('dialog', { name: 'Create token' });
  await dialog.getByLabel('Name').fill(name);
  await dialog.getByRole('radio', { name: /^Granular/ }).check();
  await dialog.getByRole('button', { name: 'Create token' }).click();
  await expect(dialog.getByTestId('token-secret')).toContainText('kenwerk_');
  await dialog.getByRole('button', { name: 'Close' }).click();

  await page.goto(`/admin/tokens?q=${name}`);
  const row = page.getByRole('row', { name: new RegExp(name) });
  await expect(row.getByText('Granular', { exact: true })).toBeVisible();
  await page.goto(`/admin/tokens?q=${name}&style=classic`);
  await expect(page.getByText('No token matches.')).toBeVisible();
  await page.goto(`/admin/tokens?q=${name}&style=granular`);
  await expect(row).toBeVisible();
});

/** Adds an app as the signed-in administrator and gives its client id. */
async function addedApp(page: Page, name: string, redirects: string[]) {
  const confirmed = await page.request.post('/api/v1/auth/reauth', { data: { password: PASSWORD } });
  expect(confirmed.ok(), await confirmed.text()).toBeTruthy();
  const added = await page.request.post('/api/v1/admin/assistants/clients', {
    data: { name, redirect_uris: redirects },
  });
  expect(added.status(), await added.text()).toBe(201);
  return ((await added.json()) as { client_id: string }).client_id;
}

/** The address of the consent screen for a request of an app. */
function consentAddress(clientId: string, redirect: string, scope: string) {
  const query = new URLSearchParams({
    response_type: 'code',
    client_id: clientId,
    redirect_uri: redirect,
    code_challenge: 'E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM',
    code_challenge_method: 'S256',
    state: 'state-of-the-browser-test',
    scope,
  });
  return `/oauth/authorize?${query.toString()}`;
}

test('the consent screen warns of this computer for the request it shows, whatever else the app lists', async ({
  page,
  browser,
}) => {
  await signedIn(page, browser, ['use_product', 'administrator']);
  const local = 'http://127.0.0.1:33418/callback';
  const online = 'https://desk.example/callback';
  const onlyLocal = await addedApp(page, 'Desk assistant', [local]);
  const both = await addedApp(page, 'Editor assistant', [local, online]);
  const warning = page.getByText(
    'This request sends you back to an address on your own computer. Any program on this computer can claim that address, so connect only if you started this yourself.',
    { exact: true },
  );
  for (const clientId of [onlyLocal, both]) {
    await page.goto(consentAddress(clientId, local, 'content:read'));
    await expect(page.getByText('Back to this computer', { exact: true })).toBeVisible();
    await expect(warning).toBeVisible();
  }
  await page.goto(consentAddress(both, online, 'content:read'));
  await expect(page.getByText('desk.example', { exact: true })).toBeVisible();
  await expect(warning).toHaveCount(0);
});

test('an app that asks for everything starts with reading, and gets what the person switches on', async ({
  page,
  browser,
}) => {
  await signedIn(page, browser, ['use_product', 'administrator']);
  const redirect = 'http://127.0.0.1:33418/callback';
  const clientId = await addedApp(page, 'Desk assistant', [redirect]);
  const discovery = await page.request.get('/.well-known/oauth-authorization-server');
  const { scopes_supported } = (await discovery.json()) as { scopes_supported: string[] };
  await page.goto(consentAddress(clientId, redirect, scopes_supported.join(' ')));

  const may = page.getByRole('group', { name: 'What the app may do' });
  const readOnly = page.getByRole('switch', { name: 'Read only' });
  await expect(readOnly).toBeChecked();
  await expect(may.getByRole('switch')).toHaveCount(3);
  await readOnly.click();
  // One style: the nine classic scopes outside Administration, and no part of them.
  await expect(may.getByRole('switch')).toHaveCount(9);
  await expect(may.getByRole('switch', { checked: true })).toHaveCount(3);
  await may.getByRole('switch', { name: /^Write and edit pages/ }).click();
  await may.getByRole('switch', { name: 'Read the directory and people' }).click();

  // Connect leaves for the app's own address, where no app listens in the test.
  await page.route(`${redirect}**`, (route) => route.fulfill({ body: 'The app got its code.' }));
  await page.getByRole('button', { name: 'Connect' }).click();
  await expect(page.getByText('The app got its code.')).toBeVisible();
  const apps = await page.request.get('/api/v1/me/connected-apps');
  const { grants } = (await apps.json()) as { grants: { scopes: string[] }[] };
  expect(grants.map((grant) => grant.scopes)).toEqual([['content:read', 'content:write', 'account:read']]);
});

test('the consent screen narrows what an app asks in granular scopes', async ({ page, browser }) => {
  await signedIn(page, browser);
  let sent: { scopes: string[] } | undefined;
  const asked = ['page:read', 'page:write', 'comment:write'];
  await page.route('**/api/v1/oauth/consent?*', (route) =>
    route.fulfill({
      json: {
        consent: {
          client: {
            id: 'desk',
            name: 'Desk assistant',
            kind: 'registered',
            host: '',
            redirect_host: '127.0.0.1:33418',
            local_only: false,
            trusted_admin: false,
          },
          requested: asked,
          offered: asked,
          read_only: false,
          days: [7, 30, 90],
          default_days: 30,
          ticket: 'a-ticket',
        },
      },
    }),
  );
  await page.route('**/api/v1/oauth/consent', async (route) => {
    sent = route.request().postDataJSON() as { scopes: string[] };
    await route.fulfill({
      status: 400,
      json: { error: { code: 'invalid', message: 'The app may not be given page:write.' } },
    });
  });
  await page.goto('/oauth/authorize?client_id=desk');
  const pages = page.getByRole('group', { name: 'Pages' });
  await expect(pages.getByRole('switch')).toHaveCount(2);
  await page.getByRole('switch', { name: 'Write comments' }).click();
  await page.getByRole('button', { name: 'Connect' }).click();
  await expect(page.getByText('The app may not be given page:write.')).toBeVisible();
  expect(sent?.scopes).toEqual(['page:read', 'page:write']);
  await page.getByRole('switch', { name: 'Read only' }).click();
  await expect(pages.getByRole('switch')).toHaveCount(1);
  await page.getByRole('button', { name: 'Connect' }).click();
  await expect.poll(() => sent?.scopes).toEqual(['page:read']);
});
