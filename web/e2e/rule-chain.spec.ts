// SPDX-License-Identifier: Apache-2.0
// Rules as a chain of cards, in a real browser (spec 091): built from the keyboard, moved without
// dragging, every change said aloud, and the rules of who holds a rule kept (specs 092, 093).
import type { Browser, Page } from '@playwright/test';
import {
  ADMIN,
  checkAccessibility,
  createUser,
  expect,
  grant,
  idleOut,
  login,
  newSpace,
  PASSWORD,
  publishedPage,
  shortSession,
  signInAgainAndMove,
  test,
  unique,
} from './helpers';
import { card, makeRule, said, threeActions, type Definition } from './rule-chain-helpers';

const MANAGER = ['space.view', 'space.automation'];

async function asPerson(browser: Browser, email: string): Promise<Page> {
  const context = await browser.newContext({ baseURL: 'http://localhost:8080' });
  const page = await context.newPage();
  await login(page, email, PASSWORD);
  return page;
}

test.describe('rules as a chain of cards', () => {
  test('a new rule is built from the keyboard, saved off while it needs input, and then on', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Chain');
    await page.goto(`/spaces/${space.key}/settings/automation`);
    await page.getByRole('button', { name: 'Create rule', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/spaces/${space.key}/settings/automation/new$`));

    // The trigger's placeholder is selected, and the list of triggers has the focus.
    const heading = page.getByRole('heading', { name: 'When does this rule run?' });
    await expect(heading).toBeFocused();
    const save = page.getByRole('button', { name: 'Save and switch on' });
    await expect(save).toHaveAttribute('aria-disabled', 'true');
    await checkAccessibility(page);

    // Search narrows the list; choosing a trigger makes saving possible.
    await page.getByRole('searchbox', { name: 'Search the triggers' }).fill('publ');
    await expect(page.getByRole('button', { name: 'Page edited' })).toHaveCount(0);
    await page.getByRole('button', { name: 'Page published', exact: true }).click();
    await expect(save).not.toHaveAttribute('aria-disabled', 'true');

    // The add button opens its menu from the keyboard.
    await page.getByRole('button', { name: 'Add a step after step 1' }).focus();
    await page.keyboard.press('Enter');
    await page.getByRole('menuitem', { name: 'Condition' }).focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('heading', { name: 'What does this condition check?' })).toBeFocused();
    await expect(page.getByRole('button', { name: 'Add a step', exact: true })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    await page.getByRole('button', { name: 'Has the label' }).click();

    // A value left missing shows beside its field and on the card.
    await page.getByRole('button', { name: 'Next' }).click();
    await expect(card(page, /^If: Has the label.*1 problem/)).toBeVisible();

    await page.getByRole('button', { name: 'Add a step after step 2' }).click();
    await page.getByRole('menuitem', { name: 'Action' }).click();
    await page.getByRole('button', { name: 'Notify' }).click();
    await page.getByLabel('For * (required)').selectOption('owner');
    const text = page.getByRole('textbox', { name: 'Text * (required)' });
    await text.fill('See ');
    await page.getByRole('button', { name: 'Put a value into Text' }).click();
    // The card names its field, searches, groups under what gives the values, and filters by kind.
    const values = page.getByRole('region', { name: 'Put a value into Text' });
    const search = values.getByRole('searchbox', { name: 'Search the values' });
    await expect(search).toBeFocused();
    await expect(values.getByRole('group', { name: 'When: Page published' })).toBeVisible();
    await expect(values.getByRole('group', { name: 'This rule' })).toBeVisible();
    await checkAccessibility(page);
    await search.fill('owner');
    await expect(values.getByRole('button', { name: /The title of the page/ })).toHaveCount(0);
    await expect(values.getByRole('button', { name: /The owner of the page/ })).toBeVisible();
    await search.fill('');
    await values.getByRole('button', { name: 'Space', exact: true }).click();
    await expect(values.getByRole('button', { name: /The name of the space/ })).toBeVisible();
    await expect(values.getByRole('button', { name: /The title of the page/ })).toHaveCount(0);
    await values.getByRole('button', { name: 'All', exact: true }).click();
    // Escape closes the card and keeps the focus at its button.
    await page.keyboard.press('Escape');
    await expect(values).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Put a value into Text' })).toBeFocused();
    await page.getByRole('button', { name: 'Put a value into Text' }).click();
    await values.getByRole('button', { name: /The title of the page/ }).click();
    await expect(text).toHaveValue('See {page.title}');
    await expect(text).toBeFocused();
    await expect(said(page)).toHaveText('The title of the page was put into Text.');

    // A value that does not exist is a problem beside its field, never a silent blank.
    await text.fill('See {page.titel}');
    await expect(page.getByText('The value {page.titel} does not exist.')).toBeVisible();
    await expect(card(page, /^Then: Notify.*1 problem/)).toBeVisible();
    await text.fill('See {page.title}');
    await expect(page.getByText('The value {page.titel} does not exist.')).toHaveCount(0);

    // Escape in the panel gives the focus back to the card.
    await page.keyboard.press('Escape');
    await expect(card(page, /^Then: Notify/)).toBeFocused();

    // Saving while a step needs input saves the rule off, and says why.
    await save.click();
    await expect(page).toHaveURL(/\/rules\/[0-9a-f-]+$/);
    await expect(page.getByText(/Saved, but off: 1 step needs input/)).toBeVisible();
    await card(page, /^If: Has the label/).click();
    await page.getByRole('textbox', { name: 'Label * (required)' }).fill('release');
    await expect(card(page, /^If: Has the label\W+If the page has the label release$/)).toBeVisible();
    await page.getByRole('button', { name: 'Save and switch on' }).click();
    await expect(page.getByText('On, Saved')).toBeVisible();
    await checkAccessibility(page);

    // A reload shows the same chain.
    await page.reload();
    await expect(card(page, /^When: Page published/)).toBeVisible();
    await expect(card(page, /^If: Has the label\W+If the page has the label release$/)).toBeVisible();
    await expect(card(page, /^Then: Notify\W+Tells the owner: See \{page.title\}$/)).toBeVisible();
  });

  test('steps move by their buttons and by Alt with the arrow keys, and say where they went', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Moves');
    const id = await makeRule(page, space.id, 'Three labels', threeActions);
    await page.goto(`/rules/${id}`);
    const two = card(page, /Adds the label two/);
    await two.focus();
    await page.keyboard.press('Alt+ArrowDown');
    await expect(said(page)).toHaveText('Add a label moved to place 3 of 3');
    await expect(card(page, /Adds the label two/)).toBeFocused();
    const order = await page.locator('.step-card').evaluateAll((all) => all.map((c) => c.textContent));
    expect(order.map((name) => name?.match(/label (\w+)$/)?.[1] ?? '')).toEqual(['', 'one', 'three', 'two']);

    // The last step cannot go further down: its button says so by being unavailable.
    await card(page, /Adds the label two/).click();
    await expect(page.getByRole('button', { name: 'Move down' })).toBeDisabled();
    await page.getByRole('button', { name: 'Move up' }).click();
    await expect(said(page)).toHaveText('Add a label moved to place 2 of 3');
  });

  test('a step is copied, and removed with Undo; the trigger has no Remove', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Copies');
    const id = await makeRule(page, space.id, 'Copy me', threeActions);
    await page.goto(`/rules/${id}`);
    await card(page, /^When/).click();
    await expect(page.getByRole('button', { name: 'Remove this step' })).toHaveCount(0);
    await card(page, /Adds the label one/).click();
    await page.getByRole('button', { name: 'Copy this step' }).click();
    await expect(card(page, /Adds the label one/)).toHaveCount(2);
    await page.getByRole('button', { name: 'Remove this step' }).click();
    await expect(card(page, /Adds the label one/)).toHaveCount(1);
    // The toast's own button; the header's two buttons are "Undo the last change" and "Redo the change".
    await page.getByRole('button', { name: 'Undo', exact: true }).click();
    await expect(card(page, /Adds the label one/)).toHaveCount(2);
    await expect(page.getByText('Changes not saved')).toBeVisible();
  });

  test('a page step under a schedule warns that it may not fit', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Fit');
    const id = await makeRule(page, space.id, 'Weekly label', {
      trigger: { kind: 'schedule', every: 'weekly', at: '09:00' },
      actions: [{ type: 'add_label', label: 'stale' }],
    });
    await page.goto(`/rules/${id}`);
    const step = card(page, /^Then: Add a label.*1 problem/);
    await expect(step).toBeVisible();
    await step.click();
    await expect(page.getByText('This step may not fit its trigger')).toBeVisible();
    await expect(page.getByText('Or choose a trigger that gives a page.')).toBeVisible();
    await checkAccessibility(page);
  });

  test('a page step under a schedule goes inside a For each step over the space in one step, and back', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Sweep fix');
    const id = await makeRule(page, space.id, 'Weekly sweep', {
      trigger: { kind: 'schedule', every: 'weekly', at: '09:00' },
      actions: [{ type: 'add_label', label: 'stale' }],
    });
    await page.goto(`/rules/${id}`);
    await card(page, /^Then: Add a label.*1 problem/).click();
    await page.getByRole('button', { name: 'Run this for each page of the space' }).click();
    await expect(card(page, /^For each: /)).toBeVisible();
    await expect(
      card(page, /^Inside the For each step\. Then: Add a label\W+Adds the label stale$/),
    ).toBeVisible();
    await expect(page.getByText('This step may not fit its trigger')).toHaveCount(0);
    await page.getByRole('button', { name: 'Undo the last change' }).click();
    await expect(card(page, /^Then: Add a label.*1 problem/)).toBeVisible();
    await expect(page.locator('.arm-head')).toHaveCount(0);
  });

  test('More exports and deletes after asking, and the Runs tab tests', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'More');
    const id = await makeRule(page, space.id, 'Exported', threeActions);
    await page.goto(`/rules/${id}`);
    const more = page.getByRole('button', { name: 'More', exact: true });
    await more.click();
    const download = page.waitForEvent('download');
    await page.getByRole('menuitem', { name: 'Export' }).click();
    const file = await download;
    const saved = JSON.parse(
      await (await file.createReadStream()).toArray().then((c) => Buffer.concat(c).toString()),
    ) as {
      definition: Definition;
    };
    expect(saved.definition.actions).toHaveLength(3);
    // Test this rule and the run log moved to the Runs tab (spec 121, D10): the header's More has neither.
    await more.click();
    await expect(page.getByRole('menuitem', { name: 'Test this rule' })).toHaveCount(0);
    await expect(page.getByRole('menuitem', { name: 'Run log' })).toHaveCount(0);
    await page.keyboard.press('Escape');
    await page.getByRole('tab', { name: 'Runs' }).click();
    await page.getByRole('button', { name: 'More', exact: true }).last().click();
    await page.getByRole('menuitem', { name: 'Test this rule' }).click();
    await expect(page.getByRole('dialog', { name: 'Test this rule' })).toBeVisible();
    await page.keyboard.press('Escape');
    await page.getByRole('tab', { name: 'Rule' }).click();
    await more.click();
    await page.getByRole('menuitem', { name: 'Delete' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
    await expect(page).toHaveURL(new RegExp(`/spaces/${space.key}/settings/automation$`));
    expect((await page.request.get(`/api/v1/rules/${id}`)).status()).toBe(404);
  });

  test('calls to other systems are grouped as Webhooks, and the holder replaces the signing secret', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Calls');
    await page.goto(`/spaces/${space.key}/settings/automation/new`);
    await expect(page.getByRole('heading', { name: 'When does this rule run?' })).toBeFocused();
    const webhooks = page.getByRole('region', { name: 'Webhooks' });
    await expect(webhooks.getByRole('button', { name: 'Incoming webhook' })).toBeVisible();
    await expect(
      page.getByRole('region', { name: 'The rule engine' }).getByRole('button', { name: 'Incoming webhook' }),
    ).toHaveCount(0);
    await page
      .getByRole('region', { name: 'Kenwerk' })
      .getByRole('button', { name: 'Page published', exact: true })
      .click();

    await page.getByRole('button', { name: 'Add a step after step 1' }).click();
    await page.getByRole('menuitem', { name: 'Action' }).click();
    await expect(webhooks.getByRole('button', { name: 'Call a webhook' })).toBeVisible();
    await expect(webhooks.getByRole('button', { name: 'Post to a chat' })).toBeVisible();
    await expect(
      page.getByRole('region', { name: 'Kenwerk' }).getByRole('button', { name: 'Call a webhook' }),
    ).toHaveCount(0);
    await checkAccessibility(page);

    // A saved rule that makes calls has a secret its holder replaces, and sees once, in its Settings.
    const id = await makeRule(page, space.id, 'Calls out', {
      trigger: { kind: 'page.published' },
      actions: [{ type: 'webhook', address: 'https://hooks.example.com/x', body: '{}' }],
    });
    await page.goto(`/rules/${id}`);
    await expect(page.getByRole('button', { name: 'Replace', exact: true })).toHaveCount(0);
    await page.goto(`/rules/${id}/settings`);
    await page.getByRole('button', { name: 'Replace', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'The signing secret of this rule' });
    await expect(dialog.locator('code')).toHaveText(/^whsec_[A-Za-z0-9+/_-]{40,}=*$/);
    await checkAccessibility(page);
    // The dialog has a Close icon and a Close button; the button is the one that says it in words.
    await dialog.locator('button.primary', { hasText: 'Close' }).click();
    await expect(dialog).toHaveCount(0);
  });

  test('leaving with changes asks first', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Leave');
    const id = await makeRule(page, space.id, 'Unsaved', threeActions);
    await page.goto(`/rules/${id}`);
    await page.getByLabel('Name * (required)').fill('Renamed');
    await page.getByRole('button', { name: 'Back to the rules' }).click();
    await expect(page.getByRole('dialog', { name: 'Leave without saving?' })).toBeVisible();
    await page.getByRole('button', { name: 'Cancel' }).click();
    await expect(page).toHaveURL(new RegExp(`/rules/${id}$`));
    await page.getByRole('button', { name: 'Back to the rules' }).click();
    await page.getByRole('button', { name: 'Leave without saving' }).click();
    await expect(page).toHaveURL(new RegExp(`/spaces/${space.key}/settings/automation$`));
  });

  test('Back in the browser asks first as well, and a yes leaves no step to the rule behind', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Back');
    const id = await makeRule(page, space.id, 'Unsaved', threeActions);
    await page.goto(`/spaces/${space.key}/settings/automation`);
    await page.getByRole('link', { name: 'Unsaved', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/rules/${id}$`));
    const name = page.getByLabel('Name * (required)');
    await name.fill('Renamed');
    const steps = await page.evaluate(() => window.history.length);
    await page.evaluate(() => window.history.back());
    await expect(page.getByRole('dialog', { name: 'Leave without saving?' })).toBeVisible();
    await page.getByRole('button', { name: 'Cancel' }).click();
    await expect(page).toHaveURL(new RegExp(`/rules/${id}$`));
    await expect(name).toHaveValue('Renamed');
    await page.evaluate(() => window.history.back());
    await page.getByRole('button', { name: 'Leave without saving' }).click();
    await expect(page).toHaveURL(new RegExp(`/spaces/${space.key}/settings/automation$`));
    expect(await page.evaluate(() => window.history.length)).toBe(steps);
  });

  for (const [end, leave] of Object.entries({
    'Log out': async (page: Page) => {
      await page.getByRole('button', { name: 'Account' }).click();
      await page.getByRole('menuitem', { name: 'Log out' }).click();
    },
    'Log out after another tab did': async (page: Page) => {
      await page.getByRole('button', { name: 'Account' }).click();
      await page.context().clearCookies();
      await page.getByRole('menuitem', { name: 'Log out' }).click();
    },
    'the end from idleness': idleOut,
    'a refusal of the server': async (page: Page) => {
      // The account menu asks again who the person is, once the last answer is old.
      await page.clock.fastForward(10_000);
      await page.context().clearCookies();
      await page.getByRole('button', { name: 'Account' }).click();
    },
  })) {
    test(`${end} goes to the login screen, also with changes that are not saved`, async ({ page }) => {
      await login(page, ADMIN.email, ADMIN.password);
      const space = await newSpace(page, 'End');
      const id = await makeRule(page, space.id, 'Unsaved', threeActions);
      await shortSession(page);
      await page.goto(`/rules/${id}`);
      await page.getByLabel('Name * (required)').fill('Renamed');
      await leave(page);
      await signInAgainAndMove(page);
    });
  }

  test('someone who does not hold a rule takes it over only after asking, and cannot make its address', async ({
    browser,
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Held');
    const email = `${unique('keeper')}@example.com`;
    const keeperId = await createUser(browser, email);
    await grant(page, space.id, { type: 'user', id: keeperId }, MANAGER);
    const id = await makeRule(page, space.id, 'From outside', {
      trigger: { kind: 'incoming' },
      actions: [{ type: 'find_pages' }, { type: 'add_label', label: 'x' }],
    });
    const keeper = await asPerson(browser, email);
    await keeper.goto(`/rules/${id}`);
    await expect(keeper.getByText(/This rule acts as .*to change it, take it over/)).toBeVisible();
    // The incoming address is a setting of the rule, on its Settings tab (spec 121, PLT-171).
    await keeper.getByRole('tab', { name: 'Settings' }).click();
    await expect(keeper.getByText('Only the person this rule acts as can make its address.')).toBeVisible();
    await expect(keeper.getByRole('button', { name: /Make/ })).toHaveCount(0);
    await keeper.getByRole('tab', { name: 'Rule' }).click();
    await keeper.getByLabel('Name * (required)').fill('Mine now');
    await keeper.getByRole('button', { name: 'Save and switch on' }).click();
    const dialog = keeper.getByRole('dialog', { name: 'Take over this rule?' });
    await expect(dialog).toBeVisible();
    // The reason is needed (PLT-083): the button waits for it.
    await expect(dialog.getByRole('button', { name: 'Take over and save' })).toBeDisabled();
    await dialog.getByRole('textbox').fill('The owner is away');
    await dialog.getByRole('button', { name: 'Take over and save' }).click();
    // A take-over always starts off (spec 092, D3).
    await expect(keeper.getByText('Off, Saved')).toBeVisible();
    const rule = (await (await keeper.request.get(`/api/v1/rules/${id}`)).json()) as {
      account_id: string;
      enabled: boolean;
      you_hold: boolean;
    };
    expect(rule).toMatchObject({ account_id: keeperId, enabled: false, you_hold: true });
    await keeper.context().close();
  });

  test('a manager changes a rule whose holder let managers change it, and it stays off with the holder (PLT-082)', async ({
    browser,
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Open');
    const email = `${unique('keeper')}@example.com`;
    const keeperId = await createUser(browser, email);
    await grant(page, space.id, { type: 'user', id: keeperId }, MANAGER);
    const made = await page.request.post(`/api/v1/spaces/${space.id}/rules`, {
      data: {
        name: 'Open to managers',
        enabled: false,
        who_may_change: 'managers',
        definition: {
          trigger: { kind: 'incoming' },
          actions: [{ type: 'find_pages' }, { type: 'add_label', label: 'x' }],
        },
      },
    });
    expect(made.status(), await made.text()).toBe(201);
    const id = ((await made.json()) as { id: string }).id;
    const keeper = await asPerson(browser, email);
    await keeper.goto(`/rules/${id}/settings`);
    await expect(
      keeper.getByText(/This rule acts as .*let everyone who manages automation change it/),
    ).toBeVisible();
    // The holder's choices are shown but not offered to someone else.
    await expect(keeper.getByRole('radio', { name: /Only its owner/ })).toBeDisabled();
    await keeper.getByLabel('Description').fill('Kept tidy by a manager');
    await keeper.getByRole('tab', { name: 'Rule' }).click();
    await keeper.getByRole('button', { name: 'Save and switch on' }).click();
    await expect(keeper.getByText('Off, Saved')).toBeVisible();
    const rule = (await (await keeper.request.get(`/api/v1/rules/${id}`)).json()) as {
      description: string;
      account_id: string;
      enabled: boolean;
      you_hold: boolean;
      you_may_change: boolean;
    };
    expect(rule).toMatchObject({
      description: 'Kept tidy by a manager',
      enabled: false,
      you_hold: false,
      you_may_change: true,
    });
    expect(rule.account_id).not.toBe(keeperId);
    await keeper.context().close();
  });

  test('a rule someone else changed goes on only after its holder looked at its steps (PLT-082)', async ({
    browser,
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Looked at');
    const email = `${unique('keeper')}@example.com`;
    const keeperId = await createUser(browser, email);
    await grant(page, space.id, { type: 'user', id: keeperId }, MANAGER);
    const made = await page.request.post(`/api/v1/spaces/${space.id}/rules`, {
      data: {
        name: 'Tidy by hand',
        enabled: false,
        who_may_change: 'managers',
        definition: { trigger: { kind: 'manual' }, actions: [{ type: 'add_label', label: 'x' }] },
      },
    });
    expect(made.status(), await made.text()).toBe(201);
    const id = ((await made.json()) as { id: string }).id;
    const keeper = await asPerson(browser, email);
    const changed = await keeper.request.put(`/api/v1/rules/${id}`, {
      data: {
        name: 'Tidy by hand',
        enabled: false,
        definition: {
          trigger: { kind: 'manual' },
          actions: [
            { type: 'add_label', label: 'x' },
            { type: 'rename', title: 'Seen: {page.title}' },
          ],
        },
      },
    });
    expect(changed.status(), await changed.text()).toBe(200);
    await keeper.context().close();

    // The holder is asked to look at every step, not only at the one that is dangerous.
    await page.goto(`/rules/${id}`);
    await page.getByRole('button', { name: 'Save and switch on' }).click();
    const dialog = page.getByRole('dialog', { name: 'Switch on Tidy by hand?' });
    await expect(dialog.getByText('Someone else changed this rule')).toBeVisible();
    await expect(dialog.getByText('Step 2: Rename the page')).toBeVisible();
    await checkAccessibility(page);
    const ruleNow = async () =>
      (await (await page.request.get(`/api/v1/rules/${id}`)).json()) as {
        enabled: boolean;
        changed_by_other_at: string | null;
      };
    expect((await ruleNow()).enabled).toBe(false);

    await dialog.getByRole('button', { name: /^I have looked at the steps/ }).click();
    await expect(page.getByText('On, Saved')).toBeVisible();
    expect(await ruleNow()).toMatchObject({ enabled: true, changed_by_other_at: null });
  });

  test('a card never names a page its viewer may not see', async ({ browser, page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Secrets');
    const secret = await publishedPage(page, space.id, 'Salaries next year', 'x');
    const me = (await (await page.request.get('/api/v1/me')).json()) as { user: { id: string } };
    const restricted = await page.request.put(`/api/v1/pages/${secret}/restrictions`, {
      data: { kind: 'view', subjects: [{ type: 'user', id: me.user.id }] },
    });
    expect(restricted.ok(), await restricted.text()).toBeTruthy();
    const email = `${unique('keeper')}@example.com`;
    const keeperId = await createUser(browser, email);
    await grant(page, space.id, { type: 'user', id: keeperId }, MANAGER);
    const id = await makeRule(page, space.id, 'Below the secret', {
      trigger: { kind: 'page.published' },
      conditions: { kind: 'below_page', value: secret },
      actions: [{ type: 'add_label', label: 'x' }],
    });
    await page.goto(`/rules/${id}`);
    await expect(card(page, /If the page is below Salaries next year/)).toBeVisible();
    const keeper = await asPerson(browser, email);
    await keeper.goto(`/rules/${id}`);
    await expect(card(keeper, /If the page is below a page you cannot see/)).toBeVisible();
    await expect(keeper.getByText('Salaries next year')).toHaveCount(0);
    await keeper.context().close();
  });

  test('a member who may not manage rules does not see one', async ({ browser, page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Closed');
    const email = `${unique('member')}@example.com`;
    const memberId = await createUser(browser, email);
    await grant(page, space.id, { type: 'user', id: memberId }, ['space.view']);
    const id = await makeRule(page, space.id, 'Hidden rule', threeActions);
    const member = await asPerson(browser, email);
    await member.goto(`/rules/${id}`);
    await expect(member.getByText(/does not exist, or you cannot see it/)).toBeVisible();
    await expect(member.getByText('Hidden rule')).toHaveCount(0);
    await member.context().close();
  });

  test('a rule with a dangerous step is switched on only after its holder tried it and confirmed', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Danger');
    const title = unique('Archive me');
    await publishedPage(page, space.id, title, 'x');
    const id = await makeRule(page, space.id, 'Archive by hand', {
      trigger: { kind: 'manual' },
      actions: [{ type: 'add_label', label: 'old' }, { type: 'archive' }],
    });
    await page.goto(`/rules/${id}`);

    // The dangerous step says so in words on its card, and its panel says why it matters.
    await expect(card(page, /^Then: Archive the page.*Dangerous/)).toBeVisible();
    await expect(card(page, /^Then: Add a label.*Dangerous/)).toHaveCount(0);
    await card(page, /^Then: Archive the page/).click();
    await expect(page.getByText('This step is dangerous', { exact: true })).toBeVisible();

    // Saving it on asks for a try first, and keeps the rule off until then.
    await page.getByRole('button', { name: 'Save and switch on' }).click();
    const dialog = page.getByRole('dialog', { name: 'Switch on Archive by hand?' });
    await expect(dialog).toBeVisible();
    const confirm = dialog.getByRole('button', { name: /^I have seen what it would do/ });
    await expect(confirm).toBeDisabled();
    await checkAccessibility(page);
    expect(
      ((await (await page.request.get(`/api/v1/rules/${id}`)).json()) as { enabled: boolean }).enabled,
    ).toBe(false);

    // The try names the pages it would touch, and only then can the holder confirm.
    await dialog.getByRole('searchbox', { name: 'A page to try the rule on' }).fill(title);
    await dialog.getByRole('button', { name: title }).click();
    await dialog.getByRole('button', { name: 'Try the rule' }).click();
    const result = dialog.getByRole('region', { name: 'What the dangerous steps would do' });
    await expect(result.getByText('Step 2: Archive the page')).toBeVisible();
    await expect(result.getByText('would touch 1 page')).toBeVisible();
    await checkAccessibility(page);
    await confirm.click();
    await expect(page.getByText('On, Saved')).toBeVisible();
    expect(
      ((await (await page.request.get(`/api/v1/rules/${id}`)).json()) as { enabled: boolean }).enabled,
    ).toBe(true);

    // Changing a step asks again: the rule is saved off, and the dialog opens.
    await card(page, /^Then: Add a label/).click();
    await page.getByRole('textbox', { name: 'Label * (required)' }).fill('older');
    await page.getByRole('button', { name: 'Save and switch on' }).click();
    await expect(page.getByRole('dialog', { name: 'Switch on Archive by hand?' })).toBeVisible();
    expect(
      ((await (await page.request.get(`/api/v1/rules/${id}`)).json()) as { enabled: boolean }).enabled,
    ).toBe(false);
  });

  test('a rule of safe steps is switched on at once, with no dialog', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Safe');
    const id = await makeRule(page, space.id, 'Safe by hand', {
      trigger: { kind: 'manual' },
      actions: [{ type: 'rename', title: 'Seen: {page.title}' }],
    });
    await page.goto(`/rules/${id}`);
    await expect(card(page, /^Then: Rename the page.*Renames the page to Seen/)).toBeVisible();
    await expect(page.getByText('Dangerous', { exact: true })).toHaveCount(0);
    await page.getByRole('button', { name: 'Save and switch on' }).click();
    await expect(page.getByText('On, Saved')).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });

  test('the five page steps are offered, set up and saved', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Steps');
    const id = await makeRule(page, space.id, 'Steps', {
      trigger: { kind: 'manual' },
      actions: [{ type: 'add_label', label: 'x' }],
    });
    await page.goto(`/rules/${id}`);
    await page.getByRole('button', { name: /^Then: Add a label/ }).click();
    await page.getByRole('button', { name: 'Back', exact: true }).click();
    for (const name of [
      'Rename the page',
      'Bring the page back',
      'Set or clear the review date',
      'Ask for approval',
      'Close or open comments',
    ]) {
      await expect(page.getByRole('button', { name })).toBeVisible();
    }
    // Words say which types are dangerous, in the list itself.
    await expect(page.getByRole('button', { name: /^Archive the page.*Dangerous/ })).toBeVisible();
    await expect(page.getByRole('button', { name: /^Rename the page.*Dangerous/ })).toHaveCount(0);
    await page.getByRole('button', { name: 'Set or clear the review date' }).click();
    await expect(page.getByText('Choose whether to set or clear the review date')).toBeVisible();
    await page.getByLabel('Review date * (required)').selectOption('set');
    await page.getByLabel('Days from the day the rule runs * (required)').fill('30');
    await expect(card(page, /Sets the review date 30 days after the day it runs/)).toBeVisible();
    await page.getByRole('button', { name: 'Save and switch on' }).click();
    await expect(page.getByText('On, Saved')).toBeVisible();
    const saved = (await (await page.request.get(`/api/v1/rules/${id}`)).json()) as {
      definition: { actions: { type: string; mode?: string; days?: number }[] };
    };
    expect(saved.definition.actions[0]).toMatchObject({ type: 'set_review', mode: 'set', days: 30 });
  });

  test('the screen works at 360 pixels, right to left, and zoomed', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Narrow');
    const id = await makeRule(page, space.id, 'Narrow rule', threeActions);
    await page.setViewportSize({ width: 360, height: 800 });
    await page.goto(`/rules/${id}`);
    await expect(card(page, /^When/)).toBeVisible();
    const sideways = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
    expect(sideways).toBe(false);
    await checkAccessibility(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    await checkAccessibility(page);
    const zoomOut = page.getByRole('button', { name: 'Zoom out' });
    for (let i = 0; i < 8; i++) await zoomOut.click();
    await expect(page.getByText('20%')).toBeVisible();
    await expect(zoomOut).toBeDisabled();
    // This is the page with the right-to-left layout at 150 percent; the size of the targets at every step
    // of the zoom, from 40 to 200 percent, is checked in rule-chain-editing.spec.ts.
    for (let i = 0; i < 13; i++) await page.getByRole('button', { name: 'Zoom in' }).click();
    await expect(page.getByText('150%')).toBeVisible();
    await checkAccessibility(page);
    for (let i = 0; i < 5; i++) await page.getByRole('button', { name: 'Zoom in' }).click();
    await expect(page.getByText('200%')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Zoom in' })).toBeDisabled();
  });

  test('the conditions of AU6 say what is wrong beside their field, and are kept when saved', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Values');
    const id = await makeRule(page, space.id, 'Plans', {
      trigger: { kind: 'page.published' },
      conditions: {
        kind: 'all',
        items: [
          { kind: 'compare', first: '{page.title}', compare: 'matches_pattern', second: 'Plan [0-9]+' },
          { kind: 'page', criteria: [{ field: 'label', compare: 'not_equals', value: 'archive' }] },
          { kind: 'query', language: 'search', value: 'label:review' },
        ],
      },
      actions: [{ type: 'add_label', label: 'seen' }],
    });
    await page.goto(`/rules/${id}`);
    await expect(card(page, /^If: Details of the page\W+If the page meets 1 criterion$/)).toBeVisible();

    // A pattern that cannot be read, and a query the search box would change, are problems beside
    // their fields before the rule can be switched on.
    await card(page, /^If: Compare values/).click();
    const second = page.getByRole('textbox', { name: 'Second value' });
    await second.fill('Plan (');
    await expect(page.getByText('This pattern cannot be read.')).toBeVisible();
    await second.fill('Plan [0-9]+');
    await expect(page.getByText('This pattern cannot be read.')).toHaveCount(0);

    // A condition has the same picker as a step, with the values the check offers its place: the
    // page and the rule, and nothing a condition does not read.
    await page.getByRole('button', { name: 'Put a value into Second value' }).click();
    const values = page.getByRole('region', { name: 'Put a value into Second value' });
    await expect(values.getByRole('group', { name: 'When: Page published' })).toBeVisible();
    await expect(values.getByRole('button', { name: /The owner of the page/ })).toBeVisible();
    await expect(values.getByRole('button', { name: /The status of the page/ })).toHaveCount(0);
    await values.getByRole('button', { name: /The title of the page/ }).click();
    await expect(second).toHaveValue('Plan [0-9]+{page.title}');
    await second.fill('Plan [0-9]+');
    await card(page, /^If: A search/).click();
    const query = page.getByRole('textbox', { name: 'The search * (required)' });
    await query.fill('label:');
    await expect(page.getByText(/This query cannot be understood: .*, at character 1\./)).toBeVisible();
    await query.fill('label:review AND NOT draft');
    await expect(page.getByText(/This query cannot be understood/)).toHaveCount(0);

    // A row of the page condition starts again when its field changes, and the card says so.
    await card(page, /^If: Details of the page/).click();
    await page.getByLabel('What row 1 looks at').selectOption('archived');
    await expect(page.getByText('Choose yes or no.')).toBeVisible();
    await page.getByLabel('Value of row 1').selectOption('no');
    await page.getByRole('button', { name: 'Add a condition' }).click();
    await page.getByLabel('What row 2 looks at').selectOption('changed');
    await page.getByLabel('How row 2 compares').selectOption('less');
    await page.getByRole('textbox', { name: 'Value of row 2' }).fill('2026-01-01');
    await expect(card(page, /^If: Details of the page\W+If the page meets all of 2 criteria$/)).toBeVisible();
    await checkAccessibility(page);

    await page.getByRole('button', { name: 'Save and switch on' }).click();
    await expect(page.getByText('On, Saved')).toBeVisible();
    await page.reload();
    await expect(card(page, /^If: Details of the page\W+If the page meets all of 2 criteria$/)).toBeVisible();
    await card(page, /^If: A search/).click();
    await expect(query).toHaveValue('label:review AND NOT draft');
  });
});
