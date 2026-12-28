// SPDX-License-Identifier: Apache-2.0
// A form that stays open while it is saved keeps what a person types in the meantime. The answers
// come from here, so no other test meets a setting that this file stored.
import type { Locator, Page } from '@playwright/test';
import { createUser, expect, login, test, unique } from './helpers';

/** The words in a note of the contact page or of the header and footer. */
const note = (text: string) => ({
  type: 'doc',
  content: [{ type: 'paragraph', content: [{ type: 'text', text }] }],
});

interface HeldSave {
  /** The bodies that arrived. */
  sent: Record<string, unknown>[];
  /** Answers the save that waits, and those after it. */
  store: () => void;
}

/**
 * Answers for the server at one address. Each save waits until `store`. `before` is what is stored at
 * first, over what the server really gives; `after` makes what is stored of a body.
 */
async function holdSaves(
  page: Page,
  address: string,
  before: object,
  after: (body: Record<string, unknown>) => object = (body) => body,
): Promise<HeldSave> {
  let stored = before;
  let store = () => {};
  const held = new Promise<void>((resolve) => (store = resolve));
  const sent: Record<string, unknown>[] = [];
  await page.route(`**/api/v1${address}`, async (route) => {
    if (route.request().method() !== 'GET') {
      const body = route.request().postDataJSON() as Record<string, unknown>;
      sent.push(body);
      await held;
      stored = { ...stored, ...after(body) };
    }
    const real = route.request().method() === 'GET' ? await route.fetch() : null;
    const base = real?.ok() ? ((await real.json()) as object) : {};
    await route.fulfill({ status: 200, json: { ...base, ...stored } });
  });
  return { sent, store: () => store() };
}

/** Turns an experimental part on for this page alone. */
async function turnOn(page: Page, part: string) {
  await page.route('**/api/v1/system/capabilities', async (route) => {
    const response = await route.fetch();
    const all = (await response.json()) as object;
    await route.fulfill({ response, json: { ...all, [part]: true } });
  });
}

/** Saves `first`, types `second` while that save is on its way, and looks what stays. */
async function typeWhileSaving(
  form: Locator,
  save: HeldSave,
  saved: () => Promise<void>,
  second: () => Promise<void>,
) {
  const button = form.getByRole('button', { name: 'Save', exact: true });
  await button.click();
  await expect.poll(() => save.sent.length).toBe(1);
  await second();
  const asked = form.page().waitForResponse((r) => r.request().method() !== 'GET' && r.ok());
  save.store();
  await asked;
  await saved();
  await expect(button).toBeEnabled();
  await button.click();
  await expect.poll(() => save.sent.length).toBe(2);
}

// Only a system administrator changes what the instance connects to.
test.beforeEach(async ({ page, browser }) => {
  const email = `${unique('typist')}@example.com`;
  await createUser(browser, email, 'member', ['use_product', 'administrator', 'system_administrator']);
  await login(page, email);
});

test('the contact page keeps a message and a switch that changed during a save', async ({ page }) => {
  const save = await holdSaves(page, '/admin/contact', { message: note('Desk'), form_enabled: true });
  await page.goto('/admin/settings');
  const form = page.locator('form').filter({ has: page.getByRole('heading', { name: 'Contact page' }) });
  const message = form.getByRole('textbox', { name: 'Message from the administrators' });
  const shown = form.getByLabel('Show a contact form');
  await message.click();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.type(' one');
  await typeWhileSaving(
    form,
    save,
    async () => {
      await expect(message).toHaveText('Desk one two');
      await expect(shown).not.toBeChecked();
    },
    async () => {
      await message.click();
      await page.keyboard.press('ControlOrMeta+End');
      await page.keyboard.type(' two');
      await shown.uncheck();
    },
  );
  expect(save.sent[1]).toMatchObject({ message: note('Desk one two'), form_enabled: false });
});

