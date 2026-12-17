// SPDX-License-Identifier: Apache-2.0
// The processes the Configuration page shows a tab for (spec 118, wave CS2b): the nodes and the
// workers, as they reported the settings they started with.
import type { WorkerPlatform } from './admin-worker';

export interface ProcessSetting {
  name: string;
  value: string;
  source: string;
  /** The setting must agree between the nodes and does not. */
  differs: boolean;
}

export interface ProcessConfig {
  id: string;
  kind: 'node' | 'worker';
  role: string;
  version: string;
  /** The node that answered the request. */
  this: boolean;
  seen_at: string;
  /** The process told its settings; one of an earlier release did not. */
  reported: boolean;
  settings: ProcessSetting[];
}

export interface ProcessesArea {
  list: ProcessConfig[];
  must_agree: string[];
  platform: WorkerPlatform;
}

/** The tab of the node that answered stands first and holds the live list. */
export const THIS_NODE = 'this';

/** The processes that get a tab beside the node that answered, nodes first, as the server lists them. */
export function otherProcesses(area: ProcessesArea | null | undefined): ProcessConfig[] {
  return area ? area.list.filter((p) => !p.this) : [];
}

/** The names the answering node holds differently from the other nodes. */
export function differingOnThisNode(area: ProcessesArea | null | undefined): Set<string> {
  const here = area?.list.find((p) => p.this);
  return new Set((here?.settings ?? []).filter((s) => s.differs).map((s) => s.name));
}

/** The words of a tab: the kind, and a number when there are several of that kind. */
export function tabWords(
  process: ProcessConfig,
  others: readonly ProcessConfig[],
): { key: 'node' | 'worker'; number: number | null } {
  const same = others.filter((p) => p.kind === process.kind);
  return { key: process.kind, number: same.length > 1 ? same.indexOf(process) + 1 : null };
}
