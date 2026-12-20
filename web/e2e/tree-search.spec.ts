// SPDX-License-Identifier: Apache-2.0
// Spec 028: search in the middle of the bar, and a tree that loads what is opened. Spec 080:
// the rebuilt results screen. Spec 086: the People, Spaces and Tasks tabs. Spec 087: the words of
// captions.
import type { Page } from '@playwright/test';
import {
  ADMIN,
  checkAccessibility,
  createNamedUser,
  expect,
  login,
  newSpace,
  paragraph,
  publishedPage,
  test,
  unique,
} from './helpers';

/** Five levels: the start of a tree brings three, so the last ones have to be asked for. */
async function deepTree(page: Page) {
  const space = await newSpace(page, 'Deep space');
  const one = await publishedPage(page, space.id, 'Level one', 'x');
  const two = await publishedPage(page, space.id, 'Level two', 'x', one);
  const three = await publishedPage(page, space.id, 'Level three', 'x', two);
  const four = await publishedPage(page, space.id, 'Level four', 'x', three);
  const five = await publishedPage(page, space.id, 'Level five', 'x', four);
  return { space, one, three, four, five };
}

const tree = (page: Page) => page.getByRole('navigation', { name: 'Pages' });

/** The tree starts folded from the first level (spec 033), so the first two levels are opened by hand. */
async function openToLevelThree(page: Page) {
  await tree(page).getByRole('button', { name: 'Level one', exact: true }).click();
  await tree(page).getByRole('button', { name: 'Level two', exact: true }).click();
  await expect(tree(page).getByRole('link', { name: 'Level three' })).toBeVisible();
}

test.beforeEach(async ({ page }) => {
  await login(page, ADMIN.email, ADMIN.password);
});

test('a branch that did not come with the start loads when it opens', async ({ page }) => {
  const { space, one } = await deepTree(page);
  await page.goto(`/pages/${one}`);
  await openToLevelThree(page);
  await expect(tree(page).getByRole('link', { name: 'Level four' })).toHaveCount(0);
  const asked = page.waitForRequest((r) => r.url().includes(`/spaces/${space.id}/tree/branches?parent=`));
  await tree(page).getByRole('button', { name: 'Level three', exact: true }).click();
  await asked;
  await expect(tree(page).getByRole('link', { name: 'Level four' })).toBeVisible();
});

test('a page far down opens with the way to it in the tree', async ({ page }) => {
  const { five } = await deepTree(page);
  await page.goto(`/pages/${five}`);
  await expect(tree(page).locator('a[aria-current="page"]')).toHaveText('Level five');
  await expect(tree(page).getByRole('link', { name: 'Level four' })).toBeVisible();
});

test('the filter finds a page the tree has not loaded', async ({ page }) => {
  const { one } = await deepTree(page);
  await page.goto(`/pages/${one}`);
  await expect(tree(page).getByRole('link', { name: 'Level four' })).toHaveCount(0);
  await page.getByRole('searchbox', { name: 'Filter pages' }).fill('five');
  await expect(tree(page).getByRole('link', { name: 'Level five' })).toBeVisible();
  await expect(tree(page).getByRole('link', { name: 'Level four' })).toBeVisible();
  await page.getByRole('searchbox', { name: 'Filter pages' }).fill('');
  await expect(tree(page).getByRole('link', { name: 'Level five' })).toHaveCount(0);
});

test('the filter and the A to Z view of a small space ask the server nothing (BW2)', async ({ page }) => {
  const space = await newSpace(page, 'Small filter space');
  const parent = await publishedPage(page, space.id, 'Handbook', 'x');
  const child = await publishedPage(page, space.id, 'Holiday plan', 'x', parent);
  await publishedPage(page, space.id, 'Unrelated', 'x');
  await page.goto(`/pages/${child}`);
  await expect(tree(page).getByRole('link', { name: 'Unrelated' })).toBeVisible();

  const asked: string[] = [];
  page.on('request', (r) => {
    if (r.url().includes('/tree/find')) asked.push(r.url());
  });
  await page.getByRole('searchbox', { name: 'Filter pages' }).fill('holiday');
  await expect(tree(page).getByRole('link', { name: 'Holiday plan' })).toBeVisible();
  await expect(tree(page).getByRole('link', { name: 'Handbook' })).toBeVisible();
  await expect(tree(page).getByRole('link', { name: 'Unrelated' })).toHaveCount(0);
  await page.getByRole('searchbox', { name: 'Filter pages' }).fill('');
  await page.getByRole('button', { name: 'Order and view' }).click();
  await page.getByRole('menuitemradio', { name: 'A to Z' }).click();
  await expect(tree(page).getByRole('link')).toHaveText(['Handbook', 'Holiday plan', 'Unrelated']);
  // Past the pause of the search, so a late request would have shown by now.
  await page.waitForTimeout(700);
  expect(asked, 'every row was held, so nothing was asked').toEqual([]);

  await page.getByRole('button', { name: 'Order and view' }).click();
  await page.getByRole('menuitemradio', { name: 'Tree' }).click();
});

