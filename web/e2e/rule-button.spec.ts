// SPDX-License-Identifier: Apache-2.0
// Spec 121, wave AU12: a button in the text that runs an automation rule, from the insert menu to
// the message of what became of it, and everyone who gets no button.
import type { Page } from '@playwright/test';
import {
  ADMIN,
  checkAccessibility,
  createUser,
  editorSettled,
  expect,
  grant,
  login,
  newSpace,
  publishedPage,
  publishFromEditor,
  test,
  unique,
  VIEWER,
} from './helpers';

const RULE_NAME = 'Mark as ready';
const WORDS = 'Ready for review';

test.beforeEach(async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
});

async function manualRule(page: Page, spaceId: string, name = RULE_NAME, enabled = true) {
  const res = await page.request.post(`/api/v1/spaces/${spaceId}/rules`, {
    data: {
      name,
      enabled,
      definition: { trigger: { kind: 'manual' }, actions: [{ type: 'add_label', label: 'ready' }] },
    },
  });
  expect(res.status(), await res.text()).toBe(201);
  return ((await res.json()) as { id: string }).id;
}

const buttonDoc = (rule: string) => ({
  type: 'doc',
  content: [
    { type: 'paragraph', content: [{ type: 'text', text: 'Is this page finished?' }] },
    { type: 'dynamic', attrs: { kind: 'rule_button', settings: { rule, label: WORDS } } },
  ],
});

/** A space with a rule, and a page whose published text holds its button. */
async function pageWithButton(page: Page, name: string) {
  const space = await newSpace(page, name);
  const rule = await manualRule(page, space.id);
  const id = await publishedPage(page, space.id, name, 'x');
  const done = await page.request.post(`/api/v1/pages/${id}/publish`, {
    data: { title: name, document: buttonDoc(rule), base_version: 1 },
  });
  expect(done.ok(), await done.text()).toBeTruthy();
  return { space, rule, id };
}

async function runsOf(page: Page, rule: string) {
  const res = await page.request.get(`/api/v1/rules/${rule}/runs`);
  return ((await res.json()) as { runs: unknown[] }).runs.length;
}

const theButton = (page: Page) => page.getByRole('button', { name: WORDS });
const message = (page: Page) => page.locator('.toast-region');

test('a writer inserts the button and chooses its rule, and a click runs the rule', async ({ page }) => {
  const space = await newSpace(page, 'Button inserted');
  const rule = await manualRule(page, space.id);
  const id = await publishedPage(page, space.id, 'Button inserted', 'start');
  await page.goto(`/pages/${id}/edit`);
  await page.locator('.prose.editing').click();
  await editorSettled(page);
  await page.keyboard.press('Control+End');
  await page.keyboard.press('Enter');
  await page.keyboard.type('/rule button');
  await page
    .getByRole('listbox', { name: 'Insert' })
    .getByRole('option', { name: /^Rule button/ })
    .click();
  const block = page.locator('.prose.editing .dynamic[data-kind=rule_button]');
  await expect(block).toContainText('Choose a rule in the settings of this block.');
  await block.getByRole('button', { name: 'Settings', exact: true }).click();
  const settings = page.getByRole('dialog', { name: 'Rule button' });
  await settings.getByRole('combobox', { name: /^Rule/ }).selectOption({ label: RULE_NAME });
  await settings.getByLabel('Words on the button').fill(WORDS);
  await expect(block.getByRole('button', { name: WORDS })).toBeDisabled();
  await expect(block).toContainText(`Runs “${RULE_NAME}”`);
  await checkAccessibility(page);
  await settings.getByRole('button', { name: 'Close' }).first().click();
  await publishFromEditor(page);

  await expect(theButton(page)).toBeVisible();
  await expect(theButton(page)).toHaveAccessibleDescription(`Runs “${RULE_NAME}”`);
  await checkAccessibility(page);
  await theButton(page).click();
  await expect(message(page)).toContainText(`“${RULE_NAME}” ran.`, { timeout: 30_000 });
  // What the rule did shows without loading the page again.
  await expect(page.getByRole('link', { name: 'ready', exact: true })).toBeVisible();
  expect(await runsOf(page, rule)).toBe(1);
});

test('a double click runs the rule once, and the keyboard reaches the button', async ({ page }) => {
  const { rule, id } = await pageWithButton(page, 'Button twice');
  await page.goto(`/pages/${id}`);
  await theButton(page).dblclick();
  await expect(message(page)).toContainText('ran.', { timeout: 30_000 });
  expect(await runsOf(page, rule)).toBe(1);

  await expect(theButton(page)).toHaveAttribute('aria-disabled', 'false');
  await theButton(page).focus();
  await page.keyboard.press('Enter');
  await expect(message(page)).toContainText('The rule is running.');
  // It keeps the focus while the rule runs, so the next Tab goes on from here.
  await expect(theButton(page)).toBeFocused();
  await expect(message(page)).toContainText('ran.', { timeout: 30_000 });
  expect(await runsOf(page, rule)).toBe(2);
});

test('the message says that a rule runs only once the server took the press', async ({ page }) => {
  const { id } = await pageWithButton(page, 'Button waits');
  await page.goto(`/pages/${id}`);
  let letGo = () => {};
  const held = new Promise<void>((resolve) => (letGo = resolve));
  await page.route('**/api/v1/rules/*/run', async (route) => {
    await held;
    await route.continue();
  });
  const sent = page.waitForRequest('**/api/v1/rules/*/run');
  await theButton(page).click();
  await sent;
  await expect(theButton(page)).toHaveAttribute('aria-disabled', 'true');
  await expect(message(page)).not.toContainText('The rule is running.');
  letGo();
  await expect(message(page)).toContainText('The rule is running.');
  await expect(message(page)).toContainText('ran.', { timeout: 30_000 });
});

