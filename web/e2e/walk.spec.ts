// SPDX-License-Identifier: Apache-2.0
// What a walk through the real screens found (docs/handoff/2026-11-06-ui-test.md).
import type { Browser, Page } from '@playwright/test';
import {
  ADMIN,
  createUser,
  EDITOR,
  editorSettled,
  expect,
  grant,
  login,
  newSpace,
  publishedPage,
  test,
  unique,
  pageMenu,
  publishFromEditor,
} from './helpers';

const DESKTOP = { width: 1440, height: 900 };
const PHONE = { width: 390, height: 844 };
const NOT_FOUND = 'This page does not exist, or you cannot see it.';
const UNBROKEN_TITLE = `Unbroken${'y'.repeat(180)}`;

test.beforeEach(async ({ page }) => {
  await page.setViewportSize(DESKTOP);
  await login(page, ADMIN.email, ADMIN.password);
});

async function secondPerson(browser: Browser, email: string) {
  const context = await browser.newContext({ baseURL: process.env.BASE_URL ?? 'http://localhost:8080' });
  const other = await context.newPage();
  await login(other, email);
  return other;
}

const scrollsSideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);

/** Counts what the screen sends, for what a double click must not send twice. */
function countPosts(page: Page, path: RegExp) {
  const seen: string[] = [];
  page.on('request', (r) => {
    if (r.method() === 'POST' && path.test(new URL(r.url()).pathname)) seen.push(r.url());
  });
  return seen;
}

test('every placeholder in the administration fits its field', async ({ page }) => {
  for (const address of ['/admin/users', '/admin/templates']) {
    await page.goto(address);
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
    await expect(page.locator('main table')).toBeVisible();
    const cut = await page.locator('main input[placeholder]').evaluateAll((fields) => {
      const ruler = document.createElement('canvas').getContext('2d');
      return (fields as HTMLInputElement[])
        .filter((field) => {
          if (!ruler) return false;
          const style = getComputedStyle(field);
          ruler.font = `${style.fontSize} ${style.fontFamily}`;
          const room =
            field.clientWidth - parseFloat(style.paddingInlineStart) - parseFloat(style.paddingInlineEnd);
          return ruler.measureText(field.placeholder).width > room;
        })
        .map((field) => field.placeholder);
    });
    expect(cut).toEqual([]);
  }
});

test('a button on its own in a settings screen keeps the size of its words', async ({ page }) => {
  await page.goto('/admin/mail');
  const mail = await page.getByRole('button', { name: 'Send a test mail' }).boundingBox();
  expect(mail?.width ?? 0).toBeLessThan(400);
  await page.goto('/admin/settings');
  // The section offers Add while no example space exists and Remove while one does (spec 104).
  const example = await page
    .getByRole('button', { name: /^(Add example space|Remove the example space)$/ })
    .boundingBox();
  expect(example?.width ?? 0).toBeLessThan(400);
});

test('an address in the administration that does not exist says so', async ({ page }) => {
  await page.goto('/admin/nosuch');
  await expect(page.getByRole('alert')).toHaveText(NOT_FOUND);
  await expect(page.getByRole('heading', { name: 'Administration' })).toHaveCount(0);
});

test('someone without spaces is not told about a filter they never set', async ({ browser }) => {
  const email = `${unique('guest')}@example.com`;
  await createUser(browser, email, 'guest');
  const guest = await secondPerson(browser, email);
  await guest.goto('/spaces');
  await expect(guest.getByText('There are no spaces you can see yet.')).toBeVisible();
  await expect(guest.getByText('No space fits this filter.')).toHaveCount(0);
  await guest.context().close();
});

test('the tabs of the comments panel stay on one line', async ({ page }) => {
  const space = await newSpace(page, 'Panel tabs');
  const id = await publishedPage(page, space.id, 'Tabs', 'text');
  await page.goto(`/pages/${id}`);
  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Comments', exact: true }).click();
  const tabs = page.locator('.comments-panel [role="tab"]');
  await expect(tabs.first()).toBeVisible();
  const linesPerTab = await tabs.evaluateAll((all) =>
    all.map((tab) => {
      const words = document.createRange();
      words.selectNodeContents(tab);
      return new Set(Array.from(words.getClientRects()).map((line) => Math.round(line.top))).size;
    }),
  );
  expect(linesPerTab.filter((lines) => lines > 1)).toEqual([]);
  const panel = await page.locator('.comments-panel').boundingBox();
  const last = await tabs.last().boundingBox();
  expect((last?.x ?? 0) + (last?.width ?? 0)).toBeLessThanOrEqual((panel?.x ?? 0) + (panel?.width ?? 0));
});

