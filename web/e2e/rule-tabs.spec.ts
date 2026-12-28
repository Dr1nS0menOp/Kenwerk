// SPDX-License-Identifier: Apache-2.0
// The screen of a saved rule has three tabs, Rule, Runs and Settings, each with its own address,
// and the draft belongs to the screen, not to a tab (spec 121, wave AU2, PLT-169 to PLT-171).
import type { Page } from '@playwright/test';
import { ADMIN, checkAccessibility, expect, login, newSpace, publishedPage, test } from './helpers';
import { card, makeRule, threeActions } from './rule-chain-helpers';

const tabs = (page: Page) => page.getByRole('tablist', { name: 'Parts of this rule' });

test.describe('the tabs of a rule', () => {
  test('a saved rule has three tabs with addresses, a new rule has none', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Tabs');
    const id = await makeRule(page, space.id, 'Three labels', threeActions);

    await page.goto(`/rules/${id}`);
    await expect(tabs(page).getByRole('tab')).toHaveText(['Rule', 'Runs', 'Settings']);
    await expect(tabs(page).getByRole('tab', { name: 'Rule' })).toHaveAttribute('aria-selected', 'true');
    await tabs(page).getByRole('tab', { name: 'Runs' }).click();
    await expect(page).toHaveURL(new RegExp(`/rules/${id}/runs$`));
    await expect(page.getByRole('heading', { name: 'Runs of this rule' })).toBeVisible();
    await tabs(page).getByRole('tab', { name: 'Settings' }).click();
    await expect(page).toHaveURL(new RegExp(`/rules/${id}/settings$`));
    await expect(page.getByRole('heading', { name: 'Settings', level: 2 })).toBeVisible();

    // The header strip stays on all three, and the arrow keys move between the tabs.
    await expect(page.getByRole('heading', { name: 'Three labels', level: 1 })).toBeVisible();
    await tabs(page).getByRole('tab', { name: 'Settings' }).focus();
    await page.keyboard.press('ArrowRight');
    await expect(tabs(page).getByRole('tab', { name: 'Rule' })).toBeFocused();
    await expect(page).toHaveURL(new RegExp(`/rules/${id}$`));

    // An address of a tab opens that tab, and one that is no tab is not found.
    await page.goto(`/rules/${id}/runs`);
    await expect(page.getByRole('heading', { name: 'Runs of this rule' })).toBeVisible();
    await page.goto(`/rules/${id}/nonsense`);
    await expect(page.getByText('This page does not exist, or you cannot see it.')).toBeVisible();

    await page.goto(`/spaces/${space.key}/settings/automation/new`);
    await expect(page.getByRole('heading', { name: 'When does this rule run?' })).toBeVisible();
    await expect(tabs(page)).toHaveCount(0);
  });

  test('moving between the tabs keeps the changes and asks nothing; leaving the screen asks', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Draft');
    const id = await makeRule(page, space.id, 'Unsaved', threeActions);
    await page.goto(`/rules/${id}`);
    await card(page, /Adds the label two/).click();
    await page.getByRole('button', { name: 'Remove this step' }).click();
    await expect(card(page, /Adds the label two/)).toHaveCount(0);

    await tabs(page).getByRole('tab', { name: 'Runs' }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(page.getByText(/shows the runs of the saved rule/)).toBeVisible();
    await tabs(page).getByRole('tab', { name: 'Settings' }).click();
    await page.getByLabel('Name * (required)').fill('Renamed on the settings');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await tabs(page).getByRole('tab', { name: 'Rule' }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);

    // The removed step is still gone, the new name is still there, and Undo still has its history.
    await expect(card(page, /Adds the label two/)).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Renamed on the settings', level: 1 })).toBeVisible();
    await page.getByRole('button', { name: 'Undo the last change' }).click();
    await page.getByRole('button', { name: 'Undo the last change' }).click();
    await expect(card(page, /Adds the label two/)).toHaveCount(1);
    await expect(page.getByRole('heading', { name: 'Unsaved', level: 1 })).toBeVisible();

    // Only leaving the screen asks.
    await page.getByLabel('Name * (required)').fill('Changed again');
    await page.getByRole('button', { name: 'Back to the rules' }).click();
    await expect(page.getByRole('dialog', { name: 'Leave without saving?' })).toBeVisible();
    await page.getByRole('button', { name: 'Cancel' }).click();
    await expect(page).toHaveURL(new RegExp(`/rules/${id}$`));
  });

  test('the Runs tab lists the runs, opens a step, shows each page and tests the rule', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Runs');
    const id = await makeRule(
      page,
      space.id,
      'Label published pages',
      { trigger: { kind: 'page.published' }, actions: [{ type: 'add_label', label: 'seen' }] },
      true,
    );
    await publishedPage(page, space.id, 'First page', 'x');
    await publishedPage(page, space.id, 'Second page', 'x');
    await expect
      .poll(async () => {
        const res = await page.request.get(`/api/v1/rules/${id}/runs?status=done`);
        return ((await res.json()) as { runs: unknown[] }).runs.length;
      })
      .toBeGreaterThanOrEqual(2);

    await page.goto(`/rules/${id}/runs`);
    const table = page.getByRole('table', { name: 'Runs of this rule, newest first' });
    await expect(table).toBeVisible();
    expect(await table.locator('tbody > tr.run-row').count()).toBeGreaterThanOrEqual(2);
    await expect(page.getByText(/^\d+ runs?$/)).toBeVisible();
    // The column of the rule is the Automation screen's; here the rule is the screen.
    await expect(table.getByRole('columnheader', { name: 'Rule' })).toHaveCount(0);
    await checkAccessibility(page);

    // The newest run may still be under way, and then it has no steps to show yet.
    await table
      .getByRole('row', { name: /Done/ })
      .first()
      .getByRole('button', { name: /Show the steps of run/ })
      .click();
    const steps = page.getByRole('table', { name: /Steps of run/ });
    await expect(steps).toBeVisible();
    await steps.getByRole('button', { name: /Show each page/ }).click();
    await expect(steps.getByText(/First page|Second page/)).toBeVisible();

    // A filter that matches no run says so, and the address holds it.
    await page.goto(`/rules/${id}/runs?status=failed`);
    await expect(page.getByText('No run of this rule fits these filters in this period.')).toBeVisible();

    await page.getByRole('button', { name: 'More', exact: true }).last().click();
    await page.getByRole('menuitem', { name: 'Test this rule' }).click();
    await expect(page.getByRole('dialog', { name: 'Test this rule' })).toBeVisible();
  });

  test('the Settings tab holds where the rule acts, the account and the incoming address', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Settings');
    const id = await makeRule(page, space.id, 'From outside', {
      trigger: { kind: 'incoming' },
      actions: [{ type: 'find_pages' }, { type: 'add_label', label: 'x' }],
    });
    await page.goto(`/rules/${id}/settings`);
    await expect(page.getByLabel('Name * (required)')).toHaveValue('From outside');
    await expect(page.getByText('Acts in')).toBeVisible();
    await expect(page.getByText('Acts as')).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Incoming webhook' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Make a signed address' })).toBeVisible();
    await checkAccessibility(page);

    // The settings of the trigger no longer hold the address; they hold the fields of the body.
    await page.goto(`/rules/${id}`);
    await card(page, /^When/).click();
    await expect(page.getByRole('button', { name: 'Make a signed address' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Add a field' })).toBeVisible();
    await page.getByRole('tab', { name: 'Settings' }).click();
    await expect(page.getByRole('button', { name: 'Make a signed address' })).toBeVisible();
  });

  test('a signed address shows its secret once, then whether it is signed and what it refused (AU9)', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Callers');
    const id = await makeRule(page, space.id, 'Signed from outside', {
      trigger: { kind: 'incoming', fields: [{ name: 'label', path: '/label' }] },
      actions: [{ type: 'find_pages' }, { type: 'add_label', label: '{hook.label}' }],
    });
    await page.goto(`/rules/${id}/settings`);
    await page.getByRole('button', { name: 'Make a signed address' }).click();
    const shown = page.getByRole('dialog', { name: 'The address and secret of this webhook' });
    await expect(shown.getByText(/^whsec_/)).toBeVisible();
    await expect(shown.getByText(/\/hooks\/in\//)).toBeVisible();
    await checkAccessibility(page);
    // The dialog has a close icon in its head and a Close button at its foot; this is the foot.
    await shown.getByRole('button', { name: 'Close' }).last().click();

    await expect(page.getByText('Signed', { exact: true })).toBeVisible();
    await expect(page.getByText('0 calls')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Make a new secret' })).toBeVisible();
    await expect(page.getByText(/^whsec_/)).toHaveCount(0);
    await page.getByRole('button', { name: 'Make a new address' }).click();
    await expect(page.getByRole('dialog', { name: 'Make a new address' })).toBeVisible();
  });
});
