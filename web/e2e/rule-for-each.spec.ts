// SPDX-License-Identifier: Apache-2.0
// A For each step on the screen of a rule, in a real browser (spec 121, wave AU5): added from the
// menu, its set chosen, its arm filled, a step dragged into the arm and out of it, moved across its
// border with the keyboard, and the whole of it saved and shown again.
import type { Locator, Page } from '@playwright/test';
import { ADMIN, checkAccessibility, expect, login, newSpace, test } from './helpers';
import { card, makeRule, said, type Definition } from './rule-chain-helpers';

const SET = 'Pages not changed for a while';

/** A For each step over inactive pages with two steps in its arm, and one step after it. */
const withArm: Definition = {
  trigger: { kind: 'page.published' },
  actions: [
    {
      type: 'for_each',
      set: { kind: 'inactive', months: 6 },
      steps: [
        { type: 'add_label', label: 'one' },
        { type: 'add_label', label: 'two' },
      ],
    },
    { type: 'add_label', label: 'outside' },
  ],
};

async function openRule(page: Page, name: string, definition: Definition = withArm) {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, name);
  const id = await makeRule(page, space.id, name, definition);
  await page.goto(`/rules/${id}`);
  await expect(card(page, /^When/)).toBeVisible();
  return { space, id };
}

/** The labels of the steps in the order they are shown, whether in an arm or not. */
async function placed(page: Page): Promise<string[]> {
  const words = await page.locator('.step-card').evaluateAll((all) => all.map((c) => c.textContent ?? ''));
  return words.map((text) => {
    const label = text.match(/label (\w+)$/)?.[1];
    if (label) return `${text.startsWith('Inside') ? 'in ' : ''}${label}`;
    return text.startsWith('For each') ? 'for each' : '';
  });
}

async function boxOf(locator: Locator) {
  const box = await locator.boundingBox();
  if (!box) throw new Error('The element is not on the screen');
  return box;
}

/** Lifts the card at its middle and brings the pointer to a place of the screen, in steps. */
async function dragTo(page: Page, lifted: Locator, x: number, y: number) {
  const from = await boxOf(lifted);
  const startX = from.x + from.width / 2;
  const startY = from.y + from.height / 2;
  await page.mouse.move(startX, startY);
  await page.mouse.down();
  await page.mouse.move(startX, startY + 12, { steps: 3 });
  await page.mouse.move(x, y, { steps: 12 });
}

