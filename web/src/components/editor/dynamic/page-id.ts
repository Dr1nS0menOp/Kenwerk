// SPDX-License-Identifier: Apache-2.0
import { readPagePath } from '../../../addresses';
import { useLocation } from '../../../router';
import { useCurrentSpace } from '../../current-space';

/** The page a block sits on: from either form of its address, or the home page at its space's address (spec 094). */
export function usePageId(): string | undefined {
  const { pathname } = useLocation();
  const home = useCurrentSpace().page?.id;
  const shown = readPagePath(pathname);
  if (!shown) return home;
  return shown.screen === null || shown.screen === 'edit' || shown.screen === 'history'
    ? shown.id
    : undefined;
}
