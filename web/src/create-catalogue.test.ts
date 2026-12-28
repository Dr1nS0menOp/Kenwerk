// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { aiMenuOf, itemGroups, topBarGroups } from './create-catalogue';

const writer = { 'page.create': true };
const everything = { 'page.create': true, 'database.create': true, 'post.create': true };
const withDatabases = { databasesOn: true, ai: 'none' as const };
const noDatabases = { databasesOn: false, ai: 'none' as const };

describe('the AI in the create menu', () => {
  const helpOf = (ai: 'none' | 'connect' | 'write', can: Record<string, boolean> = writer) =>
    itemGroups({ can, databasesOn: false, ai })[0];

  it('stands first, before Start from template, once the person may write with it', () => {
    expect(helpOf('write')).toEqual(['writeAI', 'template']);
  });

  it('invites a system administrator to connect one in the same place', () => {
    expect(helpOf('connect')).toEqual(['connectAI', 'template']);
  });

  it('is absent, and breaks nothing, when a node of the release before says nothing of it', () => {
    expect(aiMenuOf({})).toEqual({ state: 'none' });
    expect(aiMenuOf(undefined)).toEqual({ state: 'none' });
    expect(aiMenuOf({ ai: { state: 'write', name: 'Scribe' } })).toEqual({ state: 'write', name: 'Scribe' });
  });

  it('is absent for everyone else', () => {
    expect(helpOf('none')).toEqual(['template']);
  });

  it('is absent where the person may not make a page', () => {
    expect(itemGroups({ can: { 'database.create': true }, databasesOn: true, ai: 'write' })).toEqual([
      ['database'],
    ]);
  });

  it('is the same in the top bar', () => {
    const groups = topBarGroups(
      { can: writer, databasesOn: false, ai: 'write' },
      { blog: false, canCreateSpace: false },
    );
    expect(groups[0]).toEqual(['writeAI', 'template']);
  });
});

describe('the entries of the create menu', () => {
  it('offers nothing to someone who may make nothing, and draws no line', () => {
    expect(itemGroups({ can: undefined, ...withDatabases })).toEqual([]);
    expect(itemGroups({ can: { 'page.edit': true }, ...withDatabases })).toEqual([]);
  });

  it('offers only a database to someone who may only make databases, with no line', () => {
    expect(itemGroups({ can: { 'database.create': true }, ...withDatabases })).toEqual([['database']]);
  });

  it('leaves the database out while that experimental part is off, whoever asks', () => {
    expect(itemGroups({ can: everything, ...noDatabases }).flat()).not.toContain('database');
    expect(itemGroups({ can: { 'database.create': true }, ...noDatabases })).toEqual([]);
  });

  it('keeps the order of SPC-163 in three groups: help, kinds, structure', () => {
    expect(itemGroups({ can: everything, ...withDatabases })).toEqual([
      ['template'],
      ['page', 'database', 'smartLink'],
      ['folder', 'link'],
    ]);
  });

  it('closes up the groups around one that has nothing to offer', () => {
    expect(itemGroups({ can: writer, ...noDatabases })).toEqual([
      ['template'],
      ['page', 'smartLink'],
      ['folder', 'link'],
    ]);
  });

  it('offers no template, page, smart link, folder or link without page.create', () => {
    const groups = itemGroups({ can: { 'database.create': true, 'post.create': true }, ...withDatabases });
    expect(groups.flat()).toEqual(['database']);
  });
});

describe('the live document entry', () => {
  const takesLive = { 'page.create': true, 'page.live': true };

  it('stands before Page where the space takes live documents', () => {
    expect(itemGroups({ can: takesLive, ...noDatabases })[1]).toEqual(['live', 'page', 'smartLink']);
  });

  it('is absent where the space refuses them or does not say', () => {
    expect(itemGroups({ can: { ...writer, 'page.live': false }, ...noDatabases }).flat()).not.toContain(
      'live',
    );
    expect(itemGroups({ can: writer, ...noDatabases }).flat()).not.toContain('live');
  });

  it('is absent without page.create', () => {
    expect(itemGroups({ can: { 'page.live': true }, ...noDatabases })).toEqual([]);
  });
});

describe('the whiteboard entry', () => {
  const takesBoards = { 'page.create': true, 'page.whiteboard': true };

  it('stands after the pages and databases where the space takes whiteboards', () => {
    expect(itemGroups({ can: takesBoards, ...noDatabases })[1]).toEqual(['page', 'whiteboard', 'smartLink']);
  });

  it('is absent where the space refuses them or does not say', () => {
    const refused = { ...writer, 'page.whiteboard': false };
    expect(itemGroups({ can: refused, ...noDatabases }).flat()).not.toContain('whiteboard');
    expect(itemGroups({ can: writer, ...noDatabases }).flat()).not.toContain('whiteboard');
  });

  it('is absent without page.create', () => {
    expect(itemGroups({ can: { 'page.whiteboard': true }, ...noDatabases })).toEqual([]);
  });
});

describe('the entries of the top bar', () => {
  const blogAndSpace = { blog: true, canCreateSpace: true };

  it('shows the same entries as the sidebar, then a line, Blog post and New space', () => {
    expect(topBarGroups({ can: everything, ...withDatabases }, blogAndSpace)).toEqual([
      ['template'],
      ['page', 'database', 'smartLink'],
      ['folder', 'link'],
      ['post', 'space'],
    ]);
  });

  it('draws no line before Blog post when the person may make nothing else', () => {
    expect(topBarGroups({ can: { 'post.create': true }, ...withDatabases }, blogAndSpace)).toEqual([
      ['post', 'space'],
    ]);
  });

  it('leaves Blog post out of a space with no blog, and New space out for who may not make one', () => {
    expect(
      topBarGroups({ can: everything, ...withDatabases }, { blog: false, canCreateSpace: false }).flat(),
    ).toEqual(['template', 'page', 'database', 'smartLink', 'folder', 'link']);
  });

  it('leaves Blog post out without post.create', () => {
    expect(
      topBarGroups({ can: writer, ...withDatabases }, { blog: true, canCreateSpace: false }).flat(),
    ).not.toContain('post');
  });

  it('offers only New space when there is no space to make anything in', () => {
    expect(topBarGroups({ can: undefined, ...withDatabases }, { blog: true, canCreateSpace: true })).toEqual([
      ['space'],
    ]);
  });

  it('offers nothing at all to someone who may make nothing', () => {
    expect(topBarGroups({ can: undefined, ...noDatabases }, { blog: false, canCreateSpace: false })).toEqual(
      [],
    );
  });
});