test.describe('a For each step', () => {
  test('is added from the menu, takes its set, holds a step in its arm, and is saved and shown again', async ({
    page,
  }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'For each new');
    await page.goto(`/spaces/${space.key}/settings/automation/new`);
    await page.getByRole('searchbox', { name: 'Search the triggers' }).fill('publ');
    await page.getByRole('button', { name: 'Page published', exact: true }).click();

    await page.getByRole('button', { name: 'Add a step after step 1' }).click();
    await expect(page.getByRole('menuitem')).toHaveText(['Condition', 'For each', 'Action']);
    await page.getByRole('menuitem', { name: 'For each' }).click();
    await expect(page.getByRole('heading', { name: 'Which pages does this step go through?' })).toBeFocused();
    // Nothing follows a step whose set is not chosen: its own add button waits, and it has no arm.
    await expect(page.getByRole('button', { name: 'Add a step', exact: true })).toBeDisabled();
    await expect(page.locator('.arm-head')).toHaveCount(0);
    await page.getByRole('button', { name: SET, exact: true }).click();
    await page.getByLabel('Not changed for * (required)').selectOption({ label: '3 months' });
    await expect(
      card(page, new RegExp(`^For each: ${SET}\\W+For each page not changed for 3 months$`)),
    ).toBeVisible();

    await page.getByRole('button', { name: new RegExp(`^Add a step inside ${SET}`) }).click();
    // Inside an arm there is no For each step.
    await expect(page.getByRole('menuitem')).toHaveText(['Condition', 'Action']);
    await page.getByRole('menuitem', { name: 'Action' }).click();
    await expect(page.getByRole('heading', { name: 'What does this step do?' })).toBeFocused();
    // Nor Find pages: a For each step goes through its own set (spec 121, D30).
    await expect(page.getByRole('button', { name: 'Find pages', exact: true })).toHaveCount(0);
    await page.getByRole('button', { name: 'Add a label', exact: true }).click();
    await page.getByRole('textbox', { name: 'Label * (required)' }).fill('stale');
    await expect(
      card(page, /^Inside the For each step\. Then: Add a label\W+Adds the label stale$/),
    ).toBeVisible();

    // Next leaves the step, and the details of the rule, with its name, show again.
    await page.getByRole('button', { name: 'Next', exact: true }).click();
    await page.getByLabel('Name * (required)').fill('Label stale pages');
    await checkAccessibility(page);
    await page.getByRole('button', { name: 'Save and switch on' }).click();
    await expect(page).toHaveURL(/\/rules\/[0-9a-f-]+$/);
    await expect(page.getByText('On, Saved')).toBeVisible();

    await page.reload();
    await expect(
      card(page, new RegExp(`^For each: ${SET}\\W+For each page not changed for 3 months$`)),
    ).toBeVisible();
    await expect(
      card(page, /^Inside the For each step\. Then: Add a label\W+Adds the label stale$/),
    ).toBeVisible();
    await expect(
      page.getByRole('button', { name: 'Add a step below Pages not changed for a while and its arm' }),
    ).toBeVisible();
  });

  test('has the rows of criteria of the Content screen, one of each kind', async ({ page }) => {
    await openRule(page, 'Criteria rows', {
      trigger: { kind: 'page.published' },
      actions: [
        {
          type: 'for_each',
          set: { kind: 'criteria', criteria: [{ kind: 'owner_disabled' }] },
          steps: [{ type: 'archive' }],
        },
      ],
    });
    await card(page, /^For each: Pages that meet criteria/).click();
    await expect(page.getByText('Every row must match. Each kind of row is used once.')).toBeVisible();
    const add = page.getByLabel('Add a row');
    await expect(add.locator('option')).toHaveCount(8);
    await add.selectOption({ label: 'Has the label' });
    await expect(add.locator('option')).toHaveCount(7);
    await expect(card(page, /^For each: Pages that meet criteria.*1 problem/)).toBeVisible();
    await expect(page.getByText('This row needs a value.')).toBeVisible();
    await page.getByRole('textbox', { name: 'Has the label * (required)' }).fill('archive');
    await expect(
      card(page, /^For each: Pages that meet criteria\W+For each page that meets all of 2 criteria$/),
    ).toBeVisible();
    await page.getByRole('button', { name: /^Remove row 2, Has the label/ }).click();
    await expect(add.locator('option')).toHaveCount(8);
    await checkAccessibility(page);
  });

  test('puts a problem of its arm on the card inside, and its values are those of each page', async ({
    page,
  }) => {
    await openRule(page, 'Problem inside', {
      trigger: { kind: 'schedule', every: 'weekly', at: '07:00' },
      actions: [
        {
          type: 'for_each',
          set: { kind: 'inactive', months: 6 },
          steps: [
            { type: 'add_label', label: '' },
            { type: 'notify', to: 'owner', text: 'See ' },
          ],
        },
      ],
    });
    await expect(card(page, /^Inside the For each step\. Then: Add a label.*1 problem/)).toBeVisible();
    await expect(card(page, /^For each: .*problem/)).toHaveCount(0);
    // A page step inside the arm fits a schedule: the page is that of each item.
    await expect(card(page, /^Inside the For each step\. Then: Notify.*problem/)).toHaveCount(0);

    await card(page, /^Inside the For each step\. Then: Notify/).click();
    await page.getByRole('button', { name: 'Put a value into Text' }).click();
    const values = page.getByRole('region', { name: 'Put a value into Text' });
    await expect(values.getByRole('group', { name: `Each page of step 1, ${SET}` })).toBeVisible();
    await checkAccessibility(page);
  });

  test('takes a condition inside its arm, which stays there when the rule is saved and read again', async ({
    page,
  }) => {
    const { id } = await openRule(page, 'Condition inside', {
      trigger: { kind: 'page.published' },
      actions: [{ type: 'for_each', set: { kind: 'inactive', months: 6 }, steps: [{ type: 'archive' }] }],
    });
    await page.getByRole('button', { name: new RegExp(`^Add a step inside ${SET}`) }).click();
    await page.getByRole('menuitem', { name: 'Condition' }).click();
    await page.getByRole('button', { name: 'Has the label' }).click();
    await page.getByRole('textbox', { name: 'Label * (required)' }).fill('draft');
    // Conditions of an arm stand before its steps.
    expect(await placed(page)).toEqual(['', 'for each', 'in draft', '']);
    await expect(
      card(page, /^Inside the For each step\. If: Has the label\W+If the page has the label draft$/),
    ).toBeVisible();

    await page.getByRole('button', { name: 'Save and switch on' }).click();
    await expect(page.getByText(/Saved|On, Saved/).first()).toBeVisible();
    const saved = (await (await page.request.get(`/api/v1/rules/${id}`)).json()) as {
      definition: { actions: { when?: { items?: { kind: string; value: string }[] }; steps?: unknown[] }[] };
    };
    expect(saved.definition.actions[0]?.when?.items).toEqual([{ kind: 'has_label', value: 'draft' }]);
    expect(saved.definition.actions[0]?.steps).toEqual([{ type: 'archive' }]);

    await page.reload();
    await expect(
      card(page, /^Inside the For each step\. If: Has the label\W+If the page has the label draft$/),
    ).toBeVisible();
  });

  test('is removed with its arm, copied with its own arm, and Undo brings it back whole', async ({
    page,
  }) => {
    await openRule(page, 'Remove block');
    await card(page, /^For each:/).focus();
    await page.keyboard.press('Delete');
    await expect.poll(() => placed(page)).toEqual(['', 'outside']);
    await expect(page.getByText(`${SET} was removed. Undo with Ctrl Z.`)).toBeVisible();

    await page.keyboard.press('Control+z');
    await expect.poll(() => placed(page)).toEqual(['', 'for each', 'in one', 'in two', 'outside']);

    await card(page, /^For each:/).click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'Copy this step' }).click();
    await expect
      .poll(() => placed(page))
      .toEqual(['', 'for each', 'in one', 'in two', 'for each', 'in one', 'in two', 'outside']);
    // A step of an arm is removed alone.
    await card(page, /^Inside the For each step\. Then: Add a label\W+Adds the label two$/)
      .first()
      .focus();
    await page.keyboard.press('Delete');
    await expect
      .poll(() => placed(page))
      .toEqual(['', 'for each', 'in one', 'for each', 'in one', 'in two', 'outside']);
  });
});

