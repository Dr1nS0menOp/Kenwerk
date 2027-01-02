// SPDX-License-Identifier: Apache-2.0
import type { Browser, Page } from '@playwright/test';
import {
  ADMIN,
  checkAccessibility,
  createUser,
  EDITOR,
  expect,
  grant,
  idleOut,
  login,
  newSpace,
  PASSWORD,
  publishedPage,
  realFont,
  refuseSession,
  shortSession,
  test,
  totpCode,
  unique,
  VIEWER,
  openRestrictions,
} from './helpers';

test('the login page is accessible and refuses a wrong password', async ({ page }) => {
  await page.goto('/login');
  await checkAccessibility(page);
  await page.getByLabel('Email').fill(ADMIN.email);
  await page.getByLabel('Password').fill('wrong password here');
  await page.getByRole('button', { name: 'Log in', exact: true }).click();
  await expect(page.getByRole('alert')).toHaveText('Email or password is incorrect.');
});

test('anyone logged out is sent to the login page', async ({ page }) => {
  await page.goto('/admin/users');
  await expect(page).toHaveURL(/\/login(\?next=%2Fadmin%2Fusers)?$/);
});

const CHANGED = 'Someone else signed in on this browser';

async function logOut(page: Page) {
  await page.getByRole('button', { name: 'Account' }).click();
  await page.getByRole('menuitem', { name: 'Log out' }).click();
}

/** Signs in on the login screen on show, without loading the app again. */
async function signInHere(page: Page, email: string) {
  await expect(page).toHaveURL(/\/login(\?|$)/);
  await page.getByLabel('Email').fill(email);
  await page.getByLabel('Password').fill(PASSWORD);
  await page.getByRole('button', { name: 'Log in', exact: true }).click();
}

/** Signs in from a second tab, and lets the first one ask who the person is. */
async function signInFromAnotherTab(page: Page, email: string) {
  const other = await page.context().newPage();
  await login(other, email);
  await other.close();
  await page.clock.fastForward(10_000);
  await page.getByRole('button', { name: 'Account' }).click();
  await page
    .getByRole('dialog', { name: CHANGED })
    .getByRole('button', { name: /^Go on as next/ })
    .click();
}

for (const [end, next] of Object.entries({
  'logging out': async (page: Page, email: string) => {
    await logOut(page);
    await signInHere(page, email);
  },
  'the end from idleness': async (page: Page, email: string) => {
    await idleOut(page);
    await signInHere(page, email);
  },
  'a refusal of the server': async (page: Page, email: string) => {
    await refuseSession(page);
    await signInHere(page, email);
  },
  'signing in from another tab': signInFromAnotherTab,
})) {
  test(`after ${end} the next person sees nothing of the one before`, async ({ page, browser }) => {
    const email = `${unique('next')}@example.com`;
    await createUser(browser, email);
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Handed over');
    const title = unique('Quince');
    const id = await publishedPage(page, space.id, title, 'only for the first person');
    await shortSession(page);
    await page.goto(`/pages/${id}`);
    await expect(page.getByRole('heading', { name: title })).toBeVisible();
    await page.evaluate(() => sessionStorage.setItem('kenwerk.reopen', '["a box"]'));

    // From here on the server says nothing about the page or its tree, so what shows was kept.
    await page.route(`**/api/v1/pages/${id}**`, () => undefined);
    await page.route('**/api/v1/spaces/**', () => undefined);
    await next(page, email);
    await expect(page.getByRole('button', { name: 'Account' })).toBeVisible();
    await expect(page.getByText(title)).toHaveCount(0);
    await expect(page.getByText('only for the first person')).toHaveCount(0);
    expect(await page.title()).not.toContain(title);
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem('kenwerk.reopen'))).toBeNull();
  });
}

/** The administrator on a page that a second person may edit too. */
async function sharedPage(page: Page, browser: Browser, path: string) {
  const email = `${unique('next')}@example.com`;
  const next = await createUser(browser, email);
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Two tabs');
  await grant(page, space.id, { type: 'user', id: next }, [...EDITOR, 'comment.add']);
  const id = await publishedPage(page, space.id, 'Shared page', 'Start.');
  await page.goto(`/pages/${id}${path}`);
  return { email, id };
}

