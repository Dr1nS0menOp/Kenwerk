// SPDX-License-Identifier: Apache-2.0
// The entries of a create menu, drawn from the catalogue (spec 127, SPC-163, SPC-164): one line
// per entry, a line between the groups. The sidebar's plus draws an icon before each name; the
// top bar's arrow has never had icons, so it draws names alone and keeps its look.
import { Fragment, type ComponentType } from 'react';
import { useTranslation } from 'react-i18next';
import type { CreateEntry } from '../create-catalogue';
import { IconFileText, IconFolder, IconLink, IconLive, IconPage, IconSheet, IconSmartLink } from './icons';
import { MenuItem, MenuSeparator } from './menu';

const ENTRY_ICON_SIZE = 18;

/** The translation key of each entry's name. */
const ENTRY_NAME: Record<CreateEntry, string> = {
  template: 'createMenu.template',
  live: 'createMenu.live',
  page: 'createMenu.page',
  database: 'createMenu.database',
  smartLink: 'createMenu.smartLink',
  folder: 'createMenu.folder',
  link: 'createMenu.link',
  post: 'blog.newPost',
  space: 'home.newSpace',
};

/** The icon of each entry that has one in the sidebar's menu. */
const ENTRY_ICON: Partial<Record<CreateEntry, ComponentType<{ size?: number }>>> = {
  template: IconFileText,
  live: IconLive,
  page: IconPage,
  database: IconSheet,
  smartLink: IconSmartLink,
  folder: IconFolder,
  link: IconLink,
};

function iconOf(entry: CreateEntry) {
  return ENTRY_ICON[entry];
}

export function CreateEntries<Entry extends CreateEntry>({
  groups,
  onChoose,
  withIcons = false,
}: {
  groups: Entry[][];
  onChoose: (entry: Entry) => void;
  withIcons?: boolean;
}) {
  const { t } = useTranslation();
  return (
    <>
      {groups.map((group, index) => (
        <Fragment key={group.join()}>
          {index > 0 && <MenuSeparator />}
          {group.map((entry) => {
            const Icon = withIcons ? iconOf(entry) : undefined;
            const name = t(ENTRY_NAME[entry]);
            return (
              <MenuItem key={entry} onClick={() => onChoose(entry)}>
                {Icon ? (
                  <>
                    <Icon size={ENTRY_ICON_SIZE} /> {name}
                  </>
                ) : (
                  name
                )}
              </MenuItem>
            );
          })}
        </Fragment>
      ))}
    </>
  );
}
