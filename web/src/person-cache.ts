// SPDX-License-Identifier: Apache-2.0
// The answers a tab holds belong to one person. Every way in and out asks `GET /me`, so its
// answer decides here: a refusal ends the session, and another person than before takes nothing
// over. A screen therefore never has to think of it.
import { QueryCache, QueryClient, type DefaultOptions, type Query } from '@tanstack/react-query';
import { ApiError, type Me } from './api';
import { appearanceQuery } from './appearance';
import { forgetEndedSession, forgetPersonalData, takeOverBrowser } from './personal';
import { acceptPerson, endPerson } from './request-person';

type AnyQuery = Query<unknown, unknown, unknown>;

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
  await client.invalidateQueries({ queryKey: ['me'] });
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
