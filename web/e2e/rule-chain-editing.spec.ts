// SPDX-License-Identifier: Apache-2.0
// Editing the chain of a rule in a real browser (spec 121, wave AU1): removing a step, dragging
// it to another place, zooming the canvas, and Undo and Redo, each with the keyboard as well.
import type { Locator, Page } from '@playwright/test';
import { ADMIN, checkAccessibility, expect, login, newSpace, test } from './helpers';
import { card, cardOrder, makeRule, said, threeActions, type Definition } from './rule-chain-helpers';

const manyActions: Definition = {
  trigger: { kind: 'page.published' },
  actions: Array.from({ length: 14 }, (_, i) => ({ type: 'add_label', label: `step${i + 1}` })),
};

/** Opens a saved rule of its own, in a space of its own. */
async function openRule(page: Page, name: string, definition: Definition = threeActions) {
  await login(page, ADMIN.email, ADMIN.password);
  const space = await newSpace(page, name);
  const id = await makeRule(page, space.id, name, definition);
  await page.goto(`/rules/${id}`);
  await expect(card(page, /^When/)).toBeVisible();
}

/** The labels of the steps in the order they are shown; the trigger has none. */
async function labels(page: Page): Promise<string[]> {
  return (await cardOrder(page)).map((text) => text.match(/label (\w+)$/)?.[1] ?? '');
}

async function boxOf(locator: Locator) {
  const box = await locator.boundingBox();
  if (!box) throw new Error('The element is not on the screen');
  return box;
}

const canvasOf = (page: Page) => page.getByRole('region', { name: 'Canvas of the rule' });
const zoomValue = (page: Page) => page.locator('.zoom-value');

/** Whether the canvas has to be scrolled to see the whole chain. */
const scrolls = (canvas: Locator) =>
  canvas.evaluate((el) => el.scrollHeight > el.clientHeight + 1 || el.scrollWidth > el.clientWidth + 1);

