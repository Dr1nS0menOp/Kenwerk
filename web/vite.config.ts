// SPDX-License-Identifier: Apache-2.0
import { rmSync } from 'node:fs';
import tailwindcss from '@tailwindcss/vite';
import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

const outDir = '../internal/webui/dist';

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    {
      // Removes only what a build produces. Emptying the whole folder would delete
      // the placeholder that lets the Go code compile from a clean checkout.
      name: 'clean-build-output',
      apply: 'build',
      buildStart() {
        rmSync(`${outDir}/assets`, { recursive: true, force: true });
      },
    },
  ],
  build: {
    // Spike of UI0: the browsers that have light-dark(), so the minifier leaves it as written.
    cssTarget: ['chrome123', 'edge123', 'firefox120', 'safari17.5'],
    outDir,
    emptyOutDir: false,
    // The polyfill is an inline script, which our Content Security Policy forbids.
    modulePreload: { polyfill: false },
    chunkSizeWarningLimit: 1500,
  },
  server: {
    proxy: { '/api': 'http://localhost:8080' },
  },
  test: {
    include: ['src/**/*.test.ts', 'src/**/*.test.tsx', 'scripts/**/*.test.mjs'],
  },
});
