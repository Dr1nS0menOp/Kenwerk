// SPDX-License-Identifier: Apache-2.0

/**
 * A part of the app that could not be fetched. After a release the files of the old build are
 * gone, so a tab that was left open asks for a name the server no longer has (spec 124, BW1).
 */
export class ChunkLoadError extends Error {
  constructor(cause: unknown) {
    super('A part of the app could not be loaded', { cause });
    this.name = 'ChunkLoadError';
  }
}

/**
 * Runs a dynamic import and turns its failure into a ChunkLoadError, so the screen can tell a
 * missing file, which a reload fixes, from a mistake in the code, which it must not hide.
 */
export async function loadChunk<T>(load: () => Promise<T>): Promise<T> {
  try {
    return await load();
  } catch (error) {
    throw new ChunkLoadError(error);
  }
}