test('what one person writes after another signed in is stored for nobody, and found back', async ({
  page,
  browser,
}) => {
  const { email, id } = await sharedPage(page, browser, '/edit');
  await expect(page.locator('.prose.editing')).toBeVisible();
  const other = await page.context().newPage();
  await login(other, email);
  await page.bringToFront();
  await page.locator('.prose.editing').click();
  await page.keyboard.press('Control+End');
  await page.keyboard.type(' Words of the first person');
  const notice = page.getByRole('dialog', { name: CHANGED });
  await expect(notice).toBeVisible();
  await expect(notice).toContainText('was not sent and not saved');
  await expect(notice.getByRole('button', { name: /^Go on as next/ })).toBeEnabled();
  await checkAccessibility(page);
  await expect(page.getByText('Words of the first person')).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(notice).toBeVisible();
  const draft = await other.request.get(`/api/v1/pages/${id}/draft`);
  expect(await draft.text()).not.toContain('Words of the first person');

  await notice.getByRole('button', { name: 'Sign in again' }).click();
  await signInHere(page, ADMIN.email);
  await expect(page).toHaveURL(/\/edit$/);
  await page.getByRole('button', { name: 'Put it back' }).click();
  await expect(page.locator('.prose.editing')).toContainText('Words of the first person');
});

test('a comment one person typed is not posted by the next', async ({ page, browser }) => {
  const { email, id } = await sharedPage(page, browser, '');
  await expect(page.getByRole('heading', { name: 'Shared page' })).toBeVisible();
  await page.keyboard.press('m');
  await expect(page.locator('#comment-box')).toBeFocused();
  await page.keyboard.type('Words of the first person');
  const other = await page.context().newPage();
  await login(other, email);
  await page.bringToFront();
  await page.keyboard.press('Control+Enter');
  await expect(page.getByRole('dialog', { name: CHANGED })).toBeVisible();
  const comments = await other.request.get(`/api/v1/pages/${id}/comments`);
  expect(comments.ok()).toBeTruthy();
  expect(await comments.text()).not.toContain('Words of the first person');
});

for (const [what, publishes] of Object.entries({ draft: false, publish: true })) {
  test(`a ${what} that waits for a slow draft is not sent for the next person`, async ({ page, browser }) => {
    const { email, id } = await sharedPage(page, browser, '/edit');
    await expect(page.locator('.prose.editing')).toBeVisible();
    let drafts = 0;
    let published = 0;
    let answer = () => {};
    await page.route(`**/api/v1/pages/${id}/draft`, async (route) => {
      if (route.request().method() !== 'PUT') return route.fallback();
      drafts += 1;
      await new Promise<void>((resolve) => {
        answer = resolve;
      });
      await route.abort();
    });
    await page.route(`**/api/v1/pages/${id}/publish`, (route) => {
      published += 1;
      return route.abort();
    });
    await page.locator('.prose.editing').click();
    await page.keyboard.press('Control+End');
    await page.keyboard.type(' Slow words.');
    await expect.poll(() => drafts).toBe(1);
    await page.keyboard.type(' Later words.');
    if (publishes) await page.keyboard.press('Control+Enter');
    await logOut(page);
    await signInHere(page, email);
    await expect(page.getByRole('button', { name: 'Account' })).toBeVisible();
    answer();
    // What waited, or a save in its place, would go out at once now.
    await page.waitForTimeout(1_000);
    expect({ drafts, published }).toEqual({ drafts: 1, published: 0 });
    const kept = await page.evaluate(() => JSON.stringify(Object.entries(localStorage)));
    expect(kept).toContain('Later words.');
  });
}

test('a screen with unsaved text stays when asking who is signed in fails', async ({ page, browser }) => {
  await sharedPage(page, browser, '');
  await expect(page.getByRole('heading', { name: 'Shared page' })).toBeVisible();
  await page.keyboard.press('m');
  await expect(page.locator('#comment-box')).toBeFocused();
  await page.keyboard.type('Words not sent yet');
  let asked = 0;
  await page.route('**/api/v1/me', (route) => {
    asked += 1;
    return route.abort();
  });
  // The app asks again when the connection returns, once its last answer is a few seconds old.
  await expect
    .poll(
      async () => {
        await page.context().setOffline(true);
        await page.context().setOffline(false);
        return asked;
      },
      { timeout: 20_000 },
    )
    .toBeGreaterThan(0);
  // It gives up after two more attempts.
  await expect.poll(() => asked, { timeout: 20_000 }).toBeGreaterThanOrEqual(3);
  await page.waitForTimeout(1_000);
  await expect(page.locator('#comment-box')).toContainText('Words not sent yet');
});

