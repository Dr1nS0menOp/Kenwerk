// SPDX-License-Identifier: Apache-2.0
// The commands of the platform the worker runs on (spec 120, D14). Compose, and a platform not
// known, keep the commands of before: only Compose ran a worker before spec 120.
import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import type { WorkerPlatform, WorkersArea } from './admin-worker';

/** The Worker section and the backup page read the workers as often as each other. */
const WORKERS_POLL_MS = 15_000;

/** What an operator types on one platform, and the suffix of the sentences that name it. */
export interface PlatformWays {
  /** Shows the worker's log, where its codes are. */
  logs: string;
  /** Restores the safety backup after a restore that stopped halfway; null where none runs. */
  wayBack: string | null;
  /** Asks for a restore without the console; null where no restore runs. */
  restoreRequest: ((backup: string, installation: string) => string) | null;
  /** Added to a key of `running` for this platform's words: empty for Compose's. */
  words: '' | '_systemd' | '_kubernetes';
}

/** Runs a command of kenwerk as root with the worker's file, as the worker's unit has it. */
const AS_WORKER = 'sudo systemd-run --wait --pipe -p EnvironmentFile=/etc/kenwerk/worker.env kenwerk';

const COMPOSE: PlatformWays = {
  logs: 'docker compose logs backup',
  wayBack: 'docker compose run --rm backup way-back',
  restoreRequest: (backup, installation) =>
    `docker compose exec backup kenwerk backup restore-request --name ${backup} --confirm '${installation}'`,
  words: '',
};

const SYSTEMD: PlatformWays = {
  logs: 'journalctl -u kenwerk-worker',
  wayBack: `${AS_WORKER} backup restore-way-back`,
  restoreRequest: (backup, installation) =>
    `${AS_WORKER} backup restore-request --name ${backup} --confirm '${installation}'`,
  words: '_systemd',
};

const KUBERNETES: PlatformWays = {
  logs: 'kubectl logs deploy/<release> -c backup   # mode split: kubectl logs deploy/<release>-backup',
  wayBack: null,
  restoreRequest: null,
  words: '_kubernetes',
};

/** The commands of platform. */
export function platformWays(platform: WorkerPlatform): PlatformWays {
  switch (platform) {
    case 'systemd':
      return SYSTEMD;
    case 'kubernetes':
      return KUBERNETES;
    default:
      return COMPOSE;
  }
}

/** Whether a restore can be carried out: some live worker can, or none of this release has
 * reported yet, as before spec 120. */
export function restoreWorks(area: WorkersArea | undefined): boolean {
  const live = area?.workers.filter((w) => w.live) ?? [];
  return live.length === 0 || live.some((w) => w.capabilities.includes('restore'));
}

/** The workers that reported, read as the Worker section reads them. */
export function useWorkers(): WorkersArea | undefined {
  return useQuery({
    queryKey: ['workers'],
    queryFn: () => api.poll<WorkersArea>('/admin/workers'),
    refetchInterval: WORKERS_POLL_MS,
  }).data;
}
