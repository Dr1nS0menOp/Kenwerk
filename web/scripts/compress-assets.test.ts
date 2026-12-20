// SPDX-License-Identifier: Apache-2.0
import { randomBytes } from 'node:crypto';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { brotliDecompressSync, gunzipSync } from 'node:zlib';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { compressFile, compressFolder } from './compress-assets';

let folder = '';

beforeEach(() => {
  folder = mkdtempSync(join(tmpdir(), 'kenwerk-compress-'));
});

afterEach(() => {
  rmSync(folder, { recursive: true, force: true });
});

const script = Buffer.from('export const answer = () => 42;\n'.repeat(200));

describe('compressFile', () => {
  it('writes a Brotli and a gzip copy that give the file back', () => {
    const file = join(folder, 'app-a1.js');
    writeFileSync(file, script);
    expect(compressFile(file)).toEqual(['.br', '.gz']);
    expect(brotliDecompressSync(readFileSync(file + '.br'))).toEqual(script);
    expect(gunzipSync(readFileSync(file + '.gz'))).toEqual(script);
    expect(readFileSync(file + '.br').length).toBeLessThan(script.length);
  });

  it('writes no copy of a file that does not shrink', () => {
    const file = join(folder, 'noise-b2.bin');
    writeFileSync(file, randomBytes(4096));
    expect(compressFile(file)).toEqual([]);
    expect(existsSync(file + '.br')).toBe(false);
    expect(existsSync(file + '.gz')).toBe(false);
  });

  it('writes no copy of an empty file', () => {
    const file = join(folder, 'empty-c3.js');
    writeFileSync(file, '');
    expect(compressFile(file)).toEqual([]);
  });
});

describe('compressFolder', () => {
  it('gives every file a copy, and leaves folders and earlier copies alone', () => {
    writeFileSync(join(folder, 'one-a1.js'), script);
    writeFileSync(join(folder, 'two-b2.css'), Buffer.from('a{color:red}\n'.repeat(200)));
    mkdirSync(join(folder, 'nested'));
    writeFileSync(join(folder, 'nested', 'inner-c3.js'), script);
    compressFolder(folder);
    compressFolder(folder);
    for (const name of ['one-a1.js', 'two-b2.css']) {
      expect(existsSync(join(folder, name + '.br'))).toBe(true);
      expect(existsSync(join(folder, name + '.gz'))).toBe(true);
    }
    expect(existsSync(join(folder, 'one-a1.js.br.br'))).toBe(false);
    // A copy that would still shrink, as a hand-made one may, is not packed again either.
    writeFileSync(join(folder, 'old-d4.js.br'), script);
    compressFolder(folder);
    expect(existsSync(join(folder, 'old-d4.js.br.br'))).toBe(false);
    expect(existsSync(join(folder, 'old-d4.js.br.gz'))).toBe(false);
    expect(existsSync(join(folder, 'one-a1.js.gz.br'))).toBe(false);
    expect(existsSync(join(folder, 'nested', 'inner-c3.js.br'))).toBe(false);
  });
});