test('a new page shows up in a branch that was loaded by hand', async ({ page }) => {
  const { space, one, four } = await deepTree(page);
  await page.goto(`/pages/${one}`);
  await openToLevelThree(page);
  await tree(page).getByRole('button', { name: 'Level three', exact: true }).click();
  await expect(tree(page).getByRole('link', { name: 'Level four' })).toBeVisible();
  await tree(page).getByRole('button', { name: 'Level four', exact: true }).click();
  await expect(tree(page).getByRole('link', { name: 'Level five' })).toBeVisible();
  await publishedPage(page, space.id, 'Level five too', 'x', four);
  await page.reload();
  await expect(tree(page).getByRole('link', { name: 'Level five too' })).toBeVisible();
});

test('the search box stands in the middle of the bar', async ({ page }) => {
  await page.setViewportSize({ width: 1920, height: 1000 });
  await page.goto('/');
  const box = await page.getByRole('search').boundingBox();
  const middle = (box?.x ?? 0) + (box?.width ?? 0) / 2;
  expect(Math.abs(middle - 960)).toBeLessThan(100);
  expect(box?.width ?? 0).toBeGreaterThan(400);
});

test('typing answers in the box, and Enter goes to all results', async ({ page }) => {
  const space = await newSpace(page, 'Search space');
  const word = unique('harbour');
  await publishedPage(page, space.id, `The ${word} plan`, 'x');
  await page.goto('/');
  const box = page.getByRole('combobox', { name: 'Search' });
  await box.fill(word);
  await expect(page.getByRole('option', { name: new RegExp(`The ${word} plan`) })).toBeVisible();
  await box.press('Enter');
  await expect(page).toHaveURL(new RegExp(`/search\\?q=${word}`));
  await expect(page.getByRole('link', { name: `The ${word} plan` })).toBeVisible();
  await checkAccessibility(page);
});

/** Counts the requests of the quick list the page sends from now on. */
function countQuickRequests(page: Page) {
  const seen = { count: 0, failed: 0 };
  page.on('request', (r) => {
    if (r.url().includes('/api/v1/search/quick')) seen.count++;
  });
  page.on('requestfailed', (r) => {
    if (r.url().includes('/api/v1/search/quick')) seen.failed++;
  });
  return seen;
}

test('one letter asks the server nothing, and two letters ask once (BW2)', async ({ page }) => {
  await page.goto('/');
  const box = page.getByRole('combobox', { name: 'Search' });
  const quick = countQuickRequests(page);
  await box.click();
  await box.pressSequentially('q');
  await page.waitForTimeout(900);
  expect(quick.count).toBe(0);
  await box.pressSequentially('u');
  await expect.poll(() => quick.count).toBe(1);
  await page.waitForTimeout(600);
  expect(quick.count).toBe(1);
});

test('a word typed at speed asks the server once, and a pause only once more (BW2)', async ({ page }) => {
  const space = await newSpace(page, 'Typing space');
  const word = unique('harbourlight');
  await publishedPage(page, space.id, `The ${word} plan`, 'x');
  await page.goto('/');
  const box = page.getByRole('combobox', { name: 'Search' });
  const quick = countQuickRequests(page);
  await box.click();
  await box.pressSequentially(word, { delay: 90 });
  await expect(page.getByRole('option', { name: new RegExp(`The ${word} plan`) })).toBeVisible();
  expect(quick.count).toBe(1);
  expect(quick.failed).toBe(0);
});

test('a search that is typed past is ended on the wire and shows no failure (BW2)', async ({ page }) => {
  await page.goto('/');
  await page.route('**/api/v1/search/quick?q=ab', async (route) => {
    // Held until the page gives up on it: the person has typed on.
    await new Promise((resolve) => setTimeout(resolve, 4000));
    await route.abort().catch(() => undefined);
  });
  const box = page.getByRole('combobox', { name: 'Search' });
  const quick = countQuickRequests(page);
  await box.click();
  await box.pressSequentially('ab');
  await expect.poll(() => quick.count).toBe(1);
  await box.pressSequentially('c');
  await expect.poll(() => quick.count).toBe(2);
  // The first request ended when the person typed on, and that is not shown as a failure.
  await expect.poll(() => quick.failed).toBe(1);
  await expect(page.getByText('Searching failed')).toHaveCount(0);
});

