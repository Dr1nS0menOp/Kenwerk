// SPDX-License-Identifier: Apache-2.0
// The name of the screen at an address, for the title of the browser tab (NAV-011). A page, a person,
// a group and a label are named by their own screen, which knows them once they are loaded.
import { match } from './router';
import { accountNameKey, accountSectionAt } from './views/account-sections';
import { adminSection, sectionNameKey } from './views/admin-sections';
import { entryNameKey, SPACE_ENTRIES, spaceEntryAt } from './views/space-sections';

/** Screens with an address of their own that no list of sections holds, with the key of their name. */
const SCREENS: readonly (readonly [pattern: string, nameKey: string])[] = [
  ['/search', 'search.title'],
  ['/people', 'people.title'],
  ['/notifications', 'notifications.title'],
  ['/me/watching', 'watching.title'],
  ['/drafts', 'nav.drafts'],
  ['/tasks', 'tasks.title'],
  ['/recent', 'recent.title'],
  ['/favourites', 'favourites.title'],
  ['/spaces', 'directory.title'],
  ['/labels', 'organise.labels'],
  ['/blog', 'blog.title'],
  ['/exports/:id', 'exchange.export'],
  ['/templates/:id/settings', 'templates.title'],
  ['/templates/:id/edit', 'templates.title'],
  ['/rules/:id', entryNameKey('automation')],
  ['/rules/:id/:tab', entryNameKey('automation')],
  ['/spaces/:key/overview', 'space.overview'],
  ['/spaces/:key/files', 'files.title'],
  ['/spaces/:key/release', entryNameKey('published')],
  ['/spaces/:key/people', 'access.peopleTitle'],
  ['/spaces/:key/blog', 'blog.title'],
  ['/spaces/:key/archive', 'organise.archive'],
  ['/spaces/:key/labels', 'organise.labels'],
  ['/spaces/:key/templates', 'templates.title'],
  ['/spaces/:key/settings/webhooks', 'webhooks.title'],
  ['/spaces/:key/settings/automation/:tab', entryNameKey('automation')],
  ['/admin/automation/:tab', sectionNameKey('automation')],
];

/** The section of space settings that opens when the address names none. */
const FIRST_SPACE_SECTION = 'details';

/** The translation key of the name of the screen at an address, or null where the screen names itself. */
export function screenNameKey(pathname: string, section: string | null): string | null {
  const account = accountSectionAt(pathname);
  if (account) return accountNameKey(account.id);
  const known = SCREENS.find(([pattern]) => match(pattern, pathname));
  if (known) return known[1];
  const admin = pathname === '/admin' ? adminSection('summary') : adminTabAt(pathname);
  if (admin) return sectionNameKey(admin.id);
  if (match('/spaces/:key/settings', pathname)) {
    return entryNameKey(spaceEntryAt(section ?? FIRST_SPACE_SECTION)?.id ?? FIRST_SPACE_SECTION);
  }
  const entry = SPACE_ENTRIES.find((e) => e.path && match(`/spaces/:key${e.path}`, pathname));
  return entry ? entryNameKey(entry.id) : null;
}

function adminTabAt(pathname: string) {
  const tab = match('/admin/:tab', pathname)?.tab;
  return tab ? adminSection(tab) : undefined;
}