test('the screen goes at the first answer that names someone else, also when no other comes', async ({
  page,
  browser,
}) => {
  const { email } = await sharedPage(page, browser, '');
  await expect(page.getByRole('heading', { name: 'Shared page' })).toBeVisible();
  const other = await page.context().newPage();
  await login(other, email);
  await other.close();
  let asked = 0;
  await page.route('**/api/v1/me', (route) => {
    asked += 1;
    return asked === 1 ? route.continue() : route.abort();
  });
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect(page.getByRole('dialog', { name: CHANGED })).toBeVisible({ timeout: 5_000 });
  await expect(page.getByRole('heading', { name: 'Shared page' })).toHaveCount(0);
  await expect.poll(() => asked).toBeGreaterThan(1);
});

for (const [way, comeBack] of Object.entries({
  'is shown again': () => document.dispatchEvent(new Event('visibilitychange')),
  'comes back after Back': () =>
    window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })),
})) {
  test(`a tab that ${way} asks at once who is signed in`, async ({ page, browser }) => {
    const { email } = await sharedPage(page, browser, '');
    await expect(page.getByRole('heading', { name: 'Shared page' })).toBeVisible();
    const other = await page.context().newPage();
    await login(other, email);
    await other.close();
    await page.evaluate(comeBack);
    // Well before the next pulse, which would notice it too.
    await expect(page.getByRole('dialog', { name: CHANGED })).toBeVisible({ timeout: 5_000 });
    await expect(page.getByRole('heading', { name: 'Shared page' })).toHaveCount(0);
  });
}

test('signing in again as the same person in a second tab changes nothing in the first', async ({
  page,
  browser,
}) => {
  const { id } = await sharedPage(page, browser, '/edit');
  await expect(page.locator('.prose.editing')).toBeVisible();
  const other = await page.context().newPage();
  await login(other, ADMIN.email, ADMIN.password);
  await page.bringToFront();
  await page.locator('.prose.editing').click();
  await page.keyboard.press('Control+End');
  await page.keyboard.type(' Still mine.');
  await expect
    .poll(async () => (await page.request.get(`/api/v1/pages/${id}/draft`)).text())
    .toContain('Still mine.');
  await expect(page.locator('.prose.editing')).toContainText('Still mine.');
  await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('a guest cannot find a restricted page by any route', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const email = `${unique('guest')}@example.com`;
  const guestId = await createUser(browser, email, 'guest');
  const space = await newSpace(page, 'Restricted space');
  await grant(page, space.id, { type: 'user', id: guestId }, VIEWER);
  const word = unique('kumquat');
  const open = await publishedPage(page, space.id, 'Open page', `open ${word}`);
  const secret = await publishedPage(page, space.id, 'Secret page', `secret ${word}`);
  const below = await publishedPage(page, space.id, 'Below secret', `below ${word}`, secret);

  // Set the restriction through the screen, as a space admin would.
  await page.goto(`/pages/${secret}`);
  // The lock is on Share; the restrictions in detail are in its More (PAG-141, COL-108).
  await openRestrictions(page);
  const dialog = page.getByRole('dialog', { name: 'Page restrictions' });
  await dialog.getByRole('radio', { name: /Private/ }).check();
  await expect(dialog.getByRole('listitem').filter({ hasText: 'admin' }).first()).toBeVisible();
  await expect(dialog).toHaveCount(1);
  await checkAccessibility(page);
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('button', { name: /^Share\. .*this page is restricted/ })).toBeVisible();

  const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
  const guest = await context.newPage();
  await login(guest, email);
  await guest.goto(`/pages/${open}`);
  await expect(guest.getByRole('heading', { name: 'Open page', level: 1 })).toBeVisible();
  const tree = guest.getByRole('navigation', { name: 'Pages' });
  await expect(tree.getByRole('link', { name: 'Open page' })).toBeVisible();
  await expect(tree.getByRole('link', { name: 'Secret page' })).toHaveCount(0);

  for (const id of [secret, below]) {
    await guest.goto(`/pages/${id}`);
    // A new space says there is no access, and nothing more of the page (spec 094).
    await expect(guest.getByRole('heading', { name: "You don't have access to this page" })).toBeVisible();
    await expect(guest.getByText('Secret page')).toHaveCount(0);
  }

  await guest.goto(`/search?q=${word}`);
  await expect(guest.getByRole('link', { name: 'Open page' })).toBeVisible();
  await expect(guest.getByRole('link', { name: 'Secret page' })).toHaveCount(0);
  await expect(guest.getByRole('link', { name: 'Below secret' })).toHaveCount(0);

  // A guest has no view of the people in this installation.
  const directory = await guest.request.get('/api/v1/directory?q=admin');
  expect(directory.status()).toBe(403);
  await context.close();

  // "Why can't they?" gives the reason, in the restrictions in detail that Share holds.
  await openRestrictions(page);
  await page
    .getByRole('dialog')
    .getByPlaceholder('Check a person')
    .fill(email.split('@')[0] ?? '');
  await page
    .getByRole('dialog')
    .getByRole('option', { name: new RegExp(email) })
    .click();
  await expect(page.getByRole('dialog').getByRole('status')).toHaveText('Denied');
  await expect(page.getByRole('dialog').getByRole('cell', { name: 'Failed' })).toBeVisible();
});

