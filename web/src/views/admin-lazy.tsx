// SPDX-License-Identifier: Apache-2.0
// The administration is fetched when someone opens it: most people never do, and its screens are
// a large part of the app (spec 124, BW1). Nothing outside the administration may import
// ./admin or an admin-*.tsx file directly, or the build puts it back in the first chunk; go
// through the two names below, or move what is shared out of the administration (NameDialog).
import { lazyScreen } from '../components/lazy-screen';

/** One administration screen, by its section address. */
export const AdminView = lazyScreen(
  () => import('./admin'),
  (admin) => admin.AdminView,
);

/** The Settings frame of the administration, for a screen that belongs to one of its sections. */
export const AdminFrame = lazyScreen(
  () => import('./admin'),
  (admin) => admin.AdminFrame,
);