test.describe('removing a step', () => {
  test('Delete and Backspace remove the step in focus, Ctrl Z brings it back, the trigger stays', async ({
    page,
  }) => {
    await openRule(page, 'Delete');
    await card(page, /^When/).focus();
    await page.keyboard.press('Delete');
    await expect(card(page, /^When/)).toHaveCount(1);

    await card(page, /Adds the label two/).focus();
    await page.keyboard.press('Delete');
    await expect(card(page, /Adds the label two/)).toHaveCount(0);
    await expect(card(page, /Adds the label three/)).toBeFocused();
    await expect(page.getByText('Add a label was removed. Undo with Ctrl Z.')).toBeVisible();

    await page.keyboard.press('Control+z');
    await expect(card(page, /Adds the label two/)).toHaveCount(1);
    await expect(said(page)).toHaveText('Undone: removing Add a label. It is back.');
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'two', 'three']);

    await card(page, /Adds the label three/).focus();
    await page.keyboard.press('Backspace');
    await expect(card(page, /Adds the label three/)).toHaveCount(0);
  });

  test('the menu of a card opens with a right click, the menu key and Shift F10, and removes the step', async ({
    page,
  }) => {
    await openRule(page, 'Menu');
    const two = card(page, /Adds the label two/);
    const menu = page.getByRole('menu', { name: 'Menu of Add a label' });

    await two.click({ button: 'right' });
    await expect(menu).toBeVisible();
    await expect(menu.getByRole('menuitem', { name: 'Move up' })).toBeFocused();
    await checkAccessibility(page);
    await page.keyboard.press('Escape');
    await expect(menu).toHaveCount(0);
    await expect(two).toBeFocused();

    await page.keyboard.press('ContextMenu');
    await expect(menu).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(menu).toHaveCount(0);

    await page.keyboard.press('Shift+F10');
    await expect(menu).toBeVisible();
    await menu.getByRole('menuitem', { name: 'Remove this step' }).click();
    await expect(card(page, /Adds the label two/)).toHaveCount(0);
    // The focus goes to the step that took its place, not back to the card the menu belonged to.
    await expect(card(page, /Adds the label three/)).toBeFocused();
  });

  test('the menu moves and copies a step, and has only Change for the trigger', async ({ page }) => {
    await openRule(page, 'Menu items');
    await card(page, /Adds the label one/).click({ button: 'right' });
    const menu = page.getByRole('menu', { name: 'Menu of Add a label' });
    await expect(menu.getByRole('menuitem', { name: 'Move up' })).toBeDisabled();
    await menu.getByRole('menuitem', { name: 'Move down' }).click();
    await expect.poll(() => labels(page)).toEqual(['', 'two', 'one', 'three']);

    await card(page, /Adds the label one/).click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'Copy this step' }).click();
    await expect(card(page, /Adds the label one/)).toHaveCount(2);

    await card(page, /^When/).click({ button: 'right' });
    await expect(page.getByRole('menuitem')).toHaveText(['Change']);
  });

  test('a placeholder is removed from its list of types, and the removal is undone', async ({ page }) => {
    await login(page, ADMIN.email, ADMIN.password);
    const space = await newSpace(page, 'Placeholder');
    await page.goto(`/spaces/${space.key}/settings/automation`);
    await page.getByRole('button', { name: 'Create rule', exact: true }).click();
    await page.getByRole('searchbox', { name: 'Search the triggers' }).fill('publ');
    await page.getByRole('button', { name: 'Page published', exact: true }).click();
    await page.getByRole('button', { name: 'Add a step after step 1' }).click();
    await page.getByRole('menuitem', { name: 'Condition' }).click();
    const heading = page.getByRole('heading', { name: 'What does this condition check?' });
    await expect(heading).toBeFocused();
    await expect(page.locator('.step-card')).toHaveCount(2);

    await page.getByRole('button', { name: 'Remove this step' }).click();
    await expect(heading).toHaveCount(0);
    await expect(page.locator('.step-card')).toHaveCount(1);
    await expect(card(page, /^When: Page published/)).toBeFocused();

    await page.getByRole('button', { name: 'Undo', exact: true }).click();
    await expect(page.locator('.step-card')).toHaveCount(2);
  });

  test('the toast of a removal undoes the removal and not a change that came after it', async ({ page }) => {
    await openRule(page, 'Toast');
    await card(page, /Adds the label two/).focus();
    await page.keyboard.press('Delete');
    await expect(card(page, /Adds the label two/)).toHaveCount(0);
    await page.getByLabel('Name * (required)').fill('Renamed after');

    await page.getByRole('button', { name: 'Undo', exact: true }).click();
    await expect(card(page, /Adds the label two/)).toHaveCount(1);
    await expect(page.getByLabel('Name * (required)')).toHaveValue('Renamed after');
  });
});

