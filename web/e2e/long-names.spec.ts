// SPDX-License-Identifier: Apache-2.0
// A name without a space has no place to break. No screen may scroll sideways for it: the words
// break, or the part that cannot scrolls by itself (a table, a menu).
import type { Page } from '@playwright/test';
import { ADMIN_SECTIONS } from '../src/views/admin-sections';
import { SPACE_ENTRIES } from '../src/views/space-sections';
import { createNamedUser, expect, login, PASSWORD, SIGNED_FLOW, test, unique, paragraph } from './helpers';

/** Eighty characters and nowhere to break: wider than a phone, and than the text beside a sidebar. */
const LONG = 'Verantwoordelijkheidsverdelingsoverzicht'.repeat(2);
// A phone, the widest phone layout, and the narrowest layout with the sidebar beside the text.
const WIDTHS = [320, 577, 801];
const HEIGHT = 900;

interface Made {
  spaceKey: string;
  spaceId: string;
  pagePath: string;
  templateId: string;
  personId: string;
  groupId: string;
}

async function post<T>(page: Page, path: string, data: unknown): Promise<T> {
  const res = await page.request.post(`/api/v1${path}`, { data });
  expect(res.ok(), `${path}: ${await res.text()}`).toBeTruthy();
  return (await res.json()) as T;
}

/** A page with a long title, published, below `parent`. */
async function longPage(page: Page, spaceId: string, parent: string | null) {
  const made = await post<{ id: string }>(page, '/pages', {
    space_id: spaceId,
    parent_id: parent,
    title: LONG,
  });
  await post(page, `/pages/${made.id}/publish`, { title: LONG, document: paragraph(LONG), base_version: 0 });
  const read = await page.request.get(`/api/v1/pages/${made.id}`);
  return { id: made.id, address: ((await read.json()) as { address: string }).address };
}

/** One of everything a screen names, each with the long name. */
async function fill(page: Page, personId: string): Promise<Made> {
  const key = unique('LN');
  const space = await post<{ id: string; home_page_id: string }>(page, '/spaces', { key, name: LONG });
  const above = await longPage(page, space.id, null);
  const below = await longPage(page, space.id, above.id);
  const draft = await post<{ id: string }>(page, '/pages', { space_id: space.id, title: LONG });
  expect(draft.id).toBeTruthy();
  const group = await post<{ id: string }>(page, '/admin/groups', { name: unique(LONG) });
  const added = await page.request.put(`/api/v1/admin/groups/${group.id}/members/${personId}`);
  expect(added.ok(), await added.text()).toBeTruthy();
  const template = await post<{ id: string }>(page, `/spaces/${space.id}/templates`, {
    name: LONG,
    description: LONG,
    category: LONG.slice(0, 50),
    document: paragraph(LONG),
  });
  await post(page, '/admin/templates', { name: LONG, document: paragraph(LONG) });
  const definition = { trigger: { kind: 'page.published' }, actions: [{ type: 'add_label', label: 'tidy' }] };
  await post(page, '/admin/rules', { name: unique(LONG), enabled: false, definition });
  await post(page, '/admin/workflow-templates', { name: LONG, definition: SIGNED_FLOW });
  await post(page, `/pages/${below.id}/labels`, { label: LONG.toLowerCase().slice(0, 60) });
  const expires_at = new Date(Date.now() + 86_400_000).toISOString();
  await post(page, '/me/tokens', { name: LONG, scopes: ['content:read'], expires_at });
  await post(page, '/admin/invitations', {
    email: `${unique(LONG.slice(0, 30).toLowerCase())}@example.com`,
    type: 'member',
  });
  const allowed = await page.request.get('/api/v1/admin/outgoing-hosts');
  const { hosts } = (await allowed.json()) as { hosts: string[] };
  const also = await page.request.put('/api/v1/admin/outgoing-hosts', {
    data: { hosts: [...hosts, 'long-names.example.com'] },
  });
  expect(also.ok(), await also.text()).toBeTruthy();
  await post(page, '/admin/webhooks', {
    address: `https://long-names.example.com/${LONG}${LONG}`,
    events: ['page.published'],
    with_titles: false,
  });
  // The list of allowed hosts is the instance's, and other tests expect it as they left it. The webhook
  // stays on the screens without its host.
  await page.request.put('/api/v1/admin/outgoing-hosts', { data: { hosts } });
  const gone = await post<{ id: string }>(page, '/spaces', { key: unique('LG'), name: LONG });
  expect((await page.request.delete(`/api/v1/spaces/${gone.id}`)).ok()).toBeTruthy();
  // Seen, so that the start screen offers to pick up where the person left off.
  await page.goto(below.address);
  await expect(page.locator('main h1').first()).toBeVisible();
  return {
    spaceKey: key,
    spaceId: space.id,
    pagePath: below.address,
    templateId: template.id,
    personId,
    groupId: group.id,
  };
}