// The window is tall in the drags: a pointer below the window reaches nothing, and the arm makes the chain long.
const TALL_WINDOW = { width: 1280, height: 1400 };

test.describe('dragging into and out of an arm', () => {
  test.use({ viewport: TALL_WINDOW });

  test('a step is dragged into the arm at its end, and out of it again, with the line shown at each place', async ({
    page,
  }) => {
    await openRule(page, 'Drag arm');
    const two = card(page, /Adds the label two$/);
    const outside = card(page, /Adds the label outside$/);
    const inner = await boxOf(two);
    const x = inner.x + inner.width / 2;

    // Over the arm, below its last step: the end of the arm.
    await dragTo(page, outside, x, inner.y + inner.height * 0.9);
    await expect(page.locator('.chain-step.drop-before.drop-in-arm')).toHaveCount(1);
    await expect(said(page)).toHaveText('Add a label would be inside the For each step, at place 3 of 3.');
    await checkAccessibility(page);
    await page.mouse.up();
    await expect.poll(() => placed(page)).toEqual(['', 'for each', 'in one', 'in two', 'in outside']);
    await expect(said(page)).toHaveText('Add a label moved into the For each step, to place 3 of 3');

    // Left of the arm, below its last step: out of it, onto the main line.
    const arm = await boxOf(page.locator('.arm-head'));
    const last = await boxOf(card(page, /Adds the label outside$/));
    await dragTo(page, card(page, /Adds the label outside$/), arm.x - 12, last.y + last.height * 0.9);
    await expect(page.locator('.chain-step.drop-after')).toHaveCount(1);
    await expect(page.locator('.chain-step.drop-in-arm')).toHaveCount(0);
    await expect(said(page)).toHaveText('Add a label would be at place 2 of 2.');
    await page.mouse.up();
    await expect.poll(() => placed(page)).toEqual(['', 'for each', 'in one', 'in two', 'outside']);
    await expect(said(page)).toHaveText('Add a label moved out of the For each step, to place 2 of 2');
  });

  test('a For each step is dragged with its arm, and never into another arm', async ({ page }) => {
    await openRule(page, 'Drag block', {
      trigger: { kind: 'page.published' },
      actions: [
        {
          type: 'for_each',
          set: { kind: 'inactive', months: 6 },
          steps: [{ type: 'add_label', label: 'one' }],
        },
        { type: 'for_each', set: { kind: 'owner_disabled' }, steps: [{ type: 'add_label', label: 'two' }] },
      ],
    });
    const second = card(page, /^For each: Pages of a disabled owner/);
    const one = await boxOf(card(page, /Adds the label one$/));
    // Over the first arm, above its step: where only the arm fits, and a For each step may not go.
    await dragTo(page, second, one.x + one.width / 2, one.y + one.height * 0.2);
    await expect(said(page)).toHaveText(
      'Pages of a disabled owner cannot go there: a For each step cannot hold another For each step.',
    );
    await expect(page.locator('.chain-step.drop-before, .chain-step.drop-after')).toHaveCount(0);
    await page.mouse.up();
    await expect.poll(() => placed(page)).toEqual(['', 'for each', 'in one', 'for each', 'in two']);

    // Above the first For each step: both go, the first with its arm, and the order of the pairs changes.
    const first = await boxOf(card(page, /^For each: Pages not changed for a while/));
    await dragTo(page, second, first.x + first.width / 2, first.y + 2);
    await page.mouse.up();
    await expect.poll(() => placed(page)).toEqual(['', 'for each', 'in two', 'for each', 'in one']);
  });

  test('on a touch screen a step is held, dragged into the arm and dropped', async ({ browser }) => {
    const context = await browser.newContext({
      baseURL: 'http://localhost:8080',
      hasTouch: true,
      viewport: TALL_WINDOW,
    });
    const page = await context.newPage();
    await openRule(page, 'Touch arm');
    const session = await context.newCDPSession(page);
    const touch = (type: 'touchStart' | 'touchMove' | 'touchEnd', points: { x: number; y: number }[]) =>
      session.send('Input.dispatchTouchEvent', { type, touchPoints: points });
    const from = await boxOf(card(page, /Adds the label outside$/));
    const inner = await boxOf(card(page, /Adds the label two$/));
    const start = { x: from.x + from.width / 2, y: from.y + from.height / 2 };
    await touch('touchStart', [start]);
    await expect(page.locator('.step-ghost')).toBeVisible();
    await touch('touchMove', [{ x: inner.x + inner.width / 2, y: inner.y + inner.height * 0.9 }]);
    await expect(page.locator('.chain-step.drop-in-arm')).toHaveCount(1);
    await touch('touchEnd', []);
    await expect.poll(() => placed(page)).toEqual(['', 'for each', 'in one', 'in two', 'in outside']);
    await context.close();
  });
});

