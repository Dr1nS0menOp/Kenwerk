// SPDX-License-Identifier: Apache-2.0
// Changing one's own address (spec 108): the test server has no mail, so the change goes through an
// administrator's proposal that the person accepts, and a link from a mail is refused when it is
// not one the server gave.
import { ADMIN, checkAccessibility, createUser, expect, login, test, unique } from './helpers';

const BASE = { baseURL: 'http://localhost:8080' };

test('without mail an administrator proposes an address, and the person accepts it in E-mail', async ({
  page,
  browser,
}) => {
  const email = `${unique('moving')}@example.com`;
  const next = `${unique('moved')}@example.com`;
  await createUser(browser, email);
  await login(page, ADMIN.email, ADMIN.password);
  await page.goto('/admin/users');
  await page.getByRole('searchbox', { name: 'Search by name or e-mail' }).fill(email);
  await page.getByRole('button', { name: email.split('@')[0] ?? '', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('New address').fill(next);
  await dialog.getByRole('button', { name: 'Propose a new address' }).click();
  await expect(dialog.getByText('The proposal waits in the person')).toBeVisible();
  await checkAccessibility(page);

  const person = await (await browser.newContext(BASE)).newPage();
  await login(person, email);
  await person.goto('/me/email');
  await expect(person.getByText(`The proposed address is ${next}.`)).toBeVisible();
  await checkAccessibility(person);
  await person.getByRole('button', { name: 'Accept the new address' }).click();
  await expect(person.getByText(next, { exact: true })).toBeVisible();
  await expect(person.getByRole('button', { name: 'Accept the new address' })).toHaveCount(0);
  await person.context().close();

  const again = await (await browser.newContext(BASE)).newPage();
  await login(again, next);
  await again.context().close();
});

test('a link the server did not give is refused, and the address stays', async ({ page, browser }) => {
  const email = `${unique('linked')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  await page.goto('/me/email?token=not-from-any-mail');
  await expect(page.getByRole('heading', { name: 'Confirm your new address' })).toBeVisible();
  await page.getByRole('button', { name: 'Confirm this address' }).click();
  await expect(page.getByText('This link is no longer valid.')).toBeVisible();
  await checkAccessibility(page);
  await page.goto('/me/email');
  await expect(page.getByText(email, { exact: true })).toBeVisible();
});

test('the form for a new address asks the server, which refuses while mail is not set up', async ({
  page,
  browser,
}) => {
  const email = `${unique('asking')}@example.com`;
  await createUser(browser, email);
  await login(page, email);
  // Only the screen is told that mail is set up; the server knows better and says so.
  await page.route('**/api/v1/appearance', async (route) => {
    const real = await route.fetch();
    await route.fulfill({ response: real, json: { ...(await real.json()), mail_ready: true } });
  });
  await page.goto('/me/email');
  await page.getByLabel('New address').fill(`${unique('elsewhere')}@example.com`);
  await page.getByRole('button', { name: 'Send a confirmation link' }).click();
  await expect(page.getByText('Mail is not set up, so an administrator changes your address.')).toBeVisible();
  await checkAccessibility(page);
});
