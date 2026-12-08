// SPDX-License-Identifier: Apache-2.0
// The small icon of a trigger or an action on the card of a template (PLT-123): one icon for each
// family of kinds, from the drawings the app already has.
import type { ReactElement } from 'react';
import {
  IconAction,
  IconArchive,
  IconAttach,
  IconAutomation,
  IconBell,
  IconBlog,
  IconClock,
  IconComment,
  IconCopy,
  IconExternal,
  IconEye,
  IconFolder,
  IconLink,
  IconLock,
  IconMail,
  IconMention,
  IconMove,
  IconPage,
  IconPeople,
  IconPerson,
  IconSearch,
  IconSheet,
  IconStatus,
  IconTask,
  IconTrash,
} from '../../components/icons';
import type { CardTile } from './templates-model';

type Draw = (props: { size?: number }) => ReactElement;

/** The icon of a trigger, by the family of its kind: pages, blog posts, tasks, files, people, spaces. */
const TRIGGER_FAMILIES: [prefix: string, icon: Draw][] = [
  ['schedule', IconClock],
  ['incoming', IconLink],
  ['person.', IconMention],
  ['blog.', IconBlog],
  ['task.', IconTask],
  ['attachment.', IconAttach],
  ['group.', IconPeople],
  ['space.', IconFolder],
  ['page.commented', IconComment],
  ['page.', IconPage],
];

const ACTION_ICONS: Record<string, Draw> = {
  find_pages: IconSearch,
  add_label: IconStatus,
  remove_label: IconStatus,
  set_status: IconStatus,
  add_comment: IconComment,
  notify: IconBell,
  email: IconMail,
  assign_task: IconTask,
  add_watcher: IconEye,
  remove_watcher: IconEye,
  archive: IconArchive,
  delete: IconTrash,
  copy: IconCopy,
  move: IconMove,
  restrict: IconLock,
  set_owner: IconPerson,
  new_from_template: IconSheet,
  webhook: IconExternal,
  chat: IconComment,
};

export function iconOf(tile: CardTile): Draw {
  if (tile.kind === 'action') return ACTION_ICONS[tile.type] ?? IconAction;
  return TRIGGER_FAMILIES.find(([prefix]) => tile.type.startsWith(prefix))?.[1] ?? IconAutomation;
}