test.describe('moving a step across the border of an arm with the keyboard', () => {
  test('Alt with the arrow keys takes a step into the arm, through it and out of it, and says so', async ({
    page,
  }) => {
    await openRule(page, 'Keys arm');
    await card(page, /Adds the label outside$/).focus();

    await page.keyboard.press('Alt+ArrowUp');
    await expect(said(page)).toHaveText('Add a label moved into the For each step, to place 3 of 3');
    await expect.poll(() => placed(page)).toEqual(['', 'for each', 'in one', 'in two', 'in outside']);
    await expect(card(page, /Adds the label outside$/)).toBeFocused();

    await page.keyboard.press('Alt+ArrowUp');
    await expect(said(page)).toHaveText('Add a label moved to place 2 of 3');
    await expect.poll(() => placed(page)).toEqual(['', 'for each', 'in one', 'in outside', 'in two']);

    await page.keyboard.press('Alt+ArrowDown');
    await page.keyboard.press('Alt+ArrowDown');
    await expect(said(page)).toHaveText('Add a label moved out of the For each step, to place 2 of 2');
    await expect.poll(() => placed(page)).toEqual(['', 'for each', 'in one', 'in two', 'outside']);
  });

  test('the menu and the buttons of the step do the same, and the first step of an arm goes out above it', async ({
    page,
  }) => {
    await openRule(page, 'Menu arm');
    await card(page, /Adds the label one$/).click();
    await page.getByRole('button', { name: 'Move up' }).click();
    await expect(said(page)).toHaveText('Add a label moved out of the For each step, to place 1 of 3');
    await expect.poll(() => placed(page)).toEqual(['', 'one', 'for each', 'in two', 'outside']);
    await page.getByRole('button', { name: 'Move down' }).click();
    await expect(said(page)).toHaveText('Add a label moved into the For each step, to place 1 of 2');
  });
});