test('the menu of a page uses the height of the window', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  const space = await newSpace(page, 'Long menu');
  const id = await publishedPage(page, space.id, 'Menu', 'text');
  await page.goto(`/pages/${id}`);
  await page.getByRole('button', { name: 'More actions' }).click();
  await expect(page.getByRole('menuitem', { name: 'Archive or delete' })).toBeInViewport({ ratio: 1 });
});

test('an empty list says it is empty, instead of showing only a head', async ({ page }) => {
  await page.route('**/api/v1/admin/groups', (route) =>
    route.request().method() === 'GET' ? route.fulfill({ json: { groups: [] } }) : route.fallback(),
  );
  await page.route('**/api/v1/admin/scim-tokens', (route) =>
    route.request().method() === 'GET' ? route.fulfill({ json: { tokens: [] } }) : route.fallback(),
  );
  // An empty section keeps the heading row of its table, with a block that says what goes here
  // and holds the one button that makes the first; the title row has none while empty (NAV-173).
  await page.goto('/admin/groups');
  await expect(page.getByText('No groups yet', { exact: true })).toBeVisible();
  await expect(page.getByRole('columnheader', { name: 'Members' })).toBeVisible();
  await expect(page.locator('main tbody tr')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'New group' })).toHaveCount(1);
  await expect(page.locator('.section-actions').getByRole('button')).toHaveCount(0);
  await page.goto('/admin/scim');
  await expect(page.getByText('No tokens yet.')).toBeVisible();
  await expect(page.locator('main table')).toHaveCount(0);
});

test('after publishing, the menu knows that the author watches the page', async ({ page }) => {
  const space = await newSpace(page, 'Watching');
  const created = await page.request.post('/api/v1/pages', {
    data: { space_id: space.id, parent_id: null, title: 'Mine' },
  });
  const { id } = (await created.json()) as { id: string };
  await page.goto(`/pages/${id}/edit`);
  await page.locator('.prose.editing').click();
  await editorSettled(page);
  await page.keyboard.type('Some text.');
  await publishFromEditor(page);
  await expect(page.getByRole('link', { name: 'Edit', exact: true })).toBeVisible();
  // The watch starts a moment after the publish, so someone may have to look twice.
  await expect(async () => {
    // Escape closes the sub-menu, then the menu, when a try before left them open.
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await pageMenu(page, 'Watch');
    await expect(page.getByRole('menuitemcheckbox', { name: 'This page', exact: true })).toBeChecked({
      timeout: 1000,
    });
  }).toPass();
});

test('a double click on Create makes one page', async ({ page }) => {
  const space = await newSpace(page, 'Double create');
  await page.goto(`/spaces/${space.key}`);
  const posts = countPosts(page, /\/api\/v1\/pages$/);
  await page.getByRole('banner').getByRole('button', { name: 'Create', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'New page' });
  await dialog.getByLabel('Title', { exact: true }).fill('Only once');
  await dialog.getByRole('button', { name: 'Create', exact: true }).dblclick();
  await expect(page.locator('.prose.editing')).toBeVisible();
  expect(posts).toHaveLength(1);
});

test('a double click on Post leaves one comment', async ({ page }) => {
  const space = await newSpace(page, 'Double post');
  const id = await publishedPage(page, space.id, 'Talk', 'text');
  await page.goto(`/pages/${id}`);
  const posts = countPosts(page, /\/comments$/);
  await page.locator('.comment-box .comment-input').click();
  await page.keyboard.type('Said once.');
  await page.getByRole('button', { name: 'Post', exact: true }).dblclick();
  await expect(page.getByRole('article').getByText('Said once.').first()).toBeVisible();
  expect(posts).toHaveLength(1);
  await page.locator('.comment-box .comment-input').last().click();
  await page.keyboard.type('And once more.');
  await page.getByRole('button', { name: 'Post', exact: true }).click();
  await expect(page.getByRole('article').getByText('And once more.')).toBeVisible();
});

