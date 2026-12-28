// SPDX-License-Identifier: Apache-2.0
// The answers a tab holds belong to one person. Every way in and out asks `GET /me`, so its
// answer decides here: a refusal ends the session, and another person than before takes nothing
// over. A screen therefore never has to think of it.
import { QueryCache, QueryClient, type DefaultOptions, type Query } from '@tanstack/react-query';
import { api, ApiError, type Me } from './api';
import { appearanceQuery } from './appearance';
import { forgetEndedSession, forgetPersonalData, takeOverBrowser } from './personal';
import { acceptPerson, endPerson, notePersonChanged, requestPerson } from './request-person';

type AnyQuery = Query<unknown, unknown, unknown>;

const ME_KEY = ['me'];

const isMe = (query: AnyQuery) => query.queryKey.length === 1 && query.queryKey[0] === 'me';

/** Drops every answer but that of `me`, and the look of the instance, which a visitor sees too. */
function dropAnswers(client: QueryClient, me: AnyQuery): void {
  const look = appearanceQuery.queryKey[0];
  client.removeQueries({ predicate: (query) => query !== me && query.queryKey[0] !== look });
  client.getMutationCache().clear();
}

/** Ends what this tab holds of a session, for an end that did not wait for the server's refusal. */
export function forgetSession(client: QueryClient): void {
  forgetEndedSession();
  client.clear();
  endPerson();
}

/** Forgets the person who logged out, drafts too. */
export function forgetPerson(client: QueryClient): void {
  forgetPersonalData();
  client.clear();
  endPerson();
}

/**
 * Gives the tab to whoever signed in on its own login screen. That was a choice, also when the tab
 * still worked for someone else, so nobody is asked about it.
 */
export async function acceptSignIn(client: QueryClient): Promise<void> {
  endPerson();
  await client.invalidateQueries({ queryKey: ME_KEY });
}

/** Who the server says is signed in on this tab. A failure to ask says nothing about it. */
async function whoIsHere(person: string): Promise<'same' | 'someone else' | 'nobody'> {
  try {
    // In the background, so looking at a tab does not keep a session alive.
    return (await api.poll<Me>('/me')).user.id === person ? 'same' : 'someone else';
  } catch (error) {
    return error instanceof ApiError && error.status === 401 ? 'nobody' : 'same';
  }
}

async function askWhoIsHere(client: QueryClient): Promise<void> {
  const person = requestPerson();
  if (person === null) return;
  const here = await whoIsHere(person);
  // Whoever signed in on this very tab meanwhile was asked for already.
  if (here === 'same' || requestPerson() !== person) return;
  // At once: the question below can fail, and the screen is not for the next person to see.
  if (here === 'someone else') notePersonChanged();
  // Only now through the query: its failure would take the place of the screen, and of unsaved text.
  await client.invalidateQueries({ queryKey: ME_KEY, exact: true });
}

/**
 * Asks who is signed in each time the tab is shown again, also out of the cache for Back and
 * Forward, so the screen of the person before goes at once and not with the next pulse.
 */
export function askWhenShown(client: QueryClient): void {
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') void askWhoIsHere(client);
  });
  window.addEventListener('pageshow', (event) => {
    if (event.persisted) void askWhoIsHere(client);
  });
}

/** What the app knows about whoever uses it. */
type Session =
  { is: 'loading' } | { is: 'over' } | { is: 'unknown'; error: unknown } | { is: 'open'; me: Me };

/**
 * Reads the answer to `GET /me`. A later failure other than a refusal, such as a connection that
 * just came back, keeps the last answer: the screen stays, with what was typed on it.
 */
export function sessionOf(asked: { data: Me | undefined; error: unknown }): Session {
  if (asked.error instanceof ApiError && asked.error.status === 401) return { is: 'over' };
  if (asked.data) return { is: 'open', me: asked.data };
  return asked.error ? { is: 'unknown', error: asked.error } : { is: 'loading' };
}

/** Makes the client of the app, whose answers go with the person they were given to. */
export function createPersonClient(defaultOptions: DefaultOptions): QueryClient {
  const queryCache = new QueryCache({
    onSuccess: (data, query) => {
      if (!isMe(query)) return;
      const { id } = (data as Me).user;
      if (!acceptPerson(id) || takeOverBrowser(id)) dropAnswers(client, query);
    },
    onError: (error, query) => {
      if (!isMe(query) || !(error instanceof ApiError) || error.status !== 401) return;
      forgetEndedSession();
      endPerson();
      // Without a person before, there is nothing to drop, and the login screen keeps its own answers.
      if (query.state.data === undefined) return;
      dropAnswers(client, query);
      query.setState({ data: undefined, dataUpdatedAt: 0 });
    },
  });
  const client = new QueryClient({ queryCache, defaultOptions });
  return client;
}