test.describe('on narrow screens, from right to left, and zoomed', () => {
  test('the arm and its buttons are reached and read at 360 pixels', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 });
    await openRule(page, 'Narrow arm');
    await expect(
      card(page, /^Inside the For each step\. Then: Add a label\W+Adds the label one$/),
    ).toBeVisible();
    await checkAccessibility(page);
  });

  test('the arm sits at the start side from right to left, and a step is dragged into it', async ({
    page,
  }) => {
    await page.setViewportSize(TALL_WINDOW);
    await openRule(page, 'Arm rtl');
    await page.evaluate(() => document.documentElement.setAttribute('dir', 'rtl'));
    const head = await boxOf(page.locator('.arm-head'));
    const trigger = await boxOf(card(page, /^When/));
    // The arm is indented from the start side, which is now the right.
    expect(head.x + head.width).toBeLessThanOrEqual(trigger.x + trigger.width + 1);
    const two = await boxOf(card(page, /Adds the label two$/));
    await dragTo(
      page,
      card(page, /Adds the label outside$/),
      two.x + two.width / 2,
      two.y + two.height * 0.9,
    );
    await expect(page.locator('.chain-step.drop-in-arm')).toHaveCount(1);
    await checkAccessibility(page);
    await page.mouse.up();
    await expect.poll(() => placed(page)).toEqual(['', 'for each', 'in one', 'in two', 'in outside']);
  });

  test('the targets keep their size at 40 and 200 percent', async ({ page }) => {
    await openRule(page, 'Arm zoom');
    await page.getByRole('region', { name: 'Canvas of the rule' }).focus();
    for (const [key, presses] of [
      ['Control+Minus', 6],
      ['Control+Equal', 16],
    ] as const) {
      for (let i = 0; i < presses; i++) await page.keyboard.press(key);
      await page
        .getByRole('button', { name: /Add a step/ })
        .last()
        .scrollIntoViewIfNeeded();
      await page.evaluate(() => window.scrollTo(0, 0));
      await checkAccessibility(page);
    }
  });
});
