// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import en from '../locales/en.json';
import { platformWays, restoreWorks } from './worker-platform';
import type { WorkerRow, WorkersArea } from './admin-worker';

const running = en.running as Record<string, string>;

function worker(platform: WorkerRow['platform'], capabilities: string[]): WorkerRow {
  return {
    id: platform,
    platform,
    version: 'v1',
    max_migration: 1,
    started_at: '',
    seen_at: '',
    live: true,
    log_level: 'info',
    key_present: true,
    capabilities,
    targets: [],
    problem: '',
    events_checked_at: null,
    events_breach: '',
  };
}

describe('the commands of the worker’s platform (spec 120, D14)', () => {
  it('keeps the commands of Compose for Compose and for a platform not known', () => {
    for (const platform of ['compose', 'unknown'] as const) {
      const ways = platformWays(platform);
      expect(ways.logs).toBe('docker compose logs backup');
      expect(ways.wayBack).toBe('docker compose run --rm backup way-back');
      expect(ways.restoreRequest?.('kenwerk-20261206T100000Z', 'Kenwerk')).toBe(
        "docker compose exec backup kenwerk backup restore-request --name kenwerk-20261206T100000Z --confirm 'Kenwerk'",
      );
      expect(ways.words).toBe('');
    }
  });

  it('names the journal and the worker’s file under systemd, and never Compose', () => {
    const ways = platformWays('systemd');
    expect(ways.logs).toBe('journalctl -u kenwerk-worker');
    for (const command of [ways.logs, ways.wayBack, ways.restoreRequest?.('kenwerk-x', 'Kenwerk')]) {
      expect(command).not.toContain('docker');
    }
    expect(ways.wayBack).toContain('EnvironmentFile=/etc/kenwerk/worker.env');
    expect(ways.restoreRequest?.('kenwerk-x', 'Kenwerk')).toContain('--confirm');
  });

  it('offers no restore command on Kubernetes, whose master key lives in a Secret', () => {
    const ways = platformWays('kubernetes');
    expect(ways.logs).toContain('kubectl logs');
    expect(ways.wayBack).toBeNull();
    expect(ways.restoreRequest).toBeNull();
  });

  it('has the sentences of every platform', () => {
    for (const platform of ['systemd', 'kubernetes'] as const) {
      const { words } = platformWays(platform);
      for (const key of ['restoreCodeShown', 'keyMissing', 'restoreBroke', 'restoreByCommand']) {
        expect(running[`${key}${words}`], `${key}${words}`).toBeTruthy();
        expect(running[`${key}${words}`]).not.toContain('compose');
      }
    }
  });
});

describe('whether the console may offer a restore (spec 120, D11)', () => {
  const area = (workers: WorkerRow[]): WorkersArea => ({
    workers,
    earlier: null,
    live: workers.length,
    platform: workers[0]?.platform ?? 'unknown',
  });
  it('offers it while no worker of this release has reported, as before', () => {
    expect(restoreWorks(area([]))).toBe(true);
    expect(restoreWorks(undefined)).toBe(true);
  });
  it('offers it when a live worker can restore', () => {
    expect(restoreWorks(area([worker('systemd', ['backup', 'restore'])]))).toBe(true);
  });
  it('offers none when every live worker cannot', () => {
    expect(restoreWorks(area([worker('kubernetes', ['backup', 'checkpoint'])]))).toBe(false);
  });
});
