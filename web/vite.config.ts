// SPDX-License-Identifier: Apache-2.0
import { rmSync } from 'node:fs';
import { resolve } from 'node:path';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import type { Plugin } from 'vite';
import { defineConfig } from 'vitest/config';
import { compressAssets } from './scripts/compress-assets.ts';
import { VENDOR_SPLITTING } from './scripts/vendor-chunk.ts';

const outDir = '../internal/webui/dist';

/**
 * Removes only what a build produces. Emptying the whole folder would delete the placeholder
 * that lets the Go code compile from a clean checkout. It follows the output folder in force,
 * so a test may build into a folder of its own.
 */
function cleanBuildOutput(): Plugin {
  let assets = '';
  return {
    name: 'clean-build-output',
    apply: 'build',
    configResolved(config) {
      assets = resolve(config.root, config.build.outDir, 'assets');
    },
    buildStart() {
      rmSync(assets, { recursive: true, force: true });
    },
  };
}

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    cleanBuildOutput(),
    // The .br and .gz copies beside every file of assets/, for internal/webui (spec 124, BW1).
    compressAssets(),
  ],
  build: {
    // The first versions of each browser with light-dark(), which the tokens use as written.
    // Older targets make the minifier rewrite it into variables switched by a media query,
    // beside the light-dark() the admin colours set at run time (spec 123, D8). This is also
    // the floor of supported browsers in the non-functional requirements of blueprint 03.
    cssTarget: ['chrome123', 'edge123', 'firefox120', 'safari17.5'],
    outDir,
    emptyOutDir: false,
    // The polyfill is an inline script, which our Content Security Policy forbids.
    modulePreload: { polyfill: false },
    chunkSizeWarningLimit: 1500,
    rolldownOptions: {
      // One stable chunk of third-party code, so a release that changes a screen leaves it as it
      // was (scripts/vendor-chunk.ts). New groups, such as a UI library, go in the same list.
      output: { codeSplitting: VENDOR_SPLITTING },
    },
  },
  // A test holds the editing service in collab/ to the editor's binding. Both must use one copy of
  // Yjs, or neither knows the other's items. The application itself has no second copy.
  resolve: { dedupe: ['yjs'] },
  server: {
    proxy: { '/api': 'http://localhost:8080' },
  },
  test: {
    include: ['src/**/*.test.ts', 'src/**/*.test.tsx', 'scripts/**/*.test.mjs', 'scripts/**/*.test.ts'],
  },
});
