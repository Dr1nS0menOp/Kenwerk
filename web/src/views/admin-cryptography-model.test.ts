// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  algorithmName,
  isPostQuantum,
  keyState,
  layerNames,
  moveStage,
  oldMailServers,
  secretsStage,
  type CryptographyPage,
  type Destination,
  type SigningKey,
} from './admin-cryptography-model';

const seen = (over: Partial<Destination>): Destination => ({
  kind: 'smtp',
  host: 'mail.example.com',
  version: 'TLS 1.3',
  key_exchange: 'X25519MLKEM768',
  cipher_suite: 'TLS_AES_256_GCM_SHA384',
  observed_at: '2026-12-06T10:00:00Z',
  ...over,
});

const key = (over: Partial<SigningKey>): SigningKey => ({
  from_seq: 1,
  public_key_start: 'ab',
  installation: true,
  endorsed: true,
  algorithm: 'slh-dsa-shake-256s',
  id: 'ab',
  made_at: null,
  read_only: false,
  ...over,
});

const files = (over: Partial<CryptographyPage['files']>): CryptographyPage['files'] => ({
  layers: ['aes-256-gcm', 'xchacha20-poly1305'],
  key_commitment: 'hkdf-sha-256',
  writing_cascade: true,
  move: { seen: 0, total: 0, moved: 0, all_at: null },
  ...over,
});

const secrets = (over: Partial<CryptographyPage['secrets']>): CryptographyPage['secrets'] => ({
  layers: ['aes-256-gcm', 'xchacha20-poly1305'],
  writing_cascade: true,
  move: { moved: 0, left: 0, checked_at: null },
  file_key_wrap: 'aes-256-gcm+xchacha20-poly1305',
  key_id: 'ab',
  keys_loaded: 1,
  ...over,
});

describe('the page Cryptography', () => {
  it('warns about a mail server below TLS 1.3, never about a call over https', () => {
    const old = seen({ host: 'old.example.com', version: 'TLS 1.2', key_exchange: 'X25519' });
    const hook = seen({ kind: 'https', host: 'hooks.example.com', version: 'TLS 1.2' });
    expect(oldMailServers([seen({}), old, hook])).toEqual([old]);
  });

  it('calls only a hybrid with ML-KEM post-quantum', () => {
    expect(isPostQuantum(seen({}))).toBe(true);
    expect(isPostQuantum(seen({ key_exchange: 'SecP384r1MLKEM1024' }))).toBe(true);
    expect(isPostQuantum(seen({ key_exchange: 'X25519' }))).toBe(false);
    expect(isPostQuantum(seen({ key_exchange: '' }))).toBe(false);
  });

  it('marks a key without its endorsement first, whatever else holds', () => {
    expect(keyState(key({ endorsed: false, read_only: true }))).toBe('not_endorsed');
    expect(keyState(key({ read_only: true }))).toBe('read_only');
    expect(keyState(key({}))).toBe('in_use');
  });

  it('says the move waits for the switch, runs, or is done', () => {
    expect(moveStage(files({ writing_cascade: false }))).toBe('waiting');
    expect(moveStage(files({}))).toBe('moving');
    expect(moveStage(files({ move: { seen: 2, total: 2, moved: 2, all_at: '2026-12-06T10:00:00Z' } }))).toBe(
      'done',
    );
  });

  it('says the move of secrets waits for the switch, runs until a whole pass, then when it last looked', () => {
    expect(secretsStage(secrets({ writing_cascade: false, layers: ['aes-256-gcm'] }))).toBe('waiting');
    expect(secretsStage(secrets({}))).toBe('moving');
    expect(secretsStage(secrets({ move: { moved: 3, left: 0, checked_at: '2026-12-06T10:00:00Z' } }))).toBe(
      'checked',
    );
  });

  it('names the layers of a secret inner first', () => {
    expect(layerNames(['aes-256-gcm'])).toBe('AES-256-GCM');
    expect(layerNames(['aes-256-gcm', 'xchacha20-poly1305'])).toBe('AES-256-GCM + XChaCha20-Poly1305');
  });

  it('writes the algorithms as their standards do, and an unknown one as sent', () => {
    expect(algorithmName('slh-dsa-shake-256s')).toBe('SLH-DSA-SHAKE-256s');
    expect(algorithmName('something-new')).toBe('something-new');
  });
});