test('the first key already shows a page the person visited, without asking the server (BW2)', async ({
  page,
}) => {
  const space = await newSpace(page, 'First key space');
  const word = unique('zephyr');
  const id = await publishedPage(page, space.id, `The ${word} plan`, 'x');
  await page.goto(`/pages/${id}`);
  await expect(page.getByRole('heading', { name: `The ${word} plan` })).toBeVisible();
  await page.goto('/');
  const quick = countQuickRequests(page);
  const box = page.getByRole('combobox', { name: 'Search' });
  await box.click();
  await box.pressSequentially('z');
  await expect(page.getByRole('option', { name: new RegExp(`The ${word} plan`) })).toBeVisible();
  await page.waitForTimeout(700);
  expect(quick.count).toBe(0);
});

test('the marked row stays with its page when the answer of the server puts another row before it (BW2)', async ({
  page,
}) => {
  const space = await newSpace(page, 'Marked row space');
  const word = unique('zephyr');
  const title = `The ${word} plan`;
  const id = await publishedPage(page, space.id, title, 'x');
  await page.goto(`/pages/${id}`);
  await expect(page.getByRole('heading', { name: title })).toBeVisible();
  await page.goto('/');
  // The server answers late and with one more page in front, so the local row changes place.
  await page.route('**/api/v1/search/quick?**', async (route) => {
    const real = await route.fetch();
    const body = (await real.json()) as { pages: { page_id: string; title: string }[] };
    await new Promise((resolve) => setTimeout(resolve, 1500));
    const first = body.pages[0];
    if (!first) throw new Error('the search found nothing, so there is no row to put one before');
    const other = {
      ...first,
      page_id: '00000000-0000-4000-8000-000000000001',
      title: `Another ${word} page`,
    };
    await route.fulfill({ response: real, json: { ...body, pages: [other, ...body.pages] } });
  });
  const box = page.getByRole('combobox', { name: 'Search' });
  await box.click();
  await box.pressSequentially(word);
  const mine = page.getByRole('option', { name: new RegExp(title) });
  await expect(mine).toBeVisible();
  await box.press('ArrowDown');
  await expect(mine).toHaveAttribute('aria-selected', 'true');

  const other = page.getByRole('option', { name: new RegExp(`Another ${word} page`) });
  await expect(other).toBeVisible();
  await expect(mine).toHaveAttribute('aria-selected', 'true');
  await expect(other).toHaveAttribute('aria-selected', 'false');
});

