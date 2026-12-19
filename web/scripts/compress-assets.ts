// SPDX-License-Identifier: Apache-2.0
// Writes a Brotli and a gzip copy beside every built file of assets/ (spec 124, BW1), so the Go
// server can send the smaller copy a browser accepts without compressing anything at run time.
// Node's own zlib does both: no dependency.
import { brotliCompressSync, constants, gzipSync } from 'node:zlib';
import { readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Plugin } from 'vite';

/** The suffix of each copy; internal/webui/webui.go looks for the same two. */
export const COMPRESSED_SUFFIXES = ['.br', '.gz'] as const;

/** The folder of the build that holds the hashed files, and only it gets copies. */
export const ASSET_FOLDER = 'assets';

/** The smallest Brotli and gzip form of a file's bytes, level 11 and 9: slow, once per build. */
function compressors(bytes: Buffer): Record<(typeof COMPRESSED_SUFFIXES)[number], () => Buffer> {
  return {
    '.br': () =>
      brotliCompressSync(bytes, {
        params: {
          [constants.BROTLI_PARAM_QUALITY]: constants.BROTLI_MAX_QUALITY,
          [constants.BROTLI_PARAM_SIZE_HINT]: bytes.length,
        },
      }),
    '.gz': () => gzipSync(bytes, { level: constants.Z_BEST_COMPRESSION }),
  };
}

/**
 * Writes `<file>.br` and `<file>.gz` for one file. A copy is written only when it is smaller than
 * the file, so a picture that does not shrink gets none and the server falls back to the file
 * itself. Returns the suffixes written.
 */
export function compressFile(file: string): string[] {
  const bytes = readFileSync(file);
  const written: string[] = [];
  const make = compressors(bytes);
  for (const suffix of COMPRESSED_SUFFIXES) {
    const packed = make[suffix]();
    if (packed.length >= bytes.length) continue;
    writeFileSync(file + suffix, packed);
    written.push(suffix);
  }
  return written;
}

/** Writes the copies for every file in a folder; the copies already there are left alone. */
export function compressFolder(folder: string): void {
  for (const name of readdirSync(folder)) {
    const path = join(folder, name);
    if (!statSync(path).isFile()) continue;
    if (COMPRESSED_SUFFIXES.some((suffix) => name.endsWith(suffix))) continue;
    compressFile(path);
  }
}

/** The Vite plugin: after the files are written, compress the folder of hashed assets. */
export function compressAssets(): Plugin {
  return {
    name: 'compress-assets',
    apply: 'build',
    writeBundle(options) {
      if (options.dir) compressFolder(join(options.dir, ASSET_FOLDER));
    },
  };
}
