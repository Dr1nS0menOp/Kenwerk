// SPDX-License-Identifier: Apache-2.0
// Wave F in the browser: people, accounts, access and the console (spec 013).
import type { Browser, Page } from '@playwright/test';
import {
  ADMIN,
  checkAccessibility,
  confirmingAdministrator,
  createUser,
  expect,
  grant,
  login,
  newSpace,
  PASSWORD,
  publishedPage,
  test,
  totpCode,
  unique,
  VIEWER,
} from './helpers';

const BASE = { baseURL: 'http://localhost:8080' };
const MANAGER = [
  'space.view',
  'space.export',
  'page.create',
  'page.edit',
  'page.archive',
  'page.delete_own',
  'page.delete_any',
  'comment.add',
  'comment.delete_own',
  'comment.delete_any',
  'attachment.add',
  'attachment.delete_own',
  'attachment.delete_any',
  'restriction.manage',
  'space.manage_access',
];

/** A second browser, logged in as someone else. */
async function browserAs(browser: Browser, email: string, password = PASSWORD): Promise<Page> {
  const page = await (await browser.newContext(BASE)).newPage();
  await login(page, email, password);
  return page;
}

/**
 * A setting of the whole instance, put back afterwards. Tests here run one at a time. Putting a
 * stricter rule back is a confirmed change (spec 076), so a system administrator with a second
 * factor does it.
 */
async function withSection<T extends object>(
  page: Page,
  browser: Browser,
  section: string,
  change: Partial<T>,
  run: () => Promise<void>,
) {
  const path = `/api/v1/admin/settings/${section}`;
  const keeper = await confirmingAdministrator(browser);
  const before = (await (await page.request.get(path)).json()) as T;
  const set = await page.request.put(path, { data: { ...before, ...change } });
  expect(set.ok(), await set.text()).toBeTruthy();
  try {
    await run();
  } finally {
    const back = await keeper.api.put(`${path}/confirmed`, {
      data: { settings: before, code: keeper.codes[0], reason: '' },
    });
    expect(back.ok(), await back.text()).toBeTruthy();
    await keeper.close();
  }
}

test('a guest only finds the people they share a space with', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const guestMail = `${unique('guest')}@example.com`;
  const sharedMail = `${unique('shared')}@example.com`;
  const otherMail = `${unique('other')}@example.com`;
  const guest = await createUser(browser, guestMail, 'guest');
  const shared = await createUser(browser, sharedMail);
  await createUser(browser, otherMail);
  const space = await newSpace(page, 'Guest people');
  await grant(page, space.id, { type: 'user', id: guest }, VIEWER);
  await grant(page, space.id, { type: 'user', id: shared }, VIEWER);

  const as = await browserAs(browser, guestMail);
  await as.goto('/people');
  await expect(as.getByRole('link', { name: sharedMail.split('@')[0] ?? '' })).toBeVisible();
  await expect(as.getByRole('link', { name: otherMail.split('@')[0] ?? '' })).toHaveCount(0);
  await expect(as.getByText('Guest', { exact: true }).first()).toBeVisible();
  await checkAccessibility(as);
  await as.context().close();
});

test('a person hides their address, and someone else no longer sees it', async ({ page, browser }) => {
  const email = `${unique('hidden')}@example.com`;
  const id = await createUser(browser, email);
  await login(page, email);
  await page.goto('/me');
  await checkAccessibility(page);
  // A row is edited in place and saved when it is left (spec 084, ACC-116).
  await page.getByRole('button', { name: /^Job title/ }).click();
  await page.getByRole('textbox', { name: 'Job title' }).fill('Writer');
  await page.getByRole('textbox', { name: 'Job title' }).press('Tab');
  await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
  await page.getByRole('button', { name: 'Who sees Email: Members only' }).click();
  await page.getByRole('menuitemradio', { name: 'Only me' }).click();
  await expect(page.getByRole('button', { name: 'Who sees Email: Only me' })).toBeVisible();

  const other = await browserAs(browser, ADMIN.email, ADMIN.password);
  await other.goto(`/people/${id}`);
  await expect(other.getByText('Writer')).toBeVisible();
  await expect(other.getByText(email)).toHaveCount(0);
  await checkAccessibility(other);
  await other.context().close();
});