test.describe('dragging a step', () => {
  test('a step is dragged to another place with the mouse, with the landing line shown', async ({ page }) => {
    await openRule(page, 'Drag');
    const one = card(page, /Adds the label one/);
    const from = await boxOf(one);
    const last = await boxOf(card(page, /Adds the label three/));
    const x = from.x + from.width / 2;

    await page.mouse.move(x, from.y + from.height / 2);
    await page.mouse.down();
    await page.mouse.move(x, from.y + from.height / 2 + 12, { steps: 3 });
    await expect(page.locator('.step-ghost')).toBeVisible();
    await page.mouse.move(x, last.y + last.height * 0.9, { steps: 10 });
    await expect(page.locator('.chain-step.drop-after')).toHaveCount(1);
    await expect(said(page)).toHaveText('Add a label would be at place 3 of 3.');
    await checkAccessibility(page);
    await page.mouse.up();

    await expect.poll(() => labels(page)).toEqual(['', 'two', 'three', 'one']);
    await expect(said(page)).toHaveText('Add a label moved to place 3 of 3');
    await expect(page.locator('.step-ghost')).toHaveCount(0);
    // The click that ends a drag does not also select the card.
    await expect(card(page, /Adds the label one/)).toHaveAttribute('aria-pressed', 'false');
    await expect(card(page, /Adds the label one/)).toBeFocused();
    await expect(page.getByRole('button', { name: 'Undo the last change' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  test('a step is dropped between two others, and a click that does not drag still selects', async ({
    page,
  }) => {
    await openRule(page, 'Between');
    const three = card(page, /Adds the label three/);
    const from = await boxOf(three);
    const one = await boxOf(card(page, /Adds the label one/));
    const x = from.x + from.width / 2;
    await page.mouse.move(x, from.y + from.height / 2);
    await page.mouse.down();
    await page.mouse.move(x, one.y + one.height * 0.8, { steps: 10 });
    await expect(page.locator('.chain-step.drop-before')).toHaveCount(1);
    await page.mouse.up();
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'three', 'two']);

    await card(page, /Adds the label two/).click();
    await expect(card(page, /Adds the label two/)).toHaveAttribute('aria-pressed', 'true');
  });

  test('Escape puts a dragged step back, and no step goes above the trigger', async ({ page }) => {
    await openRule(page, 'Refused');
    const two = card(page, /Adds the label two/);
    const from = await boxOf(two);
    const trigger = await boxOf(card(page, /^When/));
    const x = from.x + from.width / 2;

    await page.mouse.move(x, from.y + from.height / 2);
    await page.mouse.down();
    await page.mouse.move(x, from.y + from.height / 2 - 12, { steps: 3 });
    await page.mouse.move(x, trigger.y + 4, { steps: 10 });
    await expect(said(page)).toHaveText('Add a label cannot go above the trigger.');
    await expect(page.locator('.chain-step.drop-before, .chain-step.drop-after')).toHaveCount(0);
    await page.mouse.up();
    await expect(said(page)).toHaveText('Add a label is back in its place.');
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'two', 'three']);

    await page.mouse.move(x, from.y + from.height / 2);
    await page.mouse.down();
    await page.mouse.move(x, from.y + from.height / 2 + 12, { steps: 3 });
    await expect(page.locator('.step-ghost')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('.step-ghost')).toHaveCount(0);
    await expect(said(page)).toHaveText('Add a label is back in its place.');
    await page.mouse.up();
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'two', 'three']);
    await expect(page.getByRole('button', { name: 'Undo the last change' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  test('the trigger cannot be dragged', async ({ page }) => {
    await openRule(page, 'Trigger fixed');
    const trigger = await boxOf(card(page, /^When/));
    const last = await boxOf(card(page, /Adds the label three/));
    const x = trigger.x + trigger.width / 2;
    await page.mouse.move(x, trigger.y + trigger.height / 2);
    await page.mouse.down();
    await page.mouse.move(x, last.y + last.height / 2, { steps: 10 });
    await expect(page.locator('.step-ghost')).toHaveCount(0);
    await page.mouse.up();
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'two', 'three']);
  });
});

test.describe('on a touch screen', () => {
  test.use({ hasTouch: true });

  type TouchPoint = { x: number; y: number };
  type Touch = (type: 'touchStart' | 'touchMove' | 'touchEnd', points: TouchPoint[]) => Promise<unknown>;

  /** One session for a whole touch: the browser wants every point of it from the same one. */
  async function fingers(page: Page): Promise<Touch> {
    const session = await page.context().newCDPSession(page);
    return (type, points) => session.send('Input.dispatchTouchEvent', { type, touchPoints: points });
  }
  test('a step is lifted by pressing and holding, dragged, and dropped', async ({ page }) => {
    await openRule(page, 'Touch drag');
    const touch = await fingers(page);
    const from = await boxOf(card(page, /Adds the label one/));
    const last = await boxOf(card(page, /Adds the label three/));
    const x = from.x + from.width / 2;
    const y = from.y + from.height / 2;

    await touch('touchStart', [{ x, y }]);
    await expect(page.locator('.step-ghost')).toBeVisible();
    await touch('touchMove', [{ x, y: last.y + last.height * 0.9 }]);
    await expect(page.locator('.chain-step.drop-after')).toHaveCount(1);
    await touch('touchEnd', []);
    await expect.poll(() => labels(page)).toEqual(['', 'two', 'three', 'one']);
  });

  test('a held step that is not moved opens its menu when the finger lifts', async ({ page }) => {
    await openRule(page, 'Touch menu');
    const touch = await fingers(page);
    const from = await boxOf(card(page, /Adds the label two/));
    const at = { x: from.x + from.width / 2, y: from.y + from.height / 2 };
    await touch('touchStart', [at]);
    await expect(page.locator('.step-ghost')).toBeVisible();
    await touch('touchEnd', []);
    await expect(page.getByRole('menu', { name: 'Menu of Add a label' })).toBeVisible();
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'two', 'three']);
  });

  test('a pinch of two fingers zooms the canvas', async ({ page }) => {
    await openRule(page, 'Pinch');
    const touch = await fingers(page);
    const box = await boxOf(canvasOf(page));
    const x = box.x + box.width - 120;
    const y = box.y + box.height / 2;
    await touch('touchStart', [
      { x, y: y - 40 },
      { x, y: y + 40 },
    ]);
    await touch('touchMove', [
      { x, y: y - 80 },
      { x, y: y + 80 },
    ]);
    await expect(zoomValue(page)).toHaveText('200%');
    await touch('touchEnd', []);
  });
});

