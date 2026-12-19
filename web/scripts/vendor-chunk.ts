// SPDX-License-Identifier: Apache-2.0
// The one stable chunk of third-party code (spec 124, BW1). React, ProseMirror, TipTap and Yjs
// are most of the bytes of the app and change only when a dependency does, so they get a chunk
// whose name (a hash of its content) does not move when a release changes one screen. A browser
// then keeps it across releases.
//
// The rule is by folder, not by a list of names: everything below node_modules goes in, so a new
// dependency joins the chunk without anyone remembering to add it. Packages that a lazy chunk
// uses beyond what the app starts with stay out, or the whole of them would load at the start.
// Add a package to KEPT_OUT when a part of it must stay lazy; never to shrink the chunk.

/** The packages that stay with the code that loads them: highlight.js loads all its languages lazily. */
export const KEPT_OUT = ['highlight.js', 'lowlight'] as const;

/** Matches the path of a file of a package that belongs in the vendor chunk. */
export const VENDOR_TEST = new RegExp(
  `[\\\\/]node_modules[\\\\/](?!(?:${KEPT_OUT.map((name) => name.replace('.', '\\.')).join('|')})[\\\\/])`,
);

/** Rolldown's `output.codeSplitting` option: one group, named vendor. */
export const VENDOR_SPLITTING = {
  groups: [{ name: 'vendor', test: VENDOR_TEST }],
};
