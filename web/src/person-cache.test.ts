// SPDX-License-Identifier: Apache-2.0
import { beforeEach, expect, it, vi } from 'vitest';
import type { QueryClient } from '@tanstack/react-query';
import { ApiError } from './api';
import { appearanceQuery } from './appearance';
import { acceptSignIn, createPersonClient, forgetSession } from './person-cache';
import { endPerson, requestPerson } from './request-person';

class FakeStorage {
  private readonly items = new Map<string, string>();
  get length() {
    return this.items.size;
  }
  key(at: number) {
    return [...this.items.keys()][at] ?? null;
  }
  getItem(key: string) {
    return this.items.get(key) ?? null;
  }
  setItem(key: string, value: string) {
    this.items.set(key, value);
  }
  removeItem(key: string) {
    this.items.delete(key);
  }
  clear() {
    this.items.clear();
  }
}

const PAGE_KEY = ['page', 'page-1'];
const refusal = new ApiError(401, 'unauthenticated', 'Please log in.');
const signedIn = (id: string) => () => Promise.resolve({ user: { id } });

/** Asks who the person is, as every screen does; a refusal is for the app to show. */
const askMe = (client: QueryClient, queryFn: () => Promise<unknown>) =>
  client.fetchQuery({ queryKey: ['me'], queryFn }).catch(() => undefined);

async function clientOfAnna(): Promise<QueryClient> {
  const client = createPersonClient({ queries: { retry: false } });
  await askMe(client, signedIn('anna'));
  client.setQueryData(PAGE_KEY, 'a page only Anna may read');
  client.setQueryData(['me', 'drafts'], 'the drafts of Anna');
  client.setQueryData(appearanceQuery.queryKey, { name: 'Kenwerk' } as never);
  return client;
}

beforeEach(() => {
  vi.stubGlobal('localStorage', new FakeStorage());
  vi.stubGlobal('sessionStorage', new FakeStorage());
  endPerson();
});

it('drops every answer of a person when the server refuses the session', async () => {
  const client = await clientOfAnna();
  await askMe(client, () => Promise.reject(refusal));
  expect(client.getQueryData(PAGE_KEY)).toBeUndefined();
  expect(client.getQueryData(['me', 'drafts'])).toBeUndefined();
  expect(client.getQueryData(['me'])).toBeUndefined();
  // The app reads the refusal to go to the login screen, whose look is the same for everyone.
  expect(client.getQueryState(['me'])?.error).toBe(refusal);
  expect(client.getQueryData(appearanceQuery.queryKey)).toBeDefined();
});

it('drops every answer of a person when another one signed in', async () => {
  const client = await clientOfAnna();
  await askMe(client, signedIn('bob'));
  expect(client.getQueryData(PAGE_KEY)).toBeUndefined();
  expect(client.getQueryData(['me'])).toEqual({ user: { id: 'bob' } });
  // The tab goes on for Anna until the person chose, so nothing of hers is sent as Bob.
  expect(requestPerson()).toBe('anna');
});

it('gives the tab at once to the person who signs in on it', async () => {
  const client = await clientOfAnna();
  await acceptSignIn(client);
  await askMe(client, signedIn('bob'));
  expect(requestPerson()).toBe('bob');
  expect(client.getQueryData(PAGE_KEY)).toBeUndefined();
});

it('drops every answer when a session ends from idleness', async () => {
  const client = await clientOfAnna();
  forgetSession(client);
  expect(client.getQueryData(PAGE_KEY)).toBeUndefined();
  expect(sessionStorage.length).toBe(0);
  // A screen that closes now still sends as Anna; whoever signs in next gets the tab.
  expect(requestPerson()).toBe('anna');
  await askMe(client, signedIn('bob'));
  expect(requestPerson()).toBe('bob');
});

it('keeps the answers of the same person, also when the server fails', async () => {
  const client = await clientOfAnna();
  await askMe(client, signedIn('anna'));
  await askMe(client, () => Promise.reject(new ApiError(503, 'busy', 'Try again.')));
  expect(client.getQueryData(PAGE_KEY)).toBeDefined();
});

it('leaves the answers of the login screen when nobody was signed in', async () => {
  const client = createPersonClient({ queries: { retry: false } });
  client.setQueryData(['providers'], { password: true });
  await askMe(client, () => Promise.reject(refusal));
  expect(client.getQueryData(['providers'])).toEqual({ password: true });
});