test('a viewer sees no edit controls, and an editor does', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const viewerEmail = `${unique('viewer')}@example.com`;
  const editorEmail = `${unique('editor')}@example.com`;
  const viewerId = await createUser(browser, viewerEmail);
  const editorId = await createUser(browser, editorEmail);
  const space = await newSpace(page, 'Roles space');
  await grant(page, space.id, { type: 'user', id: viewerId }, VIEWER);
  await grant(page, space.id, { type: 'user', id: editorId }, EDITOR);
  const id = await publishedPage(page, space.id, 'Roles', 'x');

  const v = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
  await login(v, viewerEmail);
  await v.goto(`/pages/${id}`);
  await expect(v.getByRole('heading', { name: 'Roles', level: 1 })).toBeVisible();
  await expect(v.getByRole('link', { name: 'Edit', exact: true })).toHaveCount(0);
  await expect(v.getByRole('button', { name: 'Create in this space' })).toHaveCount(0);
  await v.getByRole('button', { name: 'More for this space' }).click();
  await expect(v.getByRole('menuitem', { name: 'Space settings' })).toHaveCount(0);

  const e = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
  await login(e, editorEmail);
  await e.goto(`/pages/${id}`);
  await expect(e.getByRole('link', { name: 'Edit', exact: true })).toBeVisible();
  await e.getByRole('button', { name: 'Create in this space' }).click();
  await expect(e.getByRole('menuitem', { name: 'Page', exact: true })).toBeVisible();
});

