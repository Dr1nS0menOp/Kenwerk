// SPDX-License-Identifier: Apache-2.0

// Who wrote in each shared document since its last store. The one who wrote last stands last: a
// live document is published with that person's rights.

/** Notes that a person wrote in a document. */
export function noteAuthor(authors, name, id) {
  const written = authors.get(name) ?? new Set();
  written.delete(id);
  authors.set(name, written.add(id));
}

/**
 * Runs a store that names the writers. They are taken out before it starts, so whoever types
 * meanwhile is named by the next one. When put does not answer true they are kept for it too.
 */
export async function storeNaming(authors, name, put) {
  const taken = [...(authors.get(name) ?? [])];
  authors.delete(name);
  let stored = false;
  try {
    stored = await put(taken);
  } finally {
    if (!stored) {
      const later = [...(authors.get(name) ?? [])];
      authors.delete(name);
      for (const id of [...taken, ...later]) noteAuthor(authors, name, id);
    }
  }
}
