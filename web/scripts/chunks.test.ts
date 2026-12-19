// SPDX-License-Identifier: Apache-2.0
// Builds the app for real, twice, and checks what the build is meant to give (spec 124, BW1): a
// vendor chunk whose name survives a change to one screen, the administration outside the first
// chunk, and a compressed copy beside every file of assets/.
import { existsSync, mkdtempSync, readdirSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { build, loadConfigFromFile, type Plugin } from 'vite';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';

interface Built {
  folder: string;
  chunks: { fileName: string; isEntry: boolean; isDynamicEntry: boolean; moduleIds: string[] }[];
}

const outputs: string[] = [];

/** Builds into a folder of its own; `probe` adds a line to one screen, as a release that changes it would. */
async function buildApp(options: { compress: boolean; probe: boolean }): Promise<Built> {
  const loaded = await loadConfigFromFile({ command: 'build', mode: 'production' }, 'vite.config.ts');
  if (!loaded) throw new Error('vite.config.ts not found');
  const folder = mkdtempSync(join(tmpdir(), 'kenwerk-build-'));
  outputs.push(folder);
  const probe: Plugin = {
    name: 'probe-one-screen',
    transform(code, id) {
      if (!options.probe || !id.endsWith('/src/views/home.tsx')) return null;
      return { code: `${code}\nconsole.info('a release that changes one screen');\n`, map: null };
    },
  };
  const plugins = (loaded.config.plugins ?? []).flat().filter((plugin): plugin is Plugin => {
    const name = plugin && typeof plugin === 'object' && 'name' in plugin ? plugin.name : '';
    return options.compress || name !== 'compress-assets';
  });
  const result = await build({
    ...loaded.config,
    configFile: false,
    logLevel: 'silent',
    plugins: [...plugins, probe],
    build: { ...loaded.config.build, outDir: folder, emptyOutDir: true },
  });
  const outputList = (Array.isArray(result) ? result : [result]).flatMap((r) =>
    'output' in r ? r.output : [],
  );
  const chunks = outputList.flatMap((item) =>
    item.type === 'chunk'
      ? [
          {
            fileName: item.fileName,
            isEntry: item.isEntry,
            isDynamicEntry: item.isDynamicEntry,
            moduleIds: item.moduleIds.map((id) => id.replaceAll('\\', '/')),
          },
        ]
      : [],
  );
  return { folder, chunks };
}

const vendorOf = (built: Built) =>
  built.chunks.filter((c) => c.fileName.startsWith('assets/vendor-')).map((c) => c.fileName);

let first: Built;
let afterChange: Built;

beforeAll(async () => {
  first = await buildApp({ compress: true, probe: false });
  afterChange = await buildApp({ compress: false, probe: true });
}, 180_000);

afterAll(() => {
  for (const folder of outputs) rmSync(folder, { recursive: true, force: true });
});

describe('the build of the app', () => {
  it('keeps the name of the vendor chunk when a release changes one screen', () => {
    expect(vendorOf(first)).toHaveLength(1);
    expect(vendorOf(afterChange)).toEqual(vendorOf(first));
    const entry = (built: Built) => built.chunks.find((c) => c.isEntry)?.fileName;
    expect(entry(afterChange)).not.toEqual(entry(first));
  });

  it('puts React, ProseMirror, TipTap and Yjs in the vendor chunk, and no code of the app', () => {
    const vendor = first.chunks.find((c) => c.fileName.startsWith('assets/vendor-'));
    const modules = vendor?.moduleIds ?? [];
    for (const name of ['react-dom', 'prosemirror-view', '@tiptap/core', 'yjs']) {
      expect(modules.some((id) => id.includes(`/node_modules/${name}/`))).toBe(true);
    }
    expect(modules.filter((id) => !id.includes('/node_modules/'))).toEqual([]);
  });

  it('leaves the administration out of the first chunk and in a chunk of its own', () => {
    const administration = /\/src\/views\/admin(-[a-z-]+)?\.tsx$/;
    const lazy = (id: string) => id.endsWith('/admin-lazy.tsx');
    const entry = first.chunks.find((c) => c.isEntry);
    expect(entry?.moduleIds.filter((id) => administration.test(id) && !lazy(id))).toEqual([]);
    const own = first.chunks.find((c) => c.moduleIds.some((id) => id.endsWith('/src/views/admin.tsx')));
    expect(own?.isDynamicEntry).toBe(true);
    expect(own?.isEntry).toBe(false);
  });

  it('writes a Brotli and a gzip copy beside every script and style of assets/', () => {
    const files = readdirSync(join(first.folder, 'assets')).filter((name) => /\.(js|css)$/.test(name));
    expect(files.length).toBeGreaterThan(3);
    for (const name of files) {
      expect(existsSync(join(first.folder, 'assets', `${name}.br`)), `${name}.br`).toBe(true);
      expect(existsSync(join(first.folder, 'assets', `${name}.gz`)), `${name}.gz`).toBe(true);
    }
  });
});