test('a title without spaces stays inside the window', async ({ page }) => {
  const space = await newSpace(page, 'Long title');
  const id = await publishedPage(page, space.id, UNBROKEN_TITLE, 'text');
  await page.goto(`/pages/${id}`);
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  expect(await scrollsSideways(page)).toBe(false);
  await page.goto(`/spaces/${space.key}/content`);
  await expect(page.locator('#main').getByRole('link', { name: UNBROKEN_TITLE })).toBeVisible();
  expect(await scrollsSideways(page)).toBe(false);
});

test('the colours of a page status have names', async ({ page }) => {
  const space = await newSpace(page, 'Status colours');
  await page.goto(`/spaces/${space.key}/settings?section=statuses`);
  await expect(page.getByRole('heading', { name: 'Statuses and approvals', level: 1 })).toBeVisible();
  const options = await page.locator('main option').allTextContents();
  expect(options.filter((text) => text.startsWith('editor.'))).toEqual([]);
});

test('the button of a tall dialog stays in reach', async ({ page }) => {
  await page.goto('/');
  await page
    .getByRole('navigation', { name: 'Your places' })
    .getByRole('button', { name: 'Spaces', exact: true })
    .click();
  await page.getByRole('dialog', { name: 'Spaces' }).getByRole('button', { name: 'Create a space' }).click();
  const dialog = page.getByRole('dialog', { name: 'New space' });
  await expect(dialog.getByRole('button', { name: 'Create', exact: true })).toBeInViewport({ ratio: 1 });
});

test('the words on an empty page keep their distance from the sidebar', async ({ page }) => {
  const space = await newSpace(page, 'Empty start');
  const created = await page.request.post('/api/v1/pages', {
    data: { space_id: space.id, parent_id: null, title: 'Blank' },
  });
  const { id } = (await created.json()) as { id: string };
  await page.goto(`/pages/${id}/edit`);
  const hint = page.getByText('An empty page.');
  await expect(hint).toBeVisible();
  const inset = await hint.evaluate((node) => parseFloat(getComputedStyle(node).paddingInlineStart));
  expect(inset).toBeGreaterThan(0);
});

test('someone else in the editor does not push Publish onto a line of its own', async ({ page, browser }) => {
  const space = await newSpace(page, 'Two editors');
  const email = `${unique('second')}@example.com`;
  const id = await publishedPage(page, space.id, 'Shared', 'text');
  const userId = await createUser(browser, email);
  await grant(page, space.id, { type: 'user', id: userId }, EDITOR);
  await page.goto(`/pages/${id}/edit`);
  const other = await secondPerson(browser, email);
  await other.setViewportSize(DESKTOP);
  await other.goto(`/pages/${id}/edit`);
  await expect(other.getByText(/^Also editing/)).toBeVisible();
  const close = await other.getByRole('link', { name: 'Close' }).boundingBox();
  const publish = await other.getByRole('button', { name: 'Publish…', exact: true }).boundingBox();
  expect(Math.abs((close?.y ?? 0) - (publish?.y ?? 0))).toBeLessThan(8);
  await other.context().close();
});

test('on a phone, a word in a table stays whole and the table scrolls', async ({ page }) => {
  const space = await newSpace(page, 'Phone table');
  const cell = {
    type: 'tableCell',
    content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Handbook' }] }],
  };
  const row = { type: 'tableRow', content: [cell, cell, cell, cell, cell, cell] };
  const created = await page.request.post('/api/v1/pages', {
    data: { space_id: space.id, parent_id: null, title: 'Wide' },
  });
  const { id } = (await created.json()) as { id: string };
  const done = await page.request.post(`/api/v1/pages/${id}/publish`, {
    data: {
      title: 'Wide',
      document: { type: 'doc', content: [{ type: 'table', content: [row] }] },
      base_version: 0,
    },
  });
  expect(done.ok(), await done.text()).toBeTruthy();
  await page.setViewportSize(PHONE);
  await page.goto(`/pages/${id}`);
  const word = page.locator('.prose td p').first();
  await expect(word).toBeVisible();
  const lineHeight = await word.evaluate((node) => parseFloat(getComputedStyle(node).lineHeight));
  const box = await word.boundingBox();
  expect(box?.height ?? 0).toBeLessThan(lineHeight * 1.5);
  expect(await scrollsSideways(page)).toBe(false);
});