test('space settings: details, roles, archive', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Settings space');
  await page.goto(`/spaces/${space.key}/access`);
  await checkAccessibility(page);
  await page.getByRole('button', { name: /Team space/ }).click();
  await expect(page.getByRole('table')).toContainText('All members');
  await page.goto(`/spaces/${space.key}/settings?section=danger`);
  await checkAccessibility(page);
  await page.getByRole('button', { name: 'Archive the space' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Archive the space' }).click();
  await expect(page.getByText('This space is archived and read-only.')).toBeVisible();
  await page.goto(`/pages/${space.home_page_id}`);
  await expect(page.getByRole('link', { name: 'Edit', exact: true })).toHaveCount(0);
  await page.goto(`/spaces/${space.key}/settings?section=danger`);
  await page.getByRole('button', { name: 'Restore the space' }).click();
  await expect(page.getByText('This space is archived and read-only.')).toHaveCount(0);
});

test('an authenticator app protects the login', async ({ page, browser }) => {
  const email = `${unique('totp')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  await page.goto('/me/security');
  await checkAccessibility(page);

  const section = page.getByRole('heading', { name: 'Two-step verification' }).locator('..');
  await section.getByLabel('Current password').fill('correct horse battery staple');
  await section.getByRole('button', { name: 'Set up' }).click();
  const secret = (await page.getByTestId('totp-secret').textContent()) ?? '';
  await expect(section.getByRole('img')).toBeVisible();
  await section.getByLabel('Code').fill(totpCode(secret));
  await section.getByRole('button', { name: 'Confirm' }).click();
  await expect(page.getByRole('dialog', { name: 'Save your recovery codes' }).locator('code')).toHaveCount(
    10,
  );

  const fresh = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
  await fresh.goto('/login');
  await fresh.getByLabel('Email').fill(email);
  await fresh.getByLabel('Password').fill('correct horse battery staple');
  await fresh.getByRole('button', { name: 'Log in', exact: true }).click();
  const code = fresh.getByLabel(/authenticator app/);
  await code.fill('000000');
  await fresh.getByRole('button', { name: 'Continue' }).click();
  await expect(fresh.getByRole('alert')).toHaveText('That code is not correct.');
  await code.fill(totpCode(secret, Date.now() + 30_000));
  await fresh.getByRole('button', { name: 'Continue' }).click();
  await expect(fresh.getByRole('heading', { name: 'Activity' })).toBeVisible();
});

test('a passkey logs in without a password', async ({ page, browser }) => {
  const email = `${unique('passkey')}@example.com`;
  await createUser(browser, email);
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('WebAuthn.enable');
  await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  });

  await login(page, email);
  await page.goto('/me/security');
  await page.getByLabel('Name for this passkey').fill('Test key');
  await page.getByRole('button', { name: 'Add a passkey' }).click();
  await expect(page.getByRole('listitem').filter({ hasText: 'Test key' })).toBeVisible();

  await page.getByRole('button', { name: 'Account' }).click();
  await page.getByRole('menuitem', { name: 'Log out' }).click();
  await expect(page).toHaveURL(/\/login(\?next=%2Fadmin%2Fusers)?$/);
  await page.getByRole('button', { name: 'Log in with a passkey' }).click();
  await expect(page.getByRole('heading', { name: 'Activity' })).toBeVisible();
  const me = await page.request.get('/api/v1/me');
  expect(await me.text()).toContain(email);

  // With a passkey as the only second factor, the password alone no longer logs in: the
  // login asks for the passkey after it (spec 069).
  await page.getByRole('button', { name: 'Account' }).click();
  await page.getByRole('menuitem', { name: 'Log out' }).click();
  await page.getByLabel('Email').fill(email);
  await page.getByLabel('Password').fill(PASSWORD);
  await page.getByRole('button', { name: 'Log in', exact: true }).click();
  await expect(page.getByText('This account also asks for its passkey.')).toBeVisible();
  await expect(page.getByLabel(/authenticator app/)).toHaveCount(0);
  await checkAccessibility(page);
  expect((await page.request.get('/api/v1/me')).status()).toBe(401);
  await page.getByRole('button', { name: 'Confirm with your passkey' }).click();
  await expect(page.getByRole('heading', { name: 'Activity' })).toBeVisible();
});

test('every tab of the admin console works and is accessible', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  for (const [tab, marker] of [
    ['users', 'New user'],
    ['groups', 'New group'],
    ['spaces', 'Key'],
    ['audit', 'Verify the chain'],
    ['settings', 'Keep deleted items for'],
    ['scim', 'SCIM base URL'],
    ['system', 'Nodes'],
  ] as const) {
    await page.goto(`/admin/${tab}`);
    await expect(page.getByText(marker).first()).toBeVisible();
    await checkAccessibility(page);
  }

  await page.goto('/admin/audit');
  await page.getByRole('button', { name: 'Verify the chain' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'The audit chain is intact' })).toBeVisible();

  await page.goto('/admin/scim');
  await page.getByLabel('Token name').fill(unique('token'));
  await page.getByRole('button', { name: 'New token' }).click();
  await expect(page.getByRole('dialog').locator('code')).toContainText('kenwerk_scim_');

  await page.goto('/admin/system');
  await expect(page.getByRole('row', { name: /Ready/ })).toContainText('ready');
});

test('an administrator reaches the admin console from the settings button', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.getByRole('banner').getByRole('link', { name: 'Administration' }).click();
  await expect(page.getByRole('heading', { name: 'Summary', level: 1 })).toBeVisible();
});

test('an imported font is used everywhere, also before logging in, and can be removed', async ({
  page,
  browser,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/look');
  await expect(page.getByText('This installation uses the system font.')).toBeVisible();

  await page.getByLabel('Import a font').setInputFiles({
    name: 'Refuse me.woff2',
    mimeType: 'font/woff2',
    buffer: Buffer.from('this is not a font'),
  });
  await expect(page.getByRole('alert')).toContainText('WOFF2 or WOFF');

  await page.getByLabel('Import a font').setInputFiles({
    name: 'House Serif.woff',
    mimeType: 'font/woff',
    buffer: realFont(),
  });
  await expect(page.getByText('Imported font: House Serif.woff')).toBeVisible();
  const usesImportedFont = (p: Page) =>
    expect
      .poll(() => p.evaluate(() => getComputedStyle(document.body).fontFamily))
      .toContain('Kenwerk Imported');
  await usesImportedFont(page);
  expect(await page.evaluate(() => document.fonts.check('16px "Kenwerk Imported"'))).toBe(true);

  const anonymous = await (await browser.newContext({ baseURL: 'http://localhost:8080' })).newPage();
  await anonymous.goto('/login');
  await usesImportedFont(anonymous);
  await anonymous.context().close();

  await page.getByRole('button', { name: 'Use the system font' }).click();
  await expect(page.getByText('This installation uses the system font.')).toBeVisible();
  await expect
    .poll(() => page.evaluate(() => getComputedStyle(document.body).fontFamily))
    .not.toContain('Kenwerk Imported');
});

test('a normal user has no way into the admin console', async ({ page, browser }) => {
  const email = `${unique('plain')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  await page.getByRole('button', { name: 'Account' }).click();
  await expect(page.getByRole('menuitem', { name: 'Your account' })).toBeVisible();
  await expect(page.getByRole('menuitem', { name: 'Administration' })).toHaveCount(0);
  await expect(page.getByRole('banner').getByRole('link', { name: 'Administration' })).toHaveCount(0);
  await page.goto('/admin/users');
  await expect(page.getByRole('alert')).toBeVisible();
  const res = await page.request.get('/api/v1/admin/users');
  expect(res.status()).toBe(403);
  // The sections added in spec 081 are not found either, and the routes behind them refuse.
  const added: [string, string][] = [
    ['announcements', '/api/v1/admin/settings/look'],
    ['service-accounts', '/api/v1/admin/users?type=service'],
    ['login', '/api/v1/admin/settings/access'],
    ['instance-permissions', '/api/v1/admin/global-permissions'],
    ['space-defaults', '/api/v1/admin/organising'],
    ['import-space', '/api/v1/admin/bundles/key'],
    ['spaces-trash', '/api/v1/admin/trash/spaces'],
  ];
  for (const [section, route] of added) {
    await page.goto(`/admin/${section}`);
    await expect(page.getByRole('alert')).toBeVisible();
    await expect(page.getByRole('navigation', { name: 'Administration' })).toHaveCount(0);
    expect((await page.request.get(route)).status(), route).toBe(403);
  }
});

test.describe('the policy itself', () => {
  test.use({ expectViolations: true });

  test('the security headers reach the browser', async ({ page }) => {
    const res = await page.goto('/login');
    const policy = res?.headers()['content-security-policy'] ?? '';
    expect(policy).toContain("script-src 'self'");
    expect(policy).toContain("require-trusted-types-for 'script'");
    // The policy is really enforced: an inline script cannot run.
    const ran = await page
      .evaluate(() => {
        const s = document.createElement('script');
        s.textContent = 'window.__ran = true';
        document.body.appendChild(s);
        return (window as unknown as { __ran?: boolean }).__ran === true;
      })
      .catch(() => false);
    expect(ran).toBe(false);
  });
});

test('the audit log does not ask who a part of the system is', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const event = (id: string, actor: string) => ({
    id,
    seq: 1,
    sealed: true,
    occurred_at: new Date().toISOString(),
    actor_type: 'system',
    actor_id: actor,
    action: 'audit.checkpoint_signed',
    result: 'success',
  });
  await page.route('**/api/v1/admin/audit-events?*', (route) =>
    route.fulfill({ json: { events: [event('one', 'worker'), event('two', 'alerts')] } }),
  );
  const asked: string[] = [];
  page.on('request', (request) => {
    if (request.url().includes('/api/v1/people/')) asked.push(new URL(request.url()).pathname);
  });
  await page.goto('/admin/audit');
  await expect(page.getByRole('cell', { name: 'worker', exact: true })).toBeVisible();
  await expect(page.getByRole('cell', { name: 'alerts', exact: true })).toBeVisible();
  expect(asked).not.toContain('/api/v1/people/worker');
  expect(asked).not.toContain('/api/v1/people/alerts');
});