test('the header and footer keep a footer that is typed during a save of the header', async ({ page }) => {
  await turnOn(page, 'header_footer');
  const save = await holdSaves(page, '/admin/header-footer', {
    header: note('Internal'),
    footer: null,
    changed_at: null,
    changed_by: null,
    limits: { characters: 300, paragraphs: 3, links: 5, statuses: 5, bytes: 16384 },
  });
  await page.goto('/admin/header-footer');
  const form = page.locator('form.settings-unit');
  const header = form.getByRole('textbox', { name: 'Header' });
  const footer = form.getByRole('textbox', { name: 'Footer' });
  await header.click();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.type(' only');
  await typeWhileSaving(
    form,
    save,
    async () => {
      await expect(footer).toHaveText('Ask the desk');
      await expect(header).toHaveText('Internal only');
    },
    async () => {
      await footer.click();
      await page.keyboard.type('Ask the desk');
    },
  );
  expect(save.sent[1]).toMatchObject({ header: note('Internal only'), footer: note('Ask the desk') });
});

test('the general settings keep a limit that is typed during a save of another one', async ({ page }) => {
  const save = await holdSaves(page, '/admin/settings', { trash_retention_days: 30, max_upload_mib: 100 });
  await page.goto('/admin/settings');
  const form = page.locator('form').filter({ has: page.getByRole('heading', { name: 'Trash and files' }) });
  const days = form.getByLabel('Keep deleted items for (days)');
  const size = form.getByLabel('Maximum upload size (MiB)');
  await days.fill('41');
  await typeWhileSaving(
    form,
    save,
    async () => {
      await expect(form.getByText('Saved.')).toBeVisible();
      await expect(size).toHaveValue('77');
      await expect(days).toHaveValue('41');
    },
    () => size.fill('77'),
  );
  expect(save.sent[1]).toMatchObject({ trash_retention_days: 41, max_upload_mib: 77 });
});

test('the export settings keep a limit that is typed during a save of another one', async ({ page }) => {
  const limits = {
    max_export_mib: 100,
    max_import_mib: 100,
    public_sites_enabled: false,
    public_links_enabled: false,
  };
  const save = await holdSaves(page, '/admin/export-policy', { rules: [], limits });
  await page.goto('/admin/export');
  const form = page.locator('form').filter({ has: page.getByLabel('Largest export (MiB)') });
  const largestExport = form.getByLabel('Largest export (MiB)');
  const largestImport = form.getByLabel('Largest import (MiB)');
  await largestExport.fill('41');
  await typeWhileSaving(
    form,
    save,
    async () => {
      await page.waitForLoadState('networkidle');
      await expect(largestImport).toHaveValue('77');
      await expect(largestExport).toHaveValue('41');
    },
    () => largestImport.fill('77'),
  );
  expect(save.sent[1]).toMatchObject({ limits: { ...limits, max_export_mib: 41, max_import_mib: 77 } });
});

test('the notification settings keep a time that is chosen during a save', async ({ page }) => {
  const save = await holdSaves(page, '/me/notification-settings', { quiet_start: '', quiet_end: '' });
  await page.goto('/me/notifications');
  const form = page.locator('form').filter({ has: page.getByRole('heading', { name: 'Quiet hours' }) });
  const from = form.getByLabel('From', { exact: true });
  const until = form.getByLabel('Until', { exact: true });
  await from.fill('21:00');
  await typeWhileSaving(
    form,
    save,
    async () => {
      await page.waitForLoadState('networkidle');
      await expect(until).toHaveValue('07:00');
      await expect(from).toHaveValue('21:00');
    },
    () => until.fill('07:00'),
  );
  expect(save.sent[1]).toMatchObject({ quiet_start: '21:00', quiet_end: '07:00' });
});

/** The connection to an AI as it is stored after a save. */
const storedAI = (body: Record<string, unknown>) => ({
  connection: { ...body, id: 'a1b2c3d4-0000-4000-8000-000000000129', key_set: false, enabled: false },
  key_locked: null,
});

