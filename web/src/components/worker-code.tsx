// SPDX-License-Identifier: Apache-2.0
import { useState, type FormEvent } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { ErrorNote, Field } from './ui';
import { Notice } from './notice';
import { platformWays, useWorkers } from '../views/worker-platform';

/** What the person reads around the field; the caller says it in the words of what the code confirms. */
export interface WorkerCodeWords {
  /** The sentence that says where the worker wrote the code, above the command that shows its log. */
  shown: string;
  /** The line shown instead of the field once a code was entered and waits to be compared. */
  waits: string;
  label: string;
  button: string;
  /** What a wrong code costs, given the tries that are left. */
  wrong: (triesLeft: number) => string;
}

/**
 * The code the worker wrote to its log, typed in by someone who can read that log (specs 070, 076
 * and 118). Only a system administrator, who could ask for what it confirms, enters it. Both the
 * restore and the tasks of the worker use it (CSL-806), so a code is asked for in one way.
 */
export function WorkerCode({
  path,
  entered,
  wrongCodes,
  tries,
  words,
  invalidate,
}: {
  /** The route that takes the code, which answers 204. */
  path: string;
  /** A code was entered and waits for the worker to compare it. */
  entered: boolean;
  wrongCodes: number;
  tries: number;
  words: WorkerCodeWords;
  /** The query to read again when the code is taken. */
  invalidate: readonly unknown[];
}) {
  const qc = useQueryClient();
  const ways = platformWays(useWorkers()?.platform ?? 'unknown');
  const [code, setCode] = useState('');
  const enter = useMutation({
    mutationFn: () => api.post(path, { code }),
    onSuccess: () => {
      setCode('');
      return qc.invalidateQueries({ queryKey: invalidate });
    },
  });
  if (entered) {
    return <p role="status">{words.waits}</p>;
  }
  const submit = (e: FormEvent) => {
    e.preventDefault();
    enter.mutate();
  };
  return (
    <form onSubmit={submit} className="settings-form">
      {wrongCodes > 0 && <Notice kind="error">{words.wrong(Math.max(tries - wrongCodes, 0))}</Notice>}
      <p>{words.shown}</p>
      <pre>
        <code>{ways.logs}</code>
      </pre>
      <Field label={words.label}>
        <input
          value={code}
          onChange={(e) => setCode(e.target.value)}
          autoComplete="off"
          inputMode="numeric"
        />
      </Field>
      <ErrorNote error={enter.error} />
      <div>
        <button type="submit" disabled={enter.isPending || code.trim() === ''}>
          {words.button}
        </button>
      </div>
    </form>
  );
}