test('the People screen of a space shows a role made for the instance, not Viewer', async ({
  page,
  browser,
}) => {
  const space = await newSpace(page, 'Own roles');
  const name = unique('Contributor ');
  const role = await page.request.post('/api/v1/admin/roles', {
    data: { name, description: '', scope: 'space', permissions: ['space.view', 'page.create', 'page.edit'] },
  });
  expect(role.ok(), await role.text()).toBeTruthy();
  const { id: roleId } = (await role.json()) as { id: string };
  const email = `${unique('writer')}@example.com`;
  const id = await createUser(browser, email);
  const given = await page.request.put(`/api/v1/spaces/${space.id}/role-assignments`, {
    data: { subject: { type: 'user', id }, roles: [roleId] },
  });
  expect(given.ok(), await given.text()).toBeTruthy();
  await page.goto(`/spaces/${space.key}/people`);
  await expect(page.getByLabel(`Role of ${email.split('@')[0]}`).locator('option:checked')).toHaveText(name);
});

test('choosing another space for several pages lets go of the parent chosen before', async ({ page }) => {
  const from = await newSpace(page, 'Several from');
  const to = await newSpace(page, 'Several to');
  const old = await publishedPage(page, from.id, 'Old parent', 'x', from.home_page_id);
  await publishedPage(page, from.id, 'Traveller', 'x', from.home_page_id);
  await page.goto(`/pages/${old}`);
  await page.getByRole('button', { name: 'Order and view' }).click();
  await page.getByRole('menuitem', { name: 'Select pages' }).click();
  await page.getByRole('checkbox', { name: /Traveller/ }).check();
  await page.getByRole('group', { name: 'Select pages' }).getByRole('button', { name: 'Move' }).click();
  const dialog = page.getByRole('dialog', { name: 'Move 1 page' });
  await dialog.getByLabel('New parent').selectOption({ label: 'Old parent' });
  await dialog.getByLabel('Space').selectOption({ label: 'Several to' });
  await dialog.getByRole('button', { name: 'Move' }).click();
  await expect(page.getByText('Moved: 1. Failed: 0.')).toBeVisible();
  const tree = await page.request.get(`/api/v1/spaces/${to.id}/tree`);
  expect(((await tree.json()) as { pages: { title: string }[] }).pages.map((p) => p.title)).toContain(
    'Traveller',
  );
});

