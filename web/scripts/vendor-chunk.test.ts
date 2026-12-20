// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { VENDOR_TEST } from './vendor-chunk';

describe('the vendor chunk', () => {
  it.each([
    '/work/web/node_modules/react-dom/cjs/react-dom-client.production.js',
    '/work/web/node_modules/@tiptap/core/dist/index.js',
    '/work/web/node_modules/prosemirror-view/dist/index.js',
    '/work/web/node_modules/yjs/dist/yjs.mjs',
    'C:\\work\\web\\node_modules\\lib0\\encoding.js',
  ])('takes %s', (id) => {
    expect(VENDOR_TEST.test(id)).toBe(true);
  });

  it.each([
    '/work/web/src/views/home.tsx',
    '/work/web/node_modules/highlight.js/lib/languages/go.js',
    '/work/web/node_modules/lowlight/index.js',
    'C:\\work\\web\\node_modules\\highlight.js\\lib\\core.js',
  ])('leaves %s with the code that loads it', (id) => {
    expect(VENDOR_TEST.test(id)).toBe(false);
  });

  it('does not mistake a package that merely starts like a kept one', () => {
    expect(VENDOR_TEST.test('/work/web/node_modules/highlight.js-extras/index.js')).toBe(true);
    expect(VENDOR_TEST.test('/work/web/node_modules/lowlight-plus/index.js')).toBe(true);
  });
});