test.describe('zooming the canvas', () => {
  test('the plain mouse wheel zooms in steps of ten, within 20 and 200, and the page stays', async ({
    page,
  }) => {
    await openRule(page, 'Wheel');
    const box = await boxOf(canvasOf(page));
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    const scrolledBefore = await page.evaluate(() => window.scrollY);

    await page.mouse.wheel(0, -100);
    await expect(zoomValue(page)).toHaveText('120%');
    await page.mouse.wheel(0, 100);
    await expect(zoomValue(page)).toHaveText('100%');
    expect(await page.evaluate(() => window.scrollY)).toBe(scrolledBefore);

    await page.mouse.wheel(0, -4000);
    await expect(zoomValue(page)).toHaveText('200%');
    await expect(page.getByRole('button', { name: 'Zoom in' })).toBeDisabled();
    await page.mouse.wheel(0, 8000);
    await expect(zoomValue(page)).toHaveText('20%');
    await expect(page.getByRole('button', { name: 'Zoom out' })).toBeDisabled();
  });

  test('a pinch on a touchpad, which is a wheel with Control, zooms in finer steps', async ({ page }) => {
    await openRule(page, 'Touchpad');
    const box = await boxOf(canvasOf(page));
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.keyboard.down('Control');
    await page.mouse.wheel(0, -10);
    await page.keyboard.up('Control');
    await expect(zoomValue(page)).toHaveText('120%');
  });

  test('the point under the pointer stays under it while zooming', async ({ page }) => {
    await openRule(page, 'Anchor', manyActions);
    const target = card(page, /Adds the label step8$/);
    await target.scrollIntoViewIfNeeded();
    const before = await boxOf(target);
    const at = { x: before.x + before.width / 2, y: before.y + before.height / 2 };
    await page.mouse.move(at.x, at.y);
    await page.mouse.wheel(0, -100);
    await expect(zoomValue(page)).toHaveText('120%');
    const after = await boxOf(target);
    expect(at.y).toBeGreaterThanOrEqual(after.y);
    expect(at.y).toBeLessThanOrEqual(after.y + after.height);
  });

  test('Fit shows the whole chain, and a short chain stays at its size', async ({ page }) => {
    await openRule(page, 'Fit all', manyActions);
    const canvas = canvasOf(page);
    expect(await scrolls(canvas)).toBe(true);
    await page.getByRole('button', { name: 'Fit', exact: true }).click();
    expect(await scrolls(canvas)).toBe(false);
    const fitted = Number.parseInt((await zoomValue(page).textContent()) ?? '', 10);
    expect(fitted).toBeLessThan(100);
    expect(fitted).toBeGreaterThanOrEqual(20);

    await page.getByRole('button', { name: 'Fit', exact: true }).click();
    await expect(zoomValue(page)).toHaveText(`${fitted}%`);
  });

  test('Fit does not enlarge a short chain', async ({ page }) => {
    await openRule(page, 'Fit short');
    await page.getByRole('button', { name: 'Fit', exact: true }).click();
    await expect(zoomValue(page)).toHaveText('100%');
  });

  test('the canvas zooms from the keyboard only while the canvas itself has the focus', async ({ page }) => {
    await openRule(page, 'Canvas keys');
    await canvasOf(page).focus();
    await page.keyboard.press('Control+Minus');
    await expect(zoomValue(page)).toHaveText('90%');
    await page.keyboard.press('Control+Equal');
    await page.keyboard.press('Control+Equal');
    await expect(zoomValue(page)).toHaveText('110%');
    await page.keyboard.press('Control+0');
    await expect(zoomValue(page)).toHaveText('100%');

    await card(page, /Adds the label one/).focus();
    await page.keyboard.press('Control+Minus');
    await expect(zoomValue(page)).toHaveText('100%');
  });

  // The editor offers 20 to 200 percent. From 40 up, every target meets the size of one (WCAG 2.5.8).
  // Below it the whole picture shrinks with the zoom, as a map does: the cards are a few pixels high
  // and cannot be pressed with any precision, so 20 and 30 percent are for looking at the shape of a
  // chain, and Fit or Control 0 are one press away. They are left out of the check on purpose.
  test('the targets of the canvas keep their size at every zoom from 40 to 200 percent', async ({ page }) => {
    await openRule(page, 'Target sizes');
    await canvasOf(page).focus();
    for (let zoom = 40; zoom <= 200; zoom += 10) {
      await page.keyboard.press('Control+0');
      const key = zoom < 100 ? 'Control+Minus' : 'Control+Equal';
      for (let i = 0; i < Math.abs(zoom - 100) / 10; i++) await page.keyboard.press(key);
      await expect(zoomValue(page)).toHaveText(`${zoom}%`);
      // A button that has scrolled half out of the canvas is not whole to a pointer, and axe says so.
      await page
        .getByRole('button', { name: /Add a step after step/ })
        .last()
        .scrollIntoViewIfNeeded();
      // The saved rule's row of tabs makes the screen taller than the window, so that scroll moved the
      // page too, and the bar at the top then covered the first card. The page goes back to the top.
      await page.evaluate(() => window.scrollTo(0, 0));
      await checkAccessibility(page);
    }
  });

  test('the empty part of the canvas is dragged to move the picture', async ({ page }) => {
    await openRule(page, 'Pan', manyActions);
    const canvas = canvasOf(page);
    const box = await boxOf(canvas);
    // Right of the cards, where nothing but the canvas is.
    const x = box.x + box.width - 40;
    const y = box.y + box.height / 2;
    expect(await canvas.evaluate((el) => el.scrollTop)).toBe(0);
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x, y - 120, { steps: 6 });
    await page.mouse.up();
    await expect.poll(() => canvas.evaluate((el) => el.scrollTop)).toBeGreaterThan(60);
  });
});