function screens(made: Made): string[] {
  const space = `/spaces/${made.spaceKey}`;
  const personal = ['/', '/people', `/people/${made.personId}`, `/groups/${made.groupId}`, '/recent'];
  const lists = ['/drafts', '/favourites', '/spaces', '/tasks', '/notifications', '/labels', '/me/tokens'];
  const search = [`/search?q=${LONG}`, `/search?q=${LONG}&type=space`];
  const inSpace = [
    '',
    '/overview',
    '/files',
    '/content',
    '/blog',
    '/archive',
    '/labels',
    '/templates',
    '/trash',
  ];
  const admin = ADMIN_SECTIONS.map((section) => `/admin/${section.id}`);
  // The filters of the list of people show their value in words, and a space has a long name.
  const filtered = [`/admin/users?space_id=${made.spaceId}&group_id=${made.groupId}`];
  const settings = SPACE_ENTRIES.map((entry) =>
    entry.path ? `${space}${entry.path}` : `${space}/settings?section=${entry.id}`,
  );
  return [
    ...personal,
    ...lists,
    ...search,
    made.pagePath,
    ...inSpace.map((part) => space + part),
    `/templates/${made.templateId}/edit`,
    `/templates/${made.templateId}/settings`,
    ...admin,
    ...filtered,
    ...settings,
  ];
}

/** Sets the banner, which stands on every screen, and gives what was there. */
async function banner(page: Page, text: string) {
  const look = await page.request.get('/api/v1/admin/settings/look');
  expect(look.ok(), await look.text()).toBeTruthy();
  const before = (await look.json()) as Record<string, unknown>;
  const put = await page.request.put('/api/v1/admin/settings/look', {
    data: { ...before, banner_text: text, banner_level: 'info' },
  });
  expect(put.ok(), await put.text()).toBeTruthy();
  return String(before.banner_text ?? '');
}

/** How far the page scrolls sideways, and the innermost elements that stick out. */
function overflow() {
  const width = document.documentElement.clientWidth;
  const beyond = document.documentElement.scrollWidth - width;
  if (beyond <= 0) return null;
  const clipped = (element: Element) => {
    for (let at = element.parentElement; at && at !== document.body; at = at.parentElement) {
      if (getComputedStyle(at).overflowX !== 'visible') return true;
    }
    return false;
  };
  const out = [...document.body.querySelectorAll('*')].filter(
    (element) => element.getBoundingClientRect().right > width + 1 && !clipped(element),
  );
  const innermost = out.filter(
    (element) => !out.some((other) => other !== element && element.contains(other)),
  );
  const name = (element: Element) => `${element.tagName.toLowerCase()}.${[...element.classList].join('.')}`;
  return {
    beyond,
    culprits: innermost.slice(0, 4).map((element) => {
      const path = [element.parentElement?.parentElement, element.parentElement, element];
      return path.map((e) => (e ? name(e) : '')).join(' > ');
    }),
  };
}

async function sideways(page: Page, addresses: string[]) {
  const found: string[] = [];
  for (const address of addresses) {
    await page.setViewportSize({ width: WIDTHS[0] ?? 320, height: HEIGHT });
    await page.goto(address);
    await page.waitForLoadState('networkidle');
    for (const width of WIDTHS) {
      await page.setViewportSize({ width, height: HEIGHT });
      const wide = await page.evaluate(overflow);
      if (wide) found.push(`${address} at ${width}: ${wide.beyond}px ${wide.culprits.join(' | ')}`);
    }
  }
  return found;
}

test('no screen scrolls sideways for a long name without a space', async ({ page, browser }) => {
  test.setTimeout(600_000);
  const email = `${unique('longname')}@example.com`;
  const personId = await createNamedUser(browser, email, LONG);
  const context = await browser.newContext({ baseURL: process.env.BASE_URL ?? 'http://localhost:8080' });
  await context.request.post('/api/v1/auth/login', { data: { email, password: PASSWORD } });
  const profile = await context.request.put('/api/v1/me/profile', {
    data: { job_title: LONG, department: LONG, location: LONG, about: LONG, visibility: {} },
  });
  expect(profile.ok(), await profile.text()).toBeTruthy();
  await context.close();

  await login(page, 'admin@example.com');
  const made = await fill(page, personId);
  const before = await banner(page, LONG);
  try {
    expect(await sideways(page, screens(made))).toEqual([]);
    // An open filter lists the names as well, on one line each: a longer one shows it.
    const name = LONG.repeat(2);
    const wider = await post<{ id: string }>(page, '/spaces', { key: unique('LW'), name });
    for (const width of WIDTHS) {
      await page.setViewportSize({ width, height: HEIGHT });
      await page.goto(`/admin/users?space_id=${wider.id}`);
      await page.getByRole('button', { name: /^Space:/ }).click();
      await expect(page.locator('.menu-list')).toBeVisible();
      expect(await page.evaluate(overflow), `the open filter at ${width}`).toBeNull();
    }
  } finally {
    await banner(page, before);
  }
});
