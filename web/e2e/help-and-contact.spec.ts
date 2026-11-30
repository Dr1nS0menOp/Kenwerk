// SPDX-License-Identifier: Apache-2.0
// Help beside the screen and the way to the administrators (spec 107). The help panel shows help
// that ships with the instance and loads nothing from outside; the contact page shows the
// administrators' message and, when it can, a form. The test server has no mail server, so the
// form shows only where a test answers for the server; the Go tests send real messages.
import type { Browser, Page, Route } from '@playwright/test';
import {
  ADMIN,
  adminRequest,
  checkAccessibility,
  createUser,
  expect,
  login,
  newSpace,
  publishedPage,
  test,
  unique,
} from './helpers';

const BASE = { baseURL: 'http://localhost:8080' };
const ADMIN_CONTACT = '/api/v1/admin/contact';
const STANDARD = /Tell the administrators of this installation what you need/;

/** A member in a browser of their own. */
async function member(browser: Browser) {
  const email = `${unique('helped')}@example.com`;
  await createUser(browser, email, 'member', ['use_product']);
  const context = await browser.newContext(BASE);
  const page = await context.newPage();
  await login(page, email);
  return { page, close: () => context.close() };
}

/** Stores the contact page as the administrator. */
async function setContact(browser: Browser, body: { message: unknown; form_enabled: boolean }) {
  const { api, close } = await adminRequest(browser);
  const res = await api.put(ADMIN_CONTACT, { data: body });
  expect(res.ok(), await res.text()).toBeTruthy();
  await close();
}

async function openHelpMenu(page: Page) {
  await page.getByRole('button', { name: 'Help', exact: true }).click();
}