test.describe('Undo and Redo', () => {
  test('the buttons and the keys step through the changes, and say what they did', async ({ page }) => {
    await openRule(page, 'History');
    const undo = page.getByRole('button', { name: 'Undo the last change' });
    const redo = page.getByRole('button', { name: 'Redo the change' });
    await expect(undo).toHaveAttribute('aria-disabled', 'true');
    await expect(undo).toHaveAccessibleDescription('There is nothing to undo.');
    await expect(redo).toHaveAttribute('aria-disabled', 'true');
    // It stays on the screen and in the order of the keys, so it is pressed without the check for "enabled".
    await undo.click({ force: true });
    await expect(said(page)).toHaveText('');

    await card(page, /Adds the label two/).focus();
    await page.keyboard.press('Alt+ArrowDown');
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'three', 'two']);
    await expect(undo).not.toHaveAttribute('aria-disabled', 'true');
    await expect(page.getByText('Changes not saved')).toBeVisible();

    await undo.click();
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'two', 'three']);
    await expect(said(page)).toHaveText('Undone: moving Add a label.');
    await expect(redo).not.toHaveAttribute('aria-disabled', 'true');
    await expect(page.getByText('Changes not saved')).toHaveCount(0);

    await redo.click();
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'three', 'two']);
    await expect(said(page)).toHaveText('Redone: moving Add a label.');

    await card(page, /Adds the label two/).focus();
    await page.keyboard.press('Control+z');
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'two', 'three']);
    await page.keyboard.press('Control+Shift+z');
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'three', 'two']);
    await page.keyboard.press('Control+z');
    await page.keyboard.press('Control+y');
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'three', 'two']);
    await checkAccessibility(page);
  });

  test('a new change after Undo ends the Redo', async ({ page }) => {
    await openRule(page, 'Redo ends');
    await card(page, /Adds the label two/).focus();
    await page.keyboard.press('Alt+ArrowDown');
    await page.keyboard.press('Control+z');
    await expect(page.getByRole('button', { name: 'Redo the change' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
    await card(page, /Adds the label one/).focus();
    await page.keyboard.press('Alt+ArrowDown');
    await expect(page.getByRole('button', { name: 'Redo the change' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  test('typing in a field is one step, and Undo takes it back whole', async ({ page }) => {
    await openRule(page, 'Typing');
    await card(page, /Adds the label one/).click();
    const label = page.getByRole('textbox', { name: 'Label * (required)' });
    await label.focus();
    await label.pressSequentially('XYZ');
    await expect(label).toHaveValue('oneXYZ');

    await page.getByRole('button', { name: 'Undo the last change' }).click();
    await expect(label).toHaveValue('one');
    await expect(said(page)).toHaveText('Undone: changing Add a label.');
    await page.getByRole('button', { name: 'Redo the change' }).click();
    await expect(label).toHaveValue('oneXYZ');
  });

  test("Ctrl Z in a text field is the field's own, and the history of the rule is left alone", async ({
    page,
  }) => {
    await openRule(page, 'Own keys');
    await card(page, /Adds the label one/).click();
    const label = page.getByRole('textbox', { name: 'Label * (required)' });
    await label.focus();
    await label.pressSequentially('XYZ');
    await page.keyboard.press('Control+z');
    await expect(said(page)).toHaveText('');
    await expect(page.getByRole('button', { name: 'Redo the change' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  test('saving a saved rule keeps the history, and a change undone after a save is not saved', async ({
    page,
  }) => {
    await openRule(page, 'After save');
    await card(page, /Adds the label two/).focus();
    await page.keyboard.press('Alt+ArrowDown');
    await page.getByRole('button', { name: 'Save and switch on' }).click();
    await expect(page.getByText('On, Saved')).toBeVisible();
    const undo = page.getByRole('button', { name: 'Undo the last change' });
    await expect(undo).not.toHaveAttribute('aria-disabled', 'true');

    await undo.click();
    await expect.poll(() => labels(page)).toEqual(['', 'one', 'two', 'three']);
    await expect(page.getByText('Changes not saved')).toBeVisible();
  });
});
