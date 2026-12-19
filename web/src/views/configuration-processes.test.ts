// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  differingOnThisNode,
  otherProcesses,
  tabWords,
  type ProcessConfig,
  type ProcessesArea,
} from './configuration-processes';

function process(over: Partial<ProcessConfig>): ProcessConfig {
  return {
    id: 'p',
    kind: 'node',
    role: 'api',
    version: 'v1',
    this: false,
    seen_at: '2026-12-15T10:00:00Z',
    reported: true,
    settings: [],
    ...over,
  };
}

const area: ProcessesArea = {
  list: [
    process({
      id: 'a',
      this: true,
      settings: [
        { name: 'PUBLIC_URL', value: 'https://a.example.com', source: 'environment', differs: true },
        { name: 'INSTANCE_NAME', value: 'Kenwerk', source: 'default', differs: false },
      ],
    }),
    process({ id: 'b' }),
    process({ id: 'c', kind: 'worker', role: 'worker' }),
  ],
  must_agree: ['PUBLIC_URL', 'INSTANCE_NAME'],
  platform: 'compose',
};

describe('otherProcesses', () => {
  it('leaves out the node that answered', () => {
    expect(otherProcesses(area).map((p) => p.id)).toEqual(['b', 'c']);
  });

  it('is empty when the server told nothing, as before the page had tabs', () => {
    expect(otherProcesses(null)).toEqual([]);
    expect(otherProcesses(undefined)).toEqual([]);
  });
});

describe('differingOnThisNode', () => {
  it('names the settings that are marked on the node that answered', () => {
    expect([...differingOnThisNode(area)]).toEqual(['PUBLIC_URL']);
  });

  it('names none without processes', () => {
    expect(differingOnThisNode(null).size).toBe(0);
  });
});

describe('tabWords', () => {
  it('numbers a kind only when there is more than one of it', () => {
    const others = otherProcesses(area);
    expect(tabWords(others[0]!, others)).toEqual({ key: 'node', number: null });
    const two = [process({ id: 'x' }), process({ id: 'y' })];
    expect(tabWords(two[1]!, two)).toEqual({ key: 'node', number: 2 });
  });
});