test('the form that connects an AI keeps what is typed while it is connected', async ({ page }) => {
  await turnOn(page, 'ai');
  const save = await holdSaves(
    page,
    '/admin/ai-connection',
    { connection: null, key_locked: null },
    storedAI,
  );
  await page.goto('/admin/ai-model');
  await page.getByRole('button', { name: 'Connect an AI' }).click();
  const form = page.locator('form').filter({ has: page.getByLabel(/^Model/) });
  await form.getByLabel(/^Name/).fill('Helper');
  await form.getByLabel(/^Address/).fill('https://ai.example.com/v1');
  await form.getByLabel(/^Model/).fill('example');
  await form.getByLabel(/^Code from/).fill('123456');
  await form.getByRole('button', { name: 'Connect an AI' }).click();
  await expect.poll(() => save.sent.length).toBe(1);
  await form.getByLabel(/^Model/).fill('example-large');
  save.store();
  await expect(page.getByRole('heading', { name: 'The AI model', level: 2, exact: true })).toBeVisible();
  await expect(form.getByLabel(/^Model/)).toHaveValue('example-large');
  await expect(form.getByLabel(/^Name/)).toHaveValue('Helper');
  await expect(form.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();
});

test('the form of the tool connections keeps what is typed while the connection is added', async ({
  page,
}) => {
  await turnOn(page, 'nextcloud');
  let connections: object[] = [];
  let store = () => {};
  const held = new Promise<void>((resolve) => (store = resolve));
  let asked = 0;
  await page.route('**/api/v1/admin/tool-connections', async (route) => {
    if (route.request().method() === 'GET') {
      return route.fulfill({ json: { connections, redirect_address: 'https://wiki.example.com/callback' } });
    }
    asked += 1;
    await held;
    const stored = {
      ...(route.request().postDataJSON() as object),
      id: 'a1b2c3d4-0000-4000-8000-000000000128',
      kind: 'nextcloud',
      client_secret_set: true,
      client_secret_locked: null,
      status: 'not_checked',
      version: '',
      checked_at: null,
      linked_accounts: 0,
    };
    connections = [stored];
    return route.fulfill({ status: 201, json: stored });
  });
  await page.goto('/admin/connections');
  const form = page.locator('form').filter({ has: page.getByLabel(/^Client ID/) });
  const name = form.getByLabel(/^Name/);
  const address = form.getByLabel(/^Address/);
  await address.fill('https://cloud.example.com');
  await form.getByLabel(/^Client ID/).fill('kenwerk');
  await form.getByLabel(/^Code from/).fill('123456');
  await form.getByRole('button', { name: 'Add the connection' }).click();
  await expect.poll(() => asked).toBe(1);
  await name.fill('Company files');
  store();
  await expect(page.getByRole('heading', { name: 'The Nextcloud', level: 2 })).toBeVisible();
  await expect(name).toHaveValue('Company files');
  await expect(address).toHaveValue('https://cloud.example.com');
  await expect(form.getByRole('button', { name: 'Save', exact: true })).toBeEnabled();
});

test('the form of connections shows the answer of a save and keeps what is typed during it', async ({
  page,
}) => {
  // This form takes over the answer of the save and does not ask again.
  const part = { source: 'none', locked: null };
  const connections = {
    identity_provider: {
      issuer: '',
      client_id: '',
      client_secret_set: false,
      display_name: '',
      auto_create: false,
      allow_unverified_email: false,
      groups_claim: '',
      ...part,
    },
    pdf: { url: '', password_set: false, ...part },
    office: { converter: 'gotenberg', url: '', password_set: false, ...part },
    drawing: { url: '', ...part },
    metrics: { token_set: false, ...part },
    updated_at: null,
  };
  let reads = 0;
  let sent = 0;
  let store = () => {};
  const held = new Promise<void>((resolve) => (store = resolve));
  await page.route('**/api/v1/admin/connections', (route) => {
    reads += 1;
    return route.fulfill({ json: connections });
  });
  await page.route('**/api/v1/admin/connections/pdf', async (route) => {
    sent += 1;
    await held;
    // The server stores the address without the slash at its end.
    return route.fulfill({
      json: { ...connections, pdf: { url: 'http://pdf:3000', password_set: true, ...part } },
    });
  });
  await page.goto('/admin/settings');
  const form = page
    .locator('section')
    .filter({ has: page.getByRole('heading', { name: 'PDF helper', level: 2 }) });
  const address = form.getByLabel(/^Address/);
  await address.fill('http://pdf:3000/');
  await form.getByLabel(/^Code from/).fill('123456');
  const readsBefore = reads;
  await form.getByRole('button', { name: 'Save', exact: true }).click();
  await expect.poll(() => sent).toBe(1);
  await address.fill('http://pdf:4000');
  store();
  await expect(form.getByText('Saved.')).toBeVisible();
  await expect(address).toHaveValue('http://pdf:4000');
  await form.getByRole('button', { name: 'Reset changes' }).click();
  await expect(address).toHaveValue('http://pdf:3000');
  expect(reads).toBe(readsBefore);
});
