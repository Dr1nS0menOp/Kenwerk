// SPDX-License-Identifier: Apache-2.0
// Starting a rule by hand on a page, from the More menu and from a button in the text (spec 121,
// D199 to D203): which rules there are, one run per press, and what became of it.
import { useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError } from '../api';
import { randomId } from '../random-id';
import { useToast } from './toast';

const ASK_AGAIN_MS = 1000;
const MAX_QUESTIONS = 15;
const BAD_REQUEST = 400;
const NOT_FOUND = 404;

/** What the steps of a rule change on the page someone looks at; each part has a question of its own. */
const CHANGED_BY_A_RUN = ['page', 'page-labels', 'comments'] as const;

export interface PageRule {
  id: string;
  name: string;
}

/** What the editor knows of the rules of a page (D206). A node of the previous release sends the rules only. */
export interface ButtonChoice {
  rules: PageRule[];
  off?: string[];
  automation?: boolean;
  held?: boolean;
}

export type RunState = 'queued' | 'running' | 'done' | 'partly' | 'skipped' | 'failed';

interface StartedRun {
  run_id: string;
  state: RunState;
}

const isUnderWay = (state: RunState) => state === 'queued' || state === 'running';

/** The rules this person can start on a page; without a page it asks nothing. */
export function usePageRules(pageId: string | null) {
  return useQuery({
    queryKey: ['page-rules', pageId],
    queryFn: () => api.get<{ rules: PageRule[] }>(`/pages/${pageId}/rules`),
    enabled: pageId !== null,
  });
}

/** The same for a writer, with why a rule cannot be started; without a page it asks nothing. */
export function useButtonChoice(pageId: string | null) {
  return useQuery({
    queryKey: ['page-rules', pageId, 'editor'],
    queryFn: () => api.get<ButtonChoice>(`/pages/${pageId}/rules?for=editor`),
    enabled: pageId !== null,
  });
}

/** Sends one press. The id makes a request that is sent twice start one run. */
async function start(ruleId: string, pageId: string): Promise<StartedRun | undefined> {
  const send = (body: unknown) => api.post<StartedRun | undefined>(`/rules/${ruleId}/run`, body);
  const press = { page_id: pageId, press: randomId() };
  try {
    return await send(press);
  } catch (error) {
    // The answer got lost, and the run may be there: the same press asks for it.
    if (!(error instanceof ApiError)) return send(press);
    // A node of the previous release refuses the field it does not know.
    if (error.status === BAD_REQUEST) return send({ page_id: pageId });
    throw error;
  }
}

/** What a person is told of a run: its state, or that they can no longer see it. */
type Told = RunState | 'hidden';

/** Asks what became of a run until it ended, or for as long as someone would wait. */
async function outcomeOf(ruleId: string, run: StartedRun): Promise<Told> {
  let state = run.state;
  for (let asked = 0; isUnderWay(state) && asked < MAX_QUESTIONS; asked++) {
    await new Promise((resolve) => setTimeout(resolve, ASK_AGAIN_MS));
    try {
      state = (await api.poll<StartedRun>(`/rules/${ruleId}/runs/${run.run_id}/outcome`)).state;
    } catch (error) {
      // The rule or someone else hid the page, the rule is gone, or an older node has no such
      // question. Whether the run ended is not known then.
      if (error instanceof ApiError && error.status === NOT_FOUND) return 'hidden';
      // The run started, so an answer that does not come is no failure of the rule: it stays "running".
      return state;
    }
  }
  return state;
}

/** Runs a rule once per press and says what became of it. */
export function useRunRule(pageId: string) {
  const { t } = useTranslation();
  const toast = useToast();
  const client = useQueryClient();
  const busy = useRef(false);
  const [running, setRunning] = useState(false);

  const press = async (rule: PageRule) => {
    const run = await start(rule.id, pageId);
    // A node of the previous release takes the press and says nothing of its run.
    if (!run || isUnderWay(run.state)) toast({ message: t('rules2.started') });
    if (!run) return;
    const told = await outcomeOf(rule.id, run);
    toast({ message: t(`rules2.outcome_${told === 'queued' ? 'running' : told}`, { name: rule.name }) });
    await Promise.all(CHANGED_BY_A_RUN.map((part) => client.invalidateQueries({ queryKey: [part, pageId] })));
  };

  const run = async (rule: PageRule) => {
    // A state would be a render late for the second click of a double click.
    if (busy.current) return;
    busy.current = true;
    setRunning(true);
    try {
      await press(rule);
    } catch (error) {
      const isGone = error instanceof ApiError && error.status === NOT_FOUND;
      toast({ message: isGone || !(error instanceof Error) ? t('rules2.couldNotStart') : error.message });
    } finally {
      busy.current = false;
      setRunning(false);
      // A rule that was switched off has no button any more; one that is only refused keeps it.
      void client.invalidateQueries({ queryKey: ['page-rules', pageId] });
    }
  };
  return { run, running };
}