test('a copy opens without the dialog that made it', async ({ page }) => {
  const space = await newSpace(page, 'One copy');
  const id = await publishedPage(page, space.id, 'Original', 'x', space.home_page_id);
  await page.goto(`/pages/${id}`);
  await pageMenu(page, 'Copy');
  await page.getByRole('dialog', { name: 'Copy' }).getByRole('button', { name: 'Copy', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Copy of Original', level: 1 })).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('the copy dialog shows the title the copy really gets', async ({ page }) => {
  const space = await newSpace(page, 'Copied titles');
  const id = await publishedPage(page, space.id, 'Original', 'x', space.home_page_id);
  await publishedPage(page, space.id, 'Below', 'x', id);
  await page.goto(`/pages/${id}`);
  await pageMenu(page, 'Copy');
  const dialog = page.getByRole('dialog', { name: 'Copy' });
  await dialog.getByLabel('Include sub-pages').check();
  await expect(dialog.getByRole('list', { name: 'New titles' }).getByRole('listitem')).toHaveText([
    'Copy of Original',
    'Below',
  ]);
  await dialog.getByLabel('Add after').fill(' again');
  await expect(dialog.getByRole('list', { name: 'New titles' }).getByRole('listitem')).toHaveText([
    'Original again',
    'Below again',
  ]);
});

test('the trash forgets a row restored by its own button, and an error once the next action went well', async ({
  page,
}) => {
  const space = await newSpace(page, 'Trash choices');
  const parent = await publishedPage(page, space.id, 'Thrown parent', 'x', space.home_page_id);
  const child = await publishedPage(page, space.id, 'Thrown child', 'x', parent);
  for (const id of [child, parent])
    expect((await page.request.delete(`/api/v1/pages/${id}`)).ok()).toBeTruthy();
  await page.goto(`/spaces/${space.key}/trash`);
  await page.getByRole('checkbox', { name: 'Select Thrown parent' }).check();
  await page.getByRole('checkbox', { name: 'Select Thrown child' }).check();
  await page
    .getByRole('row', { name: /Thrown child/ })
    .getByRole('button', { name: 'Restore' })
    .click();
  await expect(page.getByRole('alert')).toContainText('The parent of this page is in the trash');
  await page
    .getByRole('row', { name: /Thrown parent/ })
    .getByRole('button', { name: 'Restore' })
    .click();
  await expect(page.getByRole('row', { name: /Thrown parent/ })).toHaveCount(0);
  await expect(page.getByRole('alert')).toHaveCount(0);
  const chosen = page.getByRole('group', { name: 'Actions on the selection' });
  await expect(chosen).toContainText('1 selected');
  await chosen.getByRole('button', { name: 'Restore' }).click();
  await expect(page.getByRole('row', { name: /Thrown child/ })).toHaveCount(0);
  await expect(chosen).toHaveCount(0);
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('a table with a column out of view does not make a phone scroll the whole page', async ({ page }) => {
  const space = await newSpace(page, 'Narrow tables');
  const gone = await publishedPage(page, space.id, 'Thrown away', 'x', space.home_page_id);
  expect((await page.request.delete(`/api/v1/pages/${gone}`)).ok()).toBeTruthy();
  await page.setViewportSize(PHONE);
  await page.goto(`/spaces/${space.key}/trash`);
  await expect(page.locator('main table')).toBeVisible();
  expect(await scrollsSideways(page)).toBe(false);
});

test('the names of spaces stay readable in the directory on a phone', async ({ page }) => {
  await newSpace(page, 'Readable names');
  await page.setViewportSize(PHONE);
  await page.goto('/spaces?q=Readable%20names');
  const link = page.locator('main table').getByRole('link', { name: 'Readable names' }).first();
  await expect(link).toBeVisible();
  // One line, or two when the room is short, and never a letter per line.
  const lines = await link.evaluate((e) => {
    return e.getBoundingClientRect().height / parseFloat(getComputedStyle(e).lineHeight);
  });
  expect(Math.round(lines)).toBeLessThanOrEqual(2);
});

test('a new rule nobody touched is left without a question, and a touched one asks', async ({ page }) => {
  const space = await newSpace(page, 'Untouched rule');
  await page.goto(`/spaces/${space.key}/settings/automation`);
  const create = page.getByRole('button', { name: 'Create rule', exact: true });
  await create.click();
  await expect(page.getByRole('heading', { name: 'When does this rule run?' })).toBeFocused();
  await page.getByRole('button', { name: 'Back to the rules' }).click();
  await expect(page).toHaveURL(new RegExp(`/spaces/${space.key}/settings/automation$`));
  await create.click();
  // Offered twice: as a suggestion and among all triggers.
  await page.getByRole('button', { name: 'Page published', exact: true }).first().click();
  await page.getByRole('button', { name: 'Back to the rules' }).click();
  await expect(page.getByRole('dialog', { name: 'Leave without saving?' })).toBeVisible();
});

test('the button for the rarer actions of People is called More', async ({ page }) => {
  const space = await newSpace(page, 'Named buttons');
  await page.goto(`/spaces/${space.key}/settings?section=people`);
  await page.locator('main').getByRole('button', { name: 'More', exact: true }).click();
  await expect(page.getByRole('menuitem', { name: 'Export as CSV' })).toBeVisible();
});

/** Refuses the changes to one address, as a server that is away for a moment does. */
async function refuseChanges(page: Page, path: RegExp, message: string) {
  await page.route(
    (url) => path.test(url.pathname),
    (route) =>
      route.request().method() === 'GET'
        ? route.continue()
        : route.fulfill({ status: 503, json: { error: { code: 'unavailable', message } } }),
  );
}

test('a menu entry the server refuses says so', async ({ page }) => {
  const space = await newSpace(page, 'Refused entries');
  await publishedPage(page, space.id, 'Refused page', 'x', space.home_page_id);
  await page.goto(`/spaces/${space.key}`);
  const cases = [
    { menu: 'More for this space', entry: 'Watch this space', path: /\/spaces\/[^/]+\/watch$/ },
    {
      menu: 'More for this space',
      entry: 'Tell me about every approval in this space',
      path: /\/approvals-digest$/,
    },
    { menu: 'Actions for Refused page', entry: 'Add to favourites', path: /\/pages\/[^/]+\/favourite$/ },
    // Whoever publishes a page watches it from then on.
    { menu: 'Actions for Refused page', entry: 'Stop watching this page', path: /\/pages\/[^/]+\/watch$/ },
  ];
  for (const { menu, entry, path } of cases) {
    // A message of its own each time, so the one before it cannot pass for it.
    const message = `Not now: ${entry}`;
    await refuseChanges(page, path, message);
    await page.getByRole('button', { name: menu }).click();
    await page.getByRole('menuitem', { name: entry }).click();
    await expect(page.locator('.toast-region')).toContainText(message);
  }
});

test('the trash names what it holds in words, and its boxes for what they do', async ({ page }) => {
  const space = await newSpace(page, 'Trash words');
  const id = await publishedPage(page, space.id, 'Thrown page', 'x', space.home_page_id);
  expect((await page.request.delete(`/api/v1/pages/${id}`)).ok()).toBeTruthy();
  await page.goto(`/spaces/${space.key}/trash`);
  await expect(
    page.getByRole('row', { name: /Thrown page/ }).getByRole('cell', { name: 'Page', exact: true }),
  ).toBeVisible();
  await expect(page.getByRole('columnheader', { name: 'Select', exact: true })).toBeAttached();
});

test('deleting a page at the top of a space leads to the space, and one below a page to that page', async ({
  page,
}) => {
  const space = await newSpace(page, 'After a delete');
  const top = await publishedPage(page, space.id, 'At the top', 'x');
  const parent = await publishedPage(page, space.id, 'Stays', 'x');
  const child = await publishedPage(page, space.id, 'Goes', 'x', parent);
  const remove = async (id: string) => {
    await page.goto(`/pages/${id}`);
    await pageMenu(page, 'Archive or delete', 'Delete');
    await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
  };
  await remove(top);
  await expect(page).toHaveURL(new RegExp(`/spaces/${space.key}$`));
  await remove(child);
  await expect(page).toHaveURL(new RegExp(`/pages/${parent}$`));
});

test('the browser tab names the screen, and a page by its title', async ({ page, browser }) => {
  const space = await newSpace(page, 'Tab titles');
  const id = await publishedPage(page, space.id, 'Named page', 'x', space.home_page_id);
  const person = await createUser(browser, `${unique('tabname')}@example.com`);
  const titles: [address: string, title: RegExp][] = [
    ['/search', /^Search · Kenwerk$/],
    ['/tasks', /^Your tasks · Kenwerk$/],
    ['/me/tokens', /^Tokens · Kenwerk$/],
    ['/admin/users', /^Users · Kenwerk$/],
    [`/spaces/${space.key}/trash`, /^Trash · Kenwerk$/],
    [`/spaces/${space.key}/settings?section=labels`, /^Labels · Kenwerk$/],
    [`/spaces/${space.key}/settings/automation`, /^Automation · Kenwerk$/],
    ['/labels/urgent', /^Label: urgent · Kenwerk$/],
    [`/people/${person}`, /^tabname.* · Kenwerk$/],
    [`/pages/${id}`, /^Named page · Kenwerk$/],
    [`/pages/${id}/history`, /^Version history · Named page · Kenwerk$/],
    [`/pages/${id}/edit`, /^Edit · Named page · Kenwerk$/],
  ];
  for (const [address, title] of titles) {
    await page.goto(address);
    await expect(page, address).toHaveTitle(title);
  }
  // Within the app, without loading it again: a page's name does not stay behind on the next screen.
  await page.goto(`/pages/${id}`);
  await expect(page).toHaveTitle(/^Named page/);
  await page.getByRole('button', { name: 'More for this space' }).click();
  await page.getByRole('menuitem', { name: 'Files' }).click();
  await expect(page).toHaveTitle(/^Files · Kenwerk$/);
  await page.goBack();
  await expect(page).toHaveTitle(/^Named page/);
});