test('a word that only a comment holds is still found', async ({ page }) => {
  const space = await newSpace(page, 'Comment space');
  const pageId = await publishedPage(page, space.id, 'Quiet page', 'x');
  const word = unique('quartermaster');
  const res = await page.request.post(`/api/v1/pages/${pageId}/comments`, {
    data: { body: paragraph(`About ${word}`) },
  });
  expect(res.status(), await res.text()).toBe(201);
  await page.goto(`/search?q=${word}`);
  await expect(page.getByRole('heading', { name: 'In comments' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Quiet page' })).toBeVisible();
});

test('a search that finds nothing offers wider searches as links in its text', async ({ page }) => {
  const space = await newSpace(page, 'Empty search space');
  const word = unique('lighthouse');
  await publishedPage(page, space.id, `The ${word} plan`, 'x');
  await page.goto(`/search?q=${word}+label:nolabelhere`);
  await expect(page.getByRole('heading', { name: `No pages found for “${word}”` })).toBeVisible();
  await expect(page.getByRole('region', { name: /No pages found/ }).getByRole('button')).toHaveCount(0);
  await expect(page.getByRole('link', { name: /How search works/ })).toHaveAttribute('target', '_blank');
  await checkAccessibility(page);
  await page.getByRole('link', { name: 'search without the filters' }).click();
  await expect(page).toHaveURL(new RegExp(`/search\\?q=${word}$`));
  await expect(page.getByRole('link', { name: `The ${word} plan` })).toBeVisible();
});

test('each result shows the mark of its kind', async ({ page }) => {
  const space = await newSpace(page, 'Kinds space');
  const word = unique('meadow');
  await publishedPage(page, space.id, `A ${word} page`, 'x');
  await page.goto(`/search?q=${word}`);
  const row = page.getByRole('listitem').filter({ hasText: `A ${word} page` });
  await expect(row.getByRole('img', { name: 'Page' })).toBeVisible();
});

test('results narrow to the pages below a chosen page', async ({ page }) => {
  const space = await newSpace(page, 'Branch search space');
  const word = unique('orchard');
  const parent = await publishedPage(page, space.id, `Parent ${word}`, 'the parent');
  await publishedPage(page, space.id, 'Child in the branch', word, parent);
  await publishedPage(page, space.id, 'Elsewhere in the space', word);
  await page.goto(`/search?q=${word}`);
  await expect(page.getByRole('link', { name: 'Elsewhere in the space' })).toBeVisible();
  await page.getByRole('searchbox', { name: 'Below a page' }).fill(`Parent ${word}`);
  await page.getByRole('button', { name: `Parent ${word}` }).click();
  await expect(page).toHaveURL(new RegExp(`below=${parent}`));
  await expect(page.getByRole('link', { name: 'Child in the branch' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Elsewhere in the space' })).toHaveCount(0);
});

test('several people narrow the results, each with a chip of their own', async ({ page, browser }) => {
  const first = await createNamedUser(browser, `${unique('wren')}@example.com`, 'Wren Example');
  const second = await createNamedUser(browser, `${unique('lark')}@example.com`, 'Lark Example');
  await page.goto(`/search?q=anything&contributor=${first}&contributor=${second}`);
  const chips = page.getByRole('list', { name: 'Written or edited by' });
  await expect(chips.getByRole('listitem')).toHaveCount(2);
  await chips.getByRole('button', { name: 'Remove Wren Example' }).click();
  await expect(chips.getByRole('listitem')).toHaveCount(1);
  await expect(page).toHaveURL(new RegExp(`contributor=${second}`));
  await expect(page).not.toHaveURL(new RegExp(`contributor=${first}`));
});

test('a task is found on the Tasks tab, with the page it stands on', async ({ page }) => {
  const space = await newSpace(page, 'Task search space');
  const word = unique('lanternfish');
  const pageId = await publishedPage(page, space.id, 'Boat chores', 'x');
  const task = {
    type: 'taskList',
    content: [
      {
        type: 'taskItem',
        attrs: { checked: false },
        content: [paragraph(`Paint the ${word} hull`).content[0]],
      },
    ],
  };
  const res = await page.request.post(`/api/v1/pages/${pageId}/publish`, {
    data: { title: 'Boat chores', base_version: 1, document: { type: 'doc', content: [task] } },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  await page.goto(`/search?q=${word}`);
  await page.getByRole('tab', { name: 'Tasks' }).click();
  await expect(page).toHaveURL(/tab=tasks/);
  const row = page.getByRole('listitem').filter({ hasText: word });
  await expect(row.getByRole('img', { name: 'Open task' })).toBeVisible();
  await expect(row.getByRole('link', { name: 'On Boat chores' })).toHaveAttribute('href', `/pages/${pageId}`);
  await checkAccessibility(page);
});

test('the People tab finds the start of any word of a name, and says when it finds nobody', async ({
  page,
  browser,
}) => {
  const last = unique('saltmarsh');
  await createNamedUser(browser, `${last}@example.com`, `Wren ${last}`);
  await page.goto(`/search?q=${last.slice(0, 6)}&tab=people`);
  await expect(page.getByRole('link', { name: `Wren ${last}` })).toBeVisible();
  await page.goto(`/search?q=${last.slice(2, 8)}&tab=people`);
  await expect(
    page.getByRole('heading', { name: `No people found for “${last.slice(2, 8)}”` }),
  ).toBeVisible();
  await checkAccessibility(page);
  await page.getByRole('link', { name: 'search pages and blog posts' }).click();
  await expect(page).not.toHaveURL(/tab=/);
});

test('the Spaces tab shows each space with its badge, or the screen of nothing found', async ({ page }) => {
  const name = `Harbour ${unique('dock')}`;
  await newSpace(page, name);
  await page.goto(`/search?q=${encodeURIComponent(name)}&tab=spaces`);
  await expect(page.getByRole('listitem').filter({ hasText: name }).locator('.space-badge')).toBeVisible();
  await page.goto(`/search?q=${unique('nowhere')}&tab=spaces`);
  await expect(page.getByRole('heading', { name: /No spaces found/ })).toBeVisible();
});

test('a page whose only matching word is in a table caption is found from the results screen', async ({
  page,
}) => {
  const space = await newSpace(page, 'Caption space');
  const word = unique('captionword');
  const created = await page.request.post('/api/v1/pages', {
    data: { space_id: space.id, title: 'Measured values' },
  });
  expect(created.status(), await created.text()).toBe(201);
  const { id } = (await created.json()) as { id: string };
  const cell = { type: 'tableCell', content: [paragraph('cell').content[0]] };
  const table = {
    type: 'table',
    attrs: { caption: `Values of ${word}` },
    content: [{ type: 'tableRow', content: [cell] }],
  };
  const done = await page.request.post(`/api/v1/pages/${id}/publish`, {
    data: { title: 'Measured values', document: { type: 'doc', content: [table] }, base_version: 0 },
  });
  expect(done.ok(), await done.text()).toBe(true);
  await page.goto(`/search?q=${word}`);
  await expect(page.getByRole('link', { name: 'Measured values' })).toBeVisible();
});