test('a picture is cropped by keyboard, and shows on the profile', async ({ page, browser }) => {
  const email = `${unique('picture')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  await page.goto('/me');
  const png = await page.screenshot();
  await page.getByLabel('Upload a picture').setInputFiles({
    name: 'me.png',
    mimeType: 'image/png',
    buffer: png,
  });
  const dialog = page.getByRole('dialog', { name: 'Crop your picture' });
  const canvas = dialog.getByRole('application');
  await expect(canvas).toBeVisible();
  await checkAccessibility(page);
  await canvas.focus();
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('+');
  await dialog.getByRole('button', { name: 'Zoom out' }).click();
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator('.profile-picture img')).toBeVisible();
  await page.getByRole('button', { name: 'Remove' }).click();
  await expect(page.locator('.profile-picture img')).toHaveCount(0);
});

test('a forgotten password answers the same for every address', async ({ page }) => {
  await page.goto('/forgot');
  await checkAccessibility(page);
  await page.getByLabel('Email').fill(ADMIN.email);
  await page.getByRole('button', { name: 'Send a link' }).click();
  await expect(page.getByRole('status')).toHaveText('If this address has an account, a mail is on its way.');
  await page.goto('/forgot');
  await page.getByLabel('Email').fill('nobody@example.com');
  await page.getByRole('button', { name: 'Send a link' }).click();
  await expect(page.getByRole('status')).toHaveText('If this address has an account, a mail is on its way.');
});

test('a link that is no longer valid says so', async ({ page }) => {
  await page.goto('/reset?token=used');
  await page.getByLabel('New password').fill('a long and fine new passphrase');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('alert')).toContainText('no longer valid');
});

test('an invited person chooses a name and password, and can log in', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/invitations');
  await checkAccessibility(page);
  const email = `${unique('invited')}@example.com`;
  await page.getByLabel('Email').fill(email);
  await page.getByRole('button', { name: 'Invite' }).click();
  const status = await page.getByRole('status').filter({ hasText: 'Send this link' }).textContent();
  await expect(page.getByRole('row', { name: new RegExp(email) })).toBeVisible();
  const link = /\/invitation\?token=\S+/.exec(status ?? '')?.[0] ?? '';

  const fresh = await (await browser.newContext(BASE)).newPage();
  await fresh.goto(link);
  await checkAccessibility(fresh);
  await fresh.getByLabel('Display name').fill('Invited Person');
  await fresh.getByLabel(/^Password/).fill('short');
  await fresh.getByRole('button', { name: 'Create' }).click();
  await expect(fresh.getByRole('alert')).toContainText('15');
  await fresh.getByLabel(/^Password/).fill(PASSWORD);
  await fresh.getByRole('button', { name: 'Create' }).click();
  await expect(fresh.getByRole('status')).toContainText('Your account is ready');
  await login(fresh, email);
  await fresh.context().close();
});

test('a new person is asked for a stronger sign-in, can put it off, and it stays in the account', async ({
  browser,
}) => {
  const email = `${unique('weak')}@example.com`;
  await createUser(browser, email);
  const page = await (await browser.newContext(BASE)).newPage();
  await page.goto('/login');
  await page.getByLabel('Email').fill(email);
  await page.getByLabel('Password').fill(PASSWORD);
  await page.getByRole('button', { name: 'Log in', exact: true }).click();
  const note = page.getByRole('region', { name: 'Stronger sign-in' });
  await expect(note).toBeVisible();
  await checkAccessibility(page);
  await note.getByRole('button', { name: 'Later' }).click();
  await expect(note).toHaveCount(0);
  await page.goto('/me/security');
  await expect(page.getByText('protected by a password only')).toBeVisible();
  await page.context().close();
});

test('a required second factor leaves only the account open', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const email = `${unique('factor')}@example.com`;
  await createUser(browser, email);
  await withSection(page, browser, 'access', { second_factor: 'members' }, async () => {
    const as = await (await browser.newContext(BASE)).newPage();
    await as.goto('/login');
    await as.getByLabel('Email').fill(email);
    await as.getByLabel('Password').fill(PASSWORD);
    await as.getByRole('button', { name: 'Log in', exact: true }).click();
    await expect(as.getByText('asks for a second factor')).toBeVisible();
    // The bar of Your account shows no tabs, and every address shows Security (spec 084).
    await expect(as.getByRole('navigation', { name: 'Sections of your account' })).toHaveCount(0);
    await as.goto('/me/preferences');
    await expect(as.getByRole('heading', { name: 'Security', level: 1 })).toBeVisible();
    expect((await as.request.get('/api/v1/me/preferences')).status()).toBe(403);
    await expect(as.getByRole('link', { name: 'People' })).toHaveCount(0);
    expect((await as.request.get('/api/v1/spaces')).status()).toBe(403);
    await checkAccessibility(as);
    await as.context().close();
  });
});

test('an address for security reports is published in security.txt, and empty publishes nothing', async ({
  page,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/rules');
  const section = page.getByRole('heading', { name: 'Language, time and help' }).locator('..');
  const contact = section.getByLabel('Address for security reports');
  const published = async () => (await page.request.get('/.well-known/security.txt')).status();
  await contact.fill('mailto:security@example.com');
  await section.getByRole('button', { name: 'Save' }).click();
  await expect.poll(published).toBe(200);
  const text = await (await page.request.get('/.well-known/security.txt')).text();
  expect(text).toContain('Contact: mailto:security@example.com');
  await checkAccessibility(page);
  await contact.fill('');
  await section.getByRole('button', { name: 'Save' }).click();
  await expect.poll(published).toBe(404);
});

test('a shorter audit retention asks for a second factor and a reason, and waits', async ({
  page,
  browser,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/rules');
  const retention = page.getByRole('heading', { name: 'Retention' }).locator('..');
  await retention.getByLabel('Keep audit rows for this many days').fill('90');
  await retention.getByRole('button', { name: 'Save' }).click();
  await expect(retention.getByLabel('Why a shorter time')).toBeVisible();
  await expect(retention.getByLabel('Code from your authenticator app, or a recovery code')).toBeVisible();
  await checkAccessibility(page);
  await retention.getByLabel('Why a shorter time').fill('The contract ended');
  await retention.getByRole('button', { name: 'Confirm and save' }).click();
  await expect(retention.getByRole('alert').filter({ hasText: 'a passkey' })).toBeVisible();

  // A system administrator with a second factor sets it; it waits, and any administrator can
  // take it back.
  const keeper = await confirmingAdministrator(browser);
  const set = await keeper.api.put('/api/v1/admin/settings/retention/confirmed', {
    data: {
      settings: { audit_days: 90, longer_because: '' },
      code: keeper.codes[0],
      reason: 'The contract ended',
    },
  });
  expect(set.ok(), await set.text()).toBeTruthy();
  await keeper.close();
  await page.reload();
  const waiting = page.getByRole('status').filter({ hasText: 'audit rows are kept for 90 days' });
  await expect(waiting).toContainText('The contract ended');
  await expect(retention.getByLabel('Keep audit rows for this many days')).toHaveValue('365');
  await checkAccessibility(page);
  await waiting.getByRole('button', { name: 'Keep the longer time' }).click();
  await expect(waiting).toHaveCount(0);
});

test('a warning comes before an idle session ends, and staying keeps it open', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await withSection(page, browser, 'access', { idle_minutes: 5 }, async () => {
    await page.clock.install();
    await page.goto('/people');
    await expect(page.getByRole('heading', { name: 'People' })).toBeVisible();
    await page.clock.fastForward('03:05');
    const dialog = page.getByRole('dialog', { name: 'Still there?' });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('timer')).toContainText('logged out in');
    await checkAccessibility(page);
    await dialog.getByRole('button', { name: 'Stay logged in' }).click();
    await page.clock.runFor(2000);
    await expect(dialog).toHaveCount(0);
  });
});

test('a sensitive action asks for proof, and goes on after it', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  let asked = false;
  await page.route('**/api/v1/admin/maintenance', async (route) => {
    if (asked) return route.fallback();
    asked = true;
    return route.fulfill({
      status: 403,
      json: { error: { code: 'reauth_required', message: 'Confirm who you are to do this.' } },
    });
  });
  await page.goto('/admin/care');
  await page.getByRole('button', { name: 'Turn on' }).click();
  const dialog = page.getByRole('dialog', { name: 'Confirm it is you' });
  await expect(dialog).toBeVisible();
  await checkAccessibility(page);
  await dialog.getByLabel('Password').fill('wrong password');
  await dialog.getByRole('button', { name: 'Confirm' }).click();
  await expect(dialog.getByRole('alert')).toBeVisible();
  await dialog.getByLabel('Password').fill(ADMIN.password);
  await dialog.getByRole('button', { name: 'Confirm' }).click();
  await expect(page.getByRole('button', { name: 'Turn off' })).toBeVisible();

  // Maintenance mode is on now: a write is refused, and the screen says why.
  await page.reload();
  await expect(page.getByTestId('maintenance-note')).toBeVisible();
  const refused = await page.request.post('/api/v1/spaces', { data: { key: unique('M'), name: 'No' } });
  expect(refused.status()).toBe(503);
  await page.getByRole('button', { name: 'Turn off' }).click();
  await expect(page.getByRole('button', { name: 'Turn on' })).toBeVisible();
});

test('a token is shown once, and can be taken back', async ({ page, browser }) => {
  const email = `${unique('token')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  await page.goto('/me/tokens');
  await checkAccessibility(page);
  // Create token opens the form in a dialog, which then shows the secret once (spec 102).
  await page.getByRole('button', { name: 'Create token' }).click();
  const dialog = page.getByRole('dialog', { name: 'Create token' });
  await dialog.getByLabel('Name').fill('My script');
  await dialog.getByRole('button', { name: 'Create token' }).click();
  await expect(dialog.getByTestId('token-secret')).toContainText('kenwerk_');
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('row', { name: /My script/ })).toBeVisible();
  await page.getByRole('button', { name: 'Revoke', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Revoke', exact: true }).click();
  await expect(page.getByRole('row', { name: /My script/ })).toHaveCount(0);
});

test('a token for an assistant reaches every space unless spaces are chosen', async ({ page, browser }) => {
  const email = `${unique('assistant')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  await page.goto('/me/tokens');
  await page.getByRole('button', { name: 'Create token' }).click();
  const dialog = page.getByRole('dialog', { name: 'Create token' });
  await expect(page.getByLabel('Every space you can see')).toBeChecked();
  await expect(
    page.getByLabel('Read pages, spaces, comments, files and everything people write'),
  ).toBeChecked();
  await expect(
    page.getByLabel('Share outside: links, sites, restrictions, letting people in'),
  ).not.toBeChecked();

  await page.getByLabel('Only chosen spaces').check();
  // A member is not offered the scope of Administration at all (spec 084, D14).
  await expect(page.getByLabel('Read Administration')).toHaveCount(0);
  await expect(page.getByText('Choose at least one space.')).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Create token' })).toBeDisabled();
  await checkAccessibility(page);

  await page.getByLabel('Every space you can see').check();
  await dialog.getByLabel('Name').fill('My assistant');
  await page.getByLabel('For an assistant').check();
  await dialog.getByRole('button', { name: 'Create token' }).click();
  await expect(dialog.getByTestId('token-secret')).toContainText('kenwerk_');
  await dialog.getByRole('button', { name: 'Close' }).click();
  const row = page.getByRole('row', { name: /My assistant/ });
  await expect(row).toContainText('For an assistant');
  await expect(row).toContainText('Every space');
});

test('a person downloads their data and asks for removal', async ({ page, browser }) => {
  const email = `${unique('data')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  await page.goto('/me/data');
  await checkAccessibility(page);
  const download = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Download my data' }).click();
  expect((await download).suggestedFilename()).toBe('my-kenwerk-data.json');
  // Asking for removal ends Preferences (spec 084, ACC-109).
  await page.goto('/me/preferences');
  await page.getByRole('button', { name: 'Ask for removal' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Ask for removal' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'has been sent' })).toBeVisible();

  // The administrators' summary leads to the request in the audit log.
  const admin = await browserAs(browser, ADMIN.email, ADMIN.password);
  await admin.goto('/admin/summary');
  const item = admin.getByRole('listitem').filter({ hasText: /asked for removal/ });
  await item.getByRole('link', { name: 'Have a look' }).click();
  const events = admin
    .getByRole('table')
    .filter({ has: admin.getByRole('columnheader', { name: 'Action' }) });
  await expect(events).toContainText(email.split('@')[0] ?? '');
  await admin.context().close();
});

test('dates follow the time zone and format a person chose', async ({ page, browser }) => {
  const email = `${unique('dates')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  await page.goto('/me/preferences');
  await checkAccessibility(page);
  await page.getByLabel('Date format').selectOption('iso');
  await page.getByLabel('Time zone').selectOption('Asia/Tokyo');
  await page.goto('/me/sessions');
  const stamp = page
    .getByRole('table')
    .last()
    .getByText(/\d{4}-\d{2}-\d{2} \d{2}:\d{2}/);
  await expect(stamp.first()).toBeVisible();
});

test('a personal space starts private, and is handed over when its owner leaves', async ({
  page,
  browser,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const email = `${unique('owner')}@example.com`;
  const id = await createUser(browser, email);
  const heirMail = `${unique('heir')}@example.com`;
  await createUser(browser, heirMail);

  const owner = await browserAs(browser, email);
  await owner.getByRole('button', { name: 'Account' }).click();
  await owner.getByRole('menuitem', { name: 'Create personal space' }).click();
  // A personal space opens at its own address, its key starting with ~ (spec 094).
  await expect(owner).toHaveURL(/\/spaces\/~[0-9a-f]+$/);
  await owner.getByRole('button', { name: 'Account' }).click();
  await expect(owner.getByRole('menuitem', { name: 'My space' })).toBeVisible();
  await owner.context().close();

  const disabled = await page.request.post(`/api/v1/admin/users/${id}/disable`);
  expect(disabled.ok(), await disabled.text()).toBeTruthy();
  await page.goto('/admin/summary');
  await checkAccessibility(page);
  const row = page.getByRole('listitem').filter({ hasText: email.split('@')[0] ?? '' });
  await row.getByRole('button', { name: 'Hand over' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByPlaceholder('Find a person').fill(heirMail.split('@')[0] ?? '');
  await dialog.getByRole('option', { name: new RegExp(heirMail) }).click();
  await expect(row).toHaveCount(0);
});

test('a manager runs access, and cannot reach administer or the settings', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const email = `${unique('manager')}@example.com`;
  const id = await createUser(browser, email);
  const viewerMail = `${unique('viewer')}@example.com`;
  const viewer = await createUser(browser, viewerMail);
  const space = await newSpace(page, 'Managed space');
  await grant(page, space.id, { type: 'user', id }, MANAGER);
  await grant(page, space.id, { type: 'user', id: viewer }, VIEWER);

  const as = await browserAs(browser, email);
  await as.goto(`/spaces/${space.key}/settings?section=people`);
  await checkAccessibility(as);
  const viewerName = viewerMail.split('@')[0] ?? '';
  const row = as.locator('.member-row').filter({ hasText: viewerName });
  await row.getByLabel(`Add a role for ${viewerName}`).selectOption({ label: 'Editor' });
  await expect(as.getByRole('status').filter({ hasText: 'Gains' })).toBeVisible();

  // Taking someone's access asks first.
  await row.getByRole('button', { name: 'Remove access' }).click();
  await as
    .getByRole('dialog', { name: 'Someone loses access' })
    .getByRole('button', { name: 'Save' })
    .click();
  await expect(row).toHaveCount(0);

  const reach = await as.request.put(`/api/v1/spaces/${space.id}/grants`, {
    data: { subject: { type: 'user', id }, permissions: [...MANAGER, 'space.administer'] },
  });
  expect(reach.status()).toBe(409);
  expect(await reach.text()).toContain('needs_administer');
  await expect(as.getByRole('menuitem', { name: 'Space settings' })).toHaveCount(0);
  await as.context().close();
});

test('everyone who can view a space sees who has access, and the export is safe', async ({
  page,
  browser,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const email = `${unique('reader')}@example.com`;
  const id = await createUser(browser, email);
  const space = await newSpace(page, 'Open list');
  await grant(page, space.id, { type: 'user', id }, VIEWER);
  await page.goto(`/spaces/${space.key}/access`);
  await checkAccessibility(page);
  await expect(page.getByRole('row', { name: new RegExp(email.split('@')[0] ?? '') })).toContainText(
    'Directly',
  );
  const csv = await page.request.get(`/api/v1/spaces/${space.id}/access.csv`);
  expect(csv.status()).toBe(200);

  const as = await browserAs(browser, email);
  await as.goto(`/spaces/${space.key}/people`);
  await checkAccessibility(as);
  await expect(as.locator('.member-list')).toContainText(email.split('@')[0] ?? '');
  await as.context().close();
});

test('a group owner manages members outside the console', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const ownerMail = `${unique('gowner')}@example.com`;
  const owner = await createUser(browser, ownerMail);
  const memberMail = `${unique('gmember')}@example.com`;
  await createUser(browser, memberMail);
  const made = await page.request.post('/api/v1/admin/groups', { data: { name: unique('Team') } });
  const group = (await made.json()) as { id: string };
  await page.request.put(`/api/v1/admin/groups/${group.id}/owners`, { data: { owners: [owner] } });

  const as = await browserAs(browser, ownerMail);
  await as.goto('/me');
  await as.getByRole('listitem').filter({ hasText: 'Owner' }).getByRole('link').click();
  await checkAccessibility(as);
  await as
    .locator('main')
    .getByRole('combobox')
    .fill(memberMail.split('@')[0] ?? '');
  await as.getByRole('option', { name: new RegExp(memberMail) }).click();
  await expect(as.getByRole('listitem').filter({ hasText: memberMail.split('@')[0] ?? '' })).toBeVisible();
  await as.context().close();
});

test('a second owner of a group does not take the place of the first', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const first = unique('gfirst');
  const second = unique('gsecond');
  const owner = await createUser(browser, `${first}@example.com`);
  await createUser(browser, `${second}@example.com`);
  const name = unique('Owned team');
  const made = await page.request.post('/api/v1/admin/groups', { data: { name } });
  const group = (await made.json()) as { id: string };
  await page.request.put(`/api/v1/admin/groups/${group.id}/owners`, { data: { owners: [owner] } });

  const openGroup = async () => {
    await page.goto('/admin/groups');
    await page.getByRole('button', { name }).click();
    return page.getByRole('dialog', { name });
  };
  let dialog = await openGroup();
  await expect(dialog.getByRole('listitem').filter({ hasText: first })).toBeVisible();
  await dialog.getByRole('combobox', { name: 'Add an owner' }).fill(second);
  const saved = page.waitForResponse((r) => r.url().endsWith(`/groups/${group.id}/owners`));
  await dialog.getByRole('option', { name: new RegExp(second) }).click();
  expect((await saved).status()).toBe(204);
  dialog = await openGroup();
  await expect(dialog.getByRole('listitem').filter({ hasText: first })).toBeVisible();
  await expect(dialog.getByRole('listitem').filter({ hasText: second })).toBeVisible();
  await checkAccessibility(page);

  const owned = dialog.getByRole('listitem').filter({ hasText: first });
  await owned.getByRole('button', { name: 'Remove' }).click();
  await expect(owned).toHaveCount(0);
  await expect(dialog.getByRole('listitem').filter({ hasText: second })).toBeVisible();
});
test('an announcement shows through its last day, and one that exists keeps its moment', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  // Answered here, so no other test gets a banner on its screens.
  const stored = '2030-01-05T09:30:00Z';
  const sent: { banner_ends: string }[] = [];
  await page.route('**/api/v1/admin/settings/look', async (route) => {
    if (route.request().method() === 'PUT') {
      const body = route.request().postDataJSON() as { banner_ends: string };
      sent.push(body);
      return route.fulfill({ json: body });
    }
    const answer = await route.fetch();
    const look = (await answer.json()) as object;
    return route.fulfill({ response: answer, json: { ...look, banner_text: 'Soon', banner_ends: stored } });
  });
  await page.goto('/admin/announcements');
  const ends = page.getByLabel('Ends on');
  await expect(ends).toHaveValue('2030-01-05');
  await page.getByLabel('Text', { exact: true }).fill('Maintenance');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0]?.banner_ends).toBe(stored);

  await ends.fill('2030-02-01');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect.poll(() => sent.length).toBe(2);
  // The browser of the tests is in Amsterdam, an hour ahead of UTC in winter.
  expect(sent[1]?.banner_ends).toBe('2030-02-01T22:59:59.999Z');
});
test('what is typed while a setting is being saved stays in the form', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  // Answered here, so no other test gets a banner on its screens.
  let stored: object = { banner_text: '', banner_ends: null };
  const sent: { banner_text: string; banner_ends: string | null }[] = [];
  let store = () => {};
  const held = new Promise<void>((resolve) => (store = resolve));
  await page.route('**/api/v1/admin/settings/look', async (route) => {
    if (route.request().method() === 'PUT') {
      const body = route.request().postDataJSON() as { banner_text: string; banner_ends: string | null };
      sent.push(body);
      await held;
      stored = body;
      return route.fulfill({ json: body });
    }
    const answer = await route.fetch();
    const look = (await answer.json()) as object;
    return route.fulfill({ response: answer, json: { ...look, ...stored } });
  });
  await page.goto('/admin/announcements');
  const text = page.getByLabel('Text', { exact: true });
  const ends = page.getByLabel('Ends on');
  const save = page.getByRole('button', { name: 'Save', exact: true });
  await text.fill('Maintenance');
  await save.click();
  await expect.poll(() => sent.length).toBe(1);
  await ends.fill('2030-02-01');
  store();
  await expect(page.getByText('Saved.')).toBeVisible();
  await expect(ends).toHaveValue('2030-02-01');
  await expect(text).toHaveValue('Maintenance');
  await save.click();
  await expect.poll(() => sent.length).toBe(2);
  expect(sent[1]).toMatchObject({ banner_text: 'Maintenance', banner_ends: '2030-02-01T22:59:59.999Z' });
});
test('the console opens on a summary, and finds a setting by name', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/summary');
  await expect(page.getByRole('term').filter({ hasText: 'Pages' })).toBeVisible();
  await page.getByPlaceholder('Find a setting').fill('idle');
  await page.getByRole('button', { name: /idle minutes/ }).click();
  await expect(page).toHaveURL(/\/admin\/login$/);
  await expect(page.getByLabel(/idle minutes/)).toBeVisible();
  await checkAccessibility(page);
  await page.goto('/admin/instance-permissions');
  await expect(page.getByRole('heading', { name: 'Who holds what' })).toBeVisible();
  await checkAccessibility(page);
  await page.goto('/admin/care');
  await page.getByRole('button', { name: 'Look for them' }).click();
  await expect(page.getByText('No unused files.')).toBeVisible();
  await checkAccessibility(page);
});

test('users filter through the address, and a bulk action says how many first', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const email = `${unique('bulk')}@example.com`;
  await createUser(browser, email, 'guest');
  await page.goto('/admin/users?type=guest');
  await expect(page.getByRole('button', { name: 'Type: Guest' })).toBeVisible();
  await page.getByRole('searchbox', { name: 'Search by name or e-mail' }).fill(email);
  const name = email.split('@')[0] ?? '';
  await page.getByRole('checkbox', { name: `Select ${name}` }).check();
  await checkAccessibility(page);
  await page.getByRole('button', { name: 'Disable' }).first().click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('1 account');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('row', { name: new RegExp(name) })).toContainText('Disabled');
});

test('anonymising needs a reason, and leaves a neutral name on the work', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const email = `${unique('erased')}@example.com`;
  const id = await createUser(browser, email);
  await page.goto('/admin/users');
  const name = email.split('@')[0] ?? '';
  await page.getByRole('searchbox', { name: 'Search by name or e-mail' }).fill(email);
  await page.getByRole('button', { name, exact: true }).click();
  await page.getByRole('button', { name: 'Anonymise' }).click();
  const dialog = page.getByRole('dialog', { name: 'Anonymise' });
  await expect(dialog).toContainText('audit rows');
  await checkAccessibility(page);
  await dialog.getByLabel('Reason').fill('Request by mail');
  await dialog.getByRole('button', { name: 'Anonymise' }).click();
  await expect(dialog).toHaveCount(0);
  const after = await page.request.get(`/api/v1/admin/users/${id}`);
  expect(await after.text()).not.toContain(name);
});

test('the anonymise dialog offers a search for the name in pages and in comments', async ({
  page,
  browser,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const email = `${unique('named')}@example.com`;
  await createUser(browser, email);
  await page.goto('/admin/users');
  const name = email.split('@')[0] ?? '';
  await page.getByRole('searchbox', { name: 'Search by name or e-mail' }).fill(email);
  await page.getByRole('button', { name, exact: true }).click();
  await page.getByRole('button', { name: 'Anonymise' }).click();
  const dialog = page.getByRole('dialog', { name: 'Anonymise' });
  const phrase = encodeURIComponent(`"${name}"`);
  await expect(dialog.getByRole('link', { name: 'Pages that name them' })).toHaveAttribute(
    'href',
    `/search?q=${phrase}`,
  );
  await expect(dialog.getByRole('link', { name: 'Comments that name them' })).toHaveAttribute(
    'href',
    `/search?q=${phrase}&kind=comment`,
  );
  await checkAccessibility(page);
});

test('when someone leaves, the space recovers their restricted page and their pages are handed over', async ({
  page,
  browser,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Left behind');
  const leaverMail = `${unique('leaver')}@example.com`;
  const leaver = await createUser(browser, leaverMail);
  const heirMail = `${unique('heir')}@example.com`;
  const heir = await createUser(browser, heirMail);
  await grant(page, space.id, { type: 'user', id: leaver }, MANAGER);
  await grant(page, space.id, { type: 'user', id: heir }, VIEWER);

  const as = await browserAs(browser, leaverMail);
  await publishedPage(as, space.id, 'Plans', 'Open to the space');
  const alone = await publishedPage(as, space.id, 'Salaries', 'Only mine');
  const restricted = await as.request.put(`/api/v1/pages/${alone}/restrictions`, {
    data: { kind: 'view', subjects: [{ type: 'user', id: leaver }] },
  });
  expect(restricted.ok(), await restricted.text()).toBeTruthy();
  await as.context().close();
  const disabled = await page.request.post(`/api/v1/admin/users/${leaver}/disable`);
  expect(disabled.ok(), await disabled.text()).toBeTruthy();

  // The people who run the space see the page nobody can open, never its title (ACC-073).
  await page.goto(`/spaces/${space.key}/content`);
  const notice = page.getByRole('status').filter({ hasText: 'nobody left who can open it' });
  await expect(notice).toBeVisible();
  await expect(notice).not.toContainText('Salaries');
  await checkAccessibility(page);
  await notice.getByRole('button', { name: 'Recover' }).click();
  const recover = page.getByRole('dialog', { name: 'Recover a restricted page' });
  await recover.getByLabel('Why you need to open it').fill('Payroll continues');
  await recover.getByRole('button', { name: 'Recover' }).click();
  await expect(recover).toHaveCount(0);
  await expect(notice).toHaveCount(0);
  expect((await page.request.get(`/api/v1/pages/${alone}`)).ok()).toBeTruthy();

  // The heir takes what they can see; the restricted page stays with the leaver (ADM-010).
  await page.goto('/admin/users');
  const name = leaverMail.split('@')[0] ?? '';
  await page.getByRole('searchbox', { name: 'Search by name or e-mail' }).fill(leaverMail);
  await page.getByRole('button', { name, exact: true }).click();
  await expect(page.getByRole('dialog')).toContainText('Disabled since');
  await page.getByRole('button', { name: 'Hand over pages' }).click();
  const handOver = page.getByRole('dialog', { name: `Hand over the pages of ${name}` });
  await handOver.getByPlaceholder('Hand over to').fill(heirMail.split('@')[0] ?? '');
  await handOver.getByRole('option', { name: new RegExp(heirMail) }).click();
  await expect(handOver).toContainText('Handed over: 1. Staying with this person: 1.');
  await checkAccessibility(page);
});

test('an administrator sends a reset link, and the person chooses the password', async ({
  page,
  browser,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  const email = `${unique('forgetful')}@example.com`;
  await createUser(browser, email);
  await page.goto('/admin/users');
  const name = email.split('@')[0] ?? '';
  await page.getByRole('searchbox', { name: 'Search by name or e-mail' }).fill(email);
  await page.getByRole('button', { name, exact: true }).click();
  // No field for a password: the administrator never chooses one.
  await expect(page.getByRole('dialog').getByLabel('New password')).toHaveCount(0);
  await page.getByRole('button', { name: 'Send a password reset link' }).click();
  // Mail is off in these tests, so the link shows once, to pass on.
  const status = page.getByRole('status').filter({ hasText: 'Mail is off' });
  await expect(status).toBeVisible();
  await checkAccessibility(page);
  const link = /\/reset\?token=\S+/.exec((await status.textContent()) ?? '')?.[0] ?? '';
  expect(link).not.toBe('');

  const fresh = await (await browser.newContext(BASE)).newPage();
  await fresh.goto(link);
  await fresh.getByLabel('New password').fill('a long and fine new passphrase');
  await fresh.getByRole('button', { name: 'Save' }).click();
  await expect(fresh.getByRole('status')).toBeVisible();
  await login(fresh, email, 'a long and fine new passphrase');
  await fresh.context().close();
});

test('a failing accent is refused by name, and a good pair is used before login', async ({
  page,
  browser,
}) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/look');
  await checkAccessibility(page);
  await page.getByLabel('For the light theme').fill('#ffff00');
  await page.getByLabel('For the dark theme').fill('#7fb0f5');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('alert')).toContainText('contrast');

  await page.getByLabel('For the light theme').fill('#7a1fa2');
  await page.getByLabel('Name', { exact: true }).fill('Our Wiki');
  await page.getByLabel('Welcome text on the login page').fill('Welcome, colleague.');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();

  try {
    const fresh = await (await browser.newContext(BASE)).newPage();
    await fresh.goto('/login');
    await expect(fresh.getByText('Our Wiki')).toBeVisible();
    await expect(fresh.getByText('Welcome, colleague.')).toBeVisible();
    const accent = await fresh.evaluate(() =>
      document.documentElement.style.getPropertyValue('--color-primary'),
    );
    expect(accent).toContain('#7a1fa2');
    // The legacy sheets name the brand by its older name, an alias that must follow.
    const legacy = await fresh.evaluate(() =>
      getComputedStyle(document.documentElement).getPropertyValue('--color-brand'),
    );
    expect(legacy).toContain('#7a1fa2');
    await fresh.context().close();
  } finally {
    await page.getByRole('button', { name: 'Back to the defaults' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Back to the defaults' }).click();
    await expect(page.getByLabel('Name', { exact: true })).toHaveValue('');
  }
});

test('an SVG logo is refused', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/look');
  await page.getByLabel('Upload a logo').setInputFiles({
    name: 'logo.svg',
    mimeType: 'image/svg+xml',
    buffer: Buffer.from('<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>'),
  });
  await expect(page.getByRole('alert')).toBeVisible();
});

test('a first visit explains the basics, once', async ({ page, browser }) => {
  const email = `${unique('new')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  await page.goto('/');
  await page.getByRole('button', { name: 'Show me around' }).click();
  const tour = page.getByRole('dialog');
  await checkAccessibility(page);
  await tour.getByRole('button', { name: 'Next' }).click();
  await tour.getByRole('button', { name: 'Next' }).click();
  await tour.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByRole('button', { name: 'Show me around' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Got it' }).click();
  await expect(page.getByRole('heading', { name: 'New here?' })).toHaveCount(0);
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Activity' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'New here?' })).toHaveCount(0);
});

test('a new space starts with a text and the access chosen', async ({ page, browser }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/spaces');
  await page.getByRole('button', { name: 'New space' }).click();
  const dialog = page.getByRole('dialog');
  const name = unique('Open ');
  await dialog.getByLabel('Name').fill(name);
  await dialog.getByLabel('Who gets access').selectOption('read_only_kb');
  await expect(dialog).toContainText('Every member can read here');
  await checkAccessibility(page);
  await dialog.getByRole('button', { name: 'Create' }).click();
  await expect(page.getByText('Welcome to this space.')).toBeVisible();

  const email = `${unique('member')}@example.com`;
  await createUser(browser, email);
  const as = await browserAs(browser, email);
  await as.goto('/spaces');
  await expect(as.locator('#main').getByRole('link', { name })).toBeVisible();
  await as.context().close();
});

test('a space administrator reads the audit of their space', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Audited space');
  await publishedPage(page, space.id, 'Logged page', 'text');
  await page.goto(`/spaces/${space.key}/audit`);
  await expect(page.getByRole('heading', { name: 'Audit of the space' })).toBeVisible();
  await expect(page.getByRole('table')).toContainText('page.');
  await checkAccessibility(page);
});

test('turning off a factor offers to end the other sessions', async ({ page, browser }) => {
  const email = `${unique('offer')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  const other = await browserAs(browser, email);
  const setup = await page.request.post('/api/v1/me/totp/begin', { data: { password: PASSWORD } });
  const { secret } = (await setup.json()) as { secret: string };
  const confirm = await page.request.post('/api/v1/me/totp/confirm', { data: { code: totpCode(secret) } });
  expect(confirm.ok(), await confirm.text()).toBeTruthy();

  await page.goto('/me/security');
  const section = page.getByRole('heading', { name: 'Two-step verification' }).locator('..');
  await section.getByLabel('Current password').fill(PASSWORD);
  await section.getByRole('button', { name: 'Remove' }).click();
  await section.getByRole('button', { name: 'Log out everywhere else' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'logged out everywhere else' })).toBeVisible();
  await checkAccessibility(page);
  expect((await other.request.get('/api/v1/me')).status()).toBe(401);
  await other.context().close();
});

test('a SCIM token shows when it ends, and rotating gives a successor', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/scim');
  const name = unique('rotate');
  await page.getByLabel('Token name').fill(name);
  await page.getByRole('button', { name: 'New token' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click();
  const row = page.getByRole('row', { name: new RegExp(name) });
  await row.getByRole('button', { name: 'Rotate' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.locator('code')).toContainText('kenwerk_scim_');
  await expect(dialog).toContainText('7 days');
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('row', { name: new RegExp(name) })).toHaveCount(2);
  await checkAccessibility(page);
});

test('a page out of reach shows in the audit log by id, with a censored title', async ({ page, browser }) => {
  const email = `${unique('hidden')}@example.com`;
  await createUser(browser, email, 'member', ['use_product', 'create_space']);
  const owner = await browserAs(browser, email);
  const space = await newSpace(owner, 'Hidden from the console');
  const hidden = await publishedPage(owner, space.id, 'Merger with Initech', 'text');
  await owner.context().close();

  await login(page, ADMIN.email, ADMIN.password);
  await page.goto(`/admin/audit?object_id=${hidden}`);
  // The audit page also lists the keys that sign (spec 075); the events are the table with actions.
  const events = page.getByRole('table').filter({ has: page.getByRole('columnheader', { name: 'Action' }) });
  await expect(events).toContainText('(Censored title)');
  await expect(events).not.toContainText('Initech');
  await checkAccessibility(page);
  await events.getByRole('button').first().click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('definition').first()).toHaveText('(Censored title)');
  await expect(dialog).toContainText('Hidden from the console');
  await expect(dialog).not.toContainText('Initech');
  await checkAccessibility(page);
});

test('someone with the role asks for an invitation, an administrator approves, and a member sees no option', async ({
  page,
  browser,
}) => {
  const inviterEmail = `${unique('inviter')}@example.com`;
  const memberEmail = `${unique('member')}@example.com`;
  const outsider = `${unique('outsider')}@example.org`;
  await createUser(browser, inviterEmail, 'member', ['use_product', 'create_space', 'invite_people']);
  const memberId = await createUser(browser, memberEmail);
  const inviter = await browserAs(browser, inviterEmail);
  const space = await newSpace(inviter, 'Shared with outsiders');
  await grant(inviter, space.id, { type: 'user', id: memberId }, VIEWER);
  const pageId = await publishedPage(inviter, space.id, 'Merger with Initech', 'text');

  const member = await browserAs(browser, memberEmail);
  await member.goto(`/pages/${pageId}?share=1`);
  const theirDialog = member.getByRole('dialog', { name: 'Share this page' });
  await expect(theirDialog.getByRole('heading', { name: 'Who can see this page' })).toBeVisible();
  // Without the role, the field takes no e-mail addresses (COL-103).
  await expect(theirDialog.getByRole('textbox', { name: 'Add people or groups' })).toBeVisible();
  await theirDialog.getByRole('textbox', { name: 'Add people or groups' }).fill(outsider);
  await expect(theirDialog.getByRole('button', { name: `Invite ${outsider}` })).toHaveCount(0);
  await member.context().close();

  await inviter.goto(`/pages/${pageId}?share=1`);
  const dialog = inviter.getByRole('dialog', { name: 'Share this page' });
  await dialog.getByRole('textbox', { name: 'Add people, groups or e-mail addresses' }).fill(outsider);
  await dialog.getByRole('button', { name: `Invite ${outsider}` }).click();
  await dialog.getByLabel('Message').fill('Our auditor');
  await dialog.getByRole('button', { name: 'Send' }).click();
  await expect(dialog.getByRole('status')).toContainText('waits for an administrator');
  await checkAccessibility(inviter);

  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/invitations');
  const request = page.getByRole('listitem').filter({ hasText: outsider });
  await expect(request).toContainText('Shared with outsiders');
  await expect(request).not.toContainText('Initech');
  await expect(request.getByRole('button', { name: 'Approve' })).toBeDisabled();
  await checkAccessibility(page);
  await request.getByLabel(/^Reason/).fill('Known to us');
  await request.getByRole('button', { name: 'Approve' }).click();
  await expect(page.getByRole('row', { name: new RegExp(outsider) })).toBeVisible();
  await expect(page.getByRole('listitem').filter({ hasText: outsider })).toHaveCount(0);

  await inviter.goto('/notifications');
  await expect(inviter.getByText(`approved your invitation for ${outsider}`)).toBeVisible();
  await expect(inviter.getByText('Known to us')).toBeVisible();
  await inviter.context().close();
});

test('the account stays in reach in a full top bar', async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'A space with a long name for the filter');
  await page.goto(`/pages/${space.home_page_id}`);
  await expect(page.getByRole('button', { name: 'Create', exact: true })).toBeVisible();
  const account = await page.getByRole('button', { name: 'Account' }).boundingBox();
  const width = page.viewportSize()?.width ?? 0;
  expect((account?.x ?? width) + (account?.width ?? 0)).toBeLessThanOrEqual(width);
  await expect(page.getByRole('combobox', { name: 'Search' })).toBeInViewport({ ratio: 1 });
});