test('the help panel opens from the help menu, shows shipped help and loads nothing from outside', async ({
  browser,
}) => {
  const { page, close } = await member(browser);
  await page.goto('/');
  const elsewhere: string[] = [];
  page.on('request', (request) => {
    if (!request.url().startsWith('http://localhost:8080/')) elsewhere.push(request.url());
  });
  await openHelpMenu(page);
  await page.getByRole('menuitem', { name: 'Help articles' }).click();
  const panel = page.getByRole('complementary', { name: 'Help articles' });
  await expect(panel).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Back to the help articles' })).toHaveCount(0);
  await panel.getByRole('button', { name: 'Finding things with search' }).click();
  const article = page.getByRole('complementary', { name: /Finding things with search/ });
  await expect(article.getByRole('heading', { name: 'Filters', level: 3 })).toBeVisible();
  await expect(article.locator('code', { hasText: 'space:DOC' })).toBeVisible();
  const full = article.getByRole('link', {
    name: 'The full article "Finding things with search", in a new tab',
  });
  await expect(full).toHaveAttribute('target', '_blank');
  await expect(full).toHaveAttribute('href', /\/guide\/searching\.md$/);
  await checkAccessibility(page);
  await article.getByRole('button', { name: 'Back to the help articles' }).click();
  await expect(page.getByRole('complementary', { name: 'Help articles' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('complementary', { name: 'Help articles' })).toHaveCount(0);
  expect(elsewhere).toEqual([]);
  await close();
});

test('on a page the help panel and Details take turns in their place', async ({ browser }) => {
  const context = await browser.newContext(BASE);
  const page = await context.newPage();
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, 'Turns');
  const id = await publishedPage(page, space.id, 'Taking turns', 'One panel at a time.');
  await page.goto(`/pages/${id}`);
  await expect(page.getByRole('heading', { name: 'Taking turns', level: 1 })).toBeVisible();
  await page.keyboard.press('i');
  const details = page.getByRole('complementary', { name: 'Details' });
  await expect(details).toBeVisible();
  await openHelpMenu(page);
  await page.getByRole('menuitem', { name: 'Help articles' }).click();
  await expect(page.getByRole('complementary', { name: 'Help articles' })).toBeVisible();
  await expect(details).toHaveCount(0);
  // The focus is on the heading of the panel, which is no text field, so the shortcut works.
  await page.keyboard.press('i');
  await expect(details).toBeVisible();
  await expect(page.getByRole('complementary', { name: 'Help articles' })).toHaveCount(0);
  await context.close();
});

test('a signed-out person who opens the contact page is sent to the login first', async ({ browser }) => {
  const context = await browser.newContext(BASE);
  const page = await context.newPage();
  await page.goto('/contact');
  await expect(page).toHaveURL(/\/login\?next=%2Fcontact$/);
  await context.close();
});

test('a page that does not exist and a page one may not see lead to the same contact page', async ({
  browser,
}) => {
  const owner = await browser.newContext(BASE);
  const ownerPage = await owner.newPage();
  await login(ownerPage, ADMIN.email, ADMIN.password);
  const space = await newSpace(ownerPage, 'Closed');
  const hidden = await publishedPage(ownerPage, space.id, 'Not for everyone', 'Secret words.');
  await owner.close();

  const { page, close } = await member(browser);
  const links: (string | null)[] = [];
  for (const address of [
    `/pages/${hidden}`,
    '/pages/0193f6d2-c1e4-7a8b-9c0d-1e2f3a4b5c6d',
    '/no/such/screen',
  ]) {
    await page.goto(address);
    const link = page.getByRole('link', { name: 'Contact the administrators' });
    await expect(link).toBeVisible();
    links.push(await link.getAttribute('href'));
  }
  expect(links).toEqual(['/contact', '/contact', '/contact']);
  await page.getByRole('link', { name: 'Contact the administrators' }).click();
  await expect(page).toHaveURL(/\/contact$/);
  await expect(page.getByText('Secret words.')).toHaveCount(0);
  await close();
});

test.describe('the contact page and its settings', () => {
  // The contact page is one value for the whole installation, so these run one after another
  // and leave it as a new installation has it.
  test.describe.configure({ mode: 'serial' });
  test.afterAll(async ({ browser }) => setContact(browser, { message: null, form_enabled: true }));

  test('shows the standard message, and says the form waits for mail', async ({ browser }) => {
    await setContact(browser, { message: null, form_enabled: true });
    const { page, close } = await member(browser);
    await openHelpMenu(page);
    await page.getByRole('menuitem', { name: 'Contact the administrators' }).click();
    await expect(page.getByRole('heading', { name: 'Contact the administrators', level: 1 })).toBeVisible();
    await expect(page.getByText(STANDARD)).toBeVisible();
    await expect(page.getByText(/cannot send mail yet/)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Send' })).toHaveCount(0);
    await checkAccessibility(page);
    await close();
  });

  test('a form that may send is inactive until something is typed, and says when it went', async ({
    browser,
  }) => {
    const { page, close } = await member(browser);
    const sent: unknown[] = [];
    await page.route('**/api/v1/contact', async (route: Route) => {
      if (route.request().method() === 'POST') {
        sent.push(route.request().postDataJSON());
        await route.fulfill({ json: { recipients: 1 } });
        return;
      }
      const real = await route.fetch();
      await route.fulfill({ response: real, json: { ...(await real.json()), mail_ready: true } });
    });
    await page.goto('/contact');
    const send = page.getByRole('button', { name: 'Send' });
    await expect(send).toBeDisabled();
    await expect(page.getByText('Write a message first.')).toBeVisible();
    await page.getByLabel(/^Your message/).fill('The plan page shows an error since this morning.');
    await expect(send).toBeEnabled();
    await checkAccessibility(page);
    await send.click();
    await expect(page.getByText('Your message was sent to the administrators.')).toBeVisible();
    await expect(page.getByLabel(/^Your message/)).toHaveValue('');
    expect(sent).toEqual([{ text: 'The plan page shows an error since this morning.' }]);
    await close();
  });

  test('a refusal of the server, such as a flood, is shown and keeps the words', async ({ browser }) => {
    const { page, close } = await member(browser);
    await page.route('**/api/v1/contact', async (route: Route) => {
      if (route.request().method() === 'POST') {
        await route.fulfill({
          status: 429,
          json: {
            error: { code: 'rate_limited', message: 'Too many messages were sent. Try again in an hour.' },
          },
        });
        return;
      }
      const real = await route.fetch();
      await route.fulfill({ response: real, json: { ...(await real.json()), mail_ready: true } });
    });
    await page.goto('/contact');
    await page.getByLabel(/^Your message/).fill('Once more.');
    await page.getByRole('button', { name: 'Send' }).click();
    await expect(page.getByText('Too many messages were sent. Try again in an hour.')).toBeVisible();
    await expect(page.getByLabel(/^Your message/)).toHaveValue('Once more.');
    await close();
  });

  test('an administrator writes the message, and may switch the form off only while it exists', async ({
    browser,
  }) => {
    const context = await browser.newContext(BASE);
    const page = await context.newPage();
    await login(page, ADMIN.email, ADMIN.password);
    await page.goto('/admin/settings');
    const unit = page
      .locator('form.settings-unit')
      .filter({ has: page.getByRole('heading', { name: 'Contact page', level: 2 }) });
    await unit.scrollIntoViewIfNeeded();
    const formSwitch = unit.getByRole('checkbox', { name: 'Show a contact form' });
    await expect(formSwitch).toBeChecked();
    await expect(formSwitch).toBeDisabled();
    await expect(unit.getByText(/can only be switched off while the message above/)).toBeVisible();
    await expect(unit.getByText('Mail is not set up')).toBeVisible();
    await checkAccessibility(page);
    await unit
      .getByRole('textbox', { name: 'Message from the administrators' })
      .fill('Call the desk on 1234.');
    await expect(formSwitch).toBeEnabled();
    await formSwitch.uncheck();
    await unit.getByRole('button', { name: 'Save' }).click();
    await expect(unit.getByText('Saved.')).toBeVisible();
    await page.reload();
    await expect(
      page
        .locator('form.settings-unit')
        .filter({ has: page.getByRole('heading', { name: 'Contact page', level: 2 }) })
        .getByRole('checkbox', { name: 'Show a contact form' }),
    ).not.toBeChecked();
    await context.close();

    const { page: reader, close } = await member(browser);
    await reader.goto('/contact');
    await expect(reader.getByText('Call the desk on 1234.')).toBeVisible();
    await expect(reader.getByText(STANDARD)).toHaveCount(0);
    await expect(reader.getByText(/cannot send mail yet/)).toHaveCount(0);
    await close();
  });
});