test('the button and the More menu run a rule on a site without https', async ({ page }) => {
  // What a browser leaves out of a page on plain http that is not on localhost.
  await page.addInitScript(() => Reflect.deleteProperty(Crypto.prototype, 'randomUUID'));
  const { rule, id } = await pageWithButton(page, 'Button on http');
  await page.goto(`/pages/${id}`);
  expect(await page.evaluate(() => 'randomUUID' in crypto)).toBe(false);
  await theButton(page).click();
  await expect(message(page)).toContainText('ran.', { timeout: 30_000 });
  expect(await runsOf(page, rule)).toBe(1);

  await page.reload();
  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: /^Run a rule/ }).click();
  await page.getByRole('menuitem', { name: RULE_NAME }).click();
  await expect(message(page)).toContainText('ran.', { timeout: 30_000 });
  expect(await runsOf(page, rule)).toBe(2);
});

test('the message says when a rule failed or could not start', async ({ page }) => {
  const { rule, id } = await pageWithButton(page, 'Button fails');
  await page.goto(`/pages/${id}`);
  await page.route('**/runs/*/outcome', (route) =>
    route.fulfill({ json: { run_id: '018f0000-0000-7000-8000-000000000001', state: 'failed' } }),
  );
  await theButton(page).click();
  await expect(message(page)).toContainText(`“${RULE_NAME}” failed.`);
  await checkAccessibility(page);

  // Switched off after the page was opened: the server refuses the press and the button goes.
  await expect(theButton(page)).toHaveAttribute('aria-disabled', 'false');
  const kept = (await (await page.request.get(`/api/v1/rules/${rule}`)).json()) as { definition: object };
  const off = await page.request.put(`/api/v1/rules/${rule}`, {
    data: { name: RULE_NAME, enabled: false, definition: kept.definition },
  });
  expect(off.ok(), await off.text()).toBeTruthy();
  await theButton(page).click();
  await expect(message(page)).toContainText('This rule is off.');
  await expect(theButton(page)).toHaveCount(0);
});

test('a reader gets the button, and nothing at all once the rule is off', async ({ page, browser }) => {
  const { space, rule, id } = await pageWithButton(page, 'Button for readers');
  const email = `${unique('reader')}@example.com`;
  const readerId = await createUser(browser, email);
  await grant(page, space.id, { type: 'user', id: readerId }, VIEWER);
  const context = await browser.newContext();
  const reader = await context.newPage();
  await login(reader, email);
  await reader.goto(`/pages/${id}`);
  await theButton(reader).click();
  await expect(message(reader)).toContainText('ran.', { timeout: 30_000 });

  await page.request.put(`/api/v1/rules/${rule}`, {
    data: {
      name: RULE_NAME,
      enabled: false,
      definition: { trigger: { kind: 'manual' }, actions: [{ type: 'add_label', label: 'ready' }] },
    },
  });
  await reader.reload();
  await expect(reader.getByText('Is this page finished?')).toBeVisible();
  await expect(reader.getByRole('button', { name: 'More actions' })).toBeVisible();
  await expect(theButton(reader)).toHaveCount(0);
  await expect(reader.locator('main')).not.toContainText(WORDS);
  await expect(reader.locator('main')).not.toContainText(RULE_NAME);
  await checkAccessibility(reader);
  await context.close();

  // The writer is told why.
  await page.goto(`/pages/${id}/edit`);
  await expect(page.locator('.dynamic[data-kind=rule_button]')).toContainText(
    'This rule is off or paused, so readers see no button.',
  );
});

test('a reader whom the rule took the page from is told so', async ({ page, browser }) => {
  const { space, id } = await pageWithButton(page, 'Button hides');
  const email = `${unique('reader')}@example.com`;
  const readerId = await createUser(browser, email);
  await grant(page, space.id, { type: 'user', id: readerId }, VIEWER);
  const context = await browser.newContext();
  const reader = await context.newPage();
  await login(reader, email);
  await reader.goto(`/pages/${id}`);
  // The page is hidden before the first question about the run, as a step of the rule would do.
  await reader.route('**/runs/*/outcome', async (route) => {
    const me = (await (await page.request.get('/api/v1/me')).json()) as { user: { id: string } };
    const hidden = await page.request.put(`/api/v1/pages/${id}/restrictions`, {
      data: { kind: 'view', subjects: [{ type: 'user', id: me.user.id }] },
    });
    expect(hidden.ok(), await hidden.text()).toBeTruthy();
    await route.continue();
  });
  await theButton(reader).click();
  await expect(message(reader)).toContainText(
    `“${RULE_NAME}” ran, and you can no longer see this page or its result.`,
  );
  await context.close();
});

test('text shown on another page and a printed page have no button', async ({ page }) => {
  const { space, id } = await pageWithButton(page, 'Button elsewhere');
  const other = await publishedPage(page, space.id, 'Around it', 'x');
  const done = await page.request.post(`/api/v1/pages/${other}/publish`, {
    data: {
      title: 'Around it',
      document: {
        type: 'doc',
        content: [{ type: 'dynamic', attrs: { kind: 'embedded_page', settings: { page: id } } }],
      },
      base_version: 1,
    },
  });
  expect(done.ok(), await done.text()).toBeTruthy();
  await page.goto(`/pages/${other}`);
  await expect(page.getByText('Is this page finished?')).toBeVisible();
  await expect(theButton(page)).toHaveCount(0);

  await page.goto(`/pages/${id}`);
  await expect(theButton(page)).toBeVisible();
  await page.emulateMedia({ media: 'print' });
  await expect(theButton(page)).toBeHidden();
});
