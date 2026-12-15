// SPDX-License-Identifier: Apache-2.0
// The dry run of a rule that goes through every page of a scope (spec 121, PLT-172): it runs in the
// background as a job, because it goes through up to 10,000 pages, and its result is the answer of a
// test. The screen starts it and asks for the job until it ends.
import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { api } from '../api';
import type { Definition, DryRun } from './rule-definition';

const JOB_POLL_MS = 1000;

interface ScopeJob {
  status: string;
  result: (DryRun & { scope?: { looked_at: number; stopped?: string } }) | { error?: string } | null;
}

/** Whether a rule goes through every page of a scope: such a rule is tried on its scope, not on a page. */
export function sweeps(definition: Definition): boolean {
  return definition.actions.some((a) => a.type === 'for_each' && a.set?.kind === 'scope');
}

/** A dry run over the scope that has ended, or the words of why it failed. */
export type ScopeTried =
  { kind: 'tried'; result: DryRun; lookedAt: number } | { kind: 'failed'; message: string };

/** Starts the dry run of a rule over its scope, and follows its job until it ends. */
export function useScopeTest(ruleId: string): {
  start: () => void;
  running: boolean;
  tried: ScopeTried | null;
  error: unknown;
} {
  const [job, setJob] = useState<string | null>(null);
  const begin = useMutation({
    mutationFn: () => api.post<{ job_id: string }>(`/rules/${ruleId}/test`, { scope: true }),
    onSuccess: (started) => setJob(started.job_id),
  });
  const status = useQuery({
    queryKey: ['scope-test', job],
    queryFn: () => api.get<ScopeJob>(`/jobs/${job ?? ''}`),
    enabled: job !== null,
    refetchInterval: (q) => (['done', 'failed'].includes(q.state.data?.status ?? '') ? false : JOB_POLL_MS),
  });
  const data = status.data;
  let tried: ScopeTried | null = null;
  if (data?.status === 'done' && data.result && 'outcome' in data.result) {
    tried = { kind: 'tried', result: data.result, lookedAt: data.result.scope?.looked_at ?? 0 };
  } else if (data?.status === 'failed') {
    const result = data.result;
    tried = { kind: 'failed', message: result && 'error' in result ? (result.error ?? '') : '' };
  }
  const ended = tried !== null;
  return {
    start: () => {
      setJob(null);
      begin.mutate();
    },
    running: begin.isPending || (job !== null && !ended),
    tried,
    error: begin.error ?? status.error,
  };
}
