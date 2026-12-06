// SPDX-License-Identifier: Apache-2.0
// The answer of GET /admin/cryptography (spec 112, D20) and the pure rules the page shows it by.

export type SwitchWait = 'older_nodes' | 'backup_service' | 'next_checkpoint';

export interface SigningKey {
  from_seq: number;
  public_key_start: string;
  installation: boolean;
  endorsed: boolean;
  algorithm: string;
  id: string;
  made_at: string | null;
  read_only: boolean;
}

export type DestinationKind = 'smtp' | 'https' | 'postgres';

export interface Destination {
  kind: DestinationKind;
  host: string;
  version: string;
  key_exchange: string;
  cipher_suite: string;
  observed_at: string;
}

export interface CryptographyPage {
  signing: {
    algorithm: string;
    standard: string;
    category: number;
    public_key_bytes: number;
    signature_bytes: number;
    switched: boolean;
    from_seq: number | null;
    waiting_for?: SwitchWait;
    keys: SigningKey[];
  };
  files: {
    layers: string[];
    key_commitment: string;
    writing_cascade: boolean;
    move: { seen: number; total: number; moved: number; all_at: string | null };
  };
  secrets: {
    layers: string[];
    writing_cascade: boolean;
    move: { moved: number; left: number; checked_at: string | null };
    file_key_wrap: string;
    key_id: string;
    keys_loaded: number;
  };
  passwords: {
    algorithm: string;
    memory_kib: number;
    time: number;
    threads: number;
    salt_bytes: number;
    key_bytes: number;
  };
  symmetric: { use: string; algorithm: string; bits: number }[];
  outgoing: Destination[];
  incoming: { terminated_by: string; public_https: boolean; trusted_proxies: number };
}

/** The names of the algorithms as their standards write them. */
const ALGORITHM_NAMES: Record<string, string> = {
  'slh-dsa-shake-256s': 'SLH-DSA-SHAKE-256s',
  ed25519: 'Ed25519',
  'aes-256-gcm': 'AES-256-GCM',
  'xchacha20-poly1305': 'XChaCha20-Poly1305',
  'aes-256-gcm+xchacha20-poly1305': 'AES-256-GCM + XChaCha20-Poly1305',
  'hkdf-sha-256': 'HKDF-SHA-256',
  'hmac-sha-256': 'HMAC-SHA-256',
  'sha-256': 'SHA-256',
  argon2id: 'Argon2id',
};

/** The name of an algorithm as its standard writes it; an unknown one as the server sent it. */
export function algorithmName(id: string): string {
  return ALGORITHM_NAMES[id] ?? id;
}

/** The key exchanges of TLS that are a hybrid with ML-KEM. */
const POST_QUANTUM_EXCHANGES = new Set(['X25519MLKEM768', 'SecP256r1MLKEM768', 'SecP384r1MLKEM1024']);

/** Whether a connection's key exchange holds against a quantum computer. */
export function isPostQuantum(d: Destination): boolean {
  return POST_QUANTUM_EXCHANGES.has(d.key_exchange);
}

/** The mail servers that negotiated less than TLS 1.3, which the page warns about (D18). */
export function oldMailServers(outgoing: Destination[]): Destination[] {
  return outgoing.filter((d) => d.kind === 'smtp' && d.version !== 'TLS 1.3');
}

/** How a signing key stands: only verifying history, signing now, or not endorsed. */
export type KeyState = 'read_only' | 'in_use' | 'not_endorsed';

export function keyState(k: SigningKey): KeyState {
  if (!k.endorsed) return 'not_endorsed';
  return k.read_only ? 'read_only' : 'in_use';
}

/** Where the move of older files into both layers stands (D15). */
export type MoveStage = 'waiting' | 'moving' | 'done';

export function moveStage(files: CryptographyPage['files']): MoveStage {
  if (files.move.all_at) return 'done';
  return files.writing_cascade ? 'moving' : 'waiting';
}

/** Where the move of older secrets into both layers stands (D16). It never ends for good, so after
 * a first whole pass it shows when the last one was. */
export type SecretsStage = 'waiting' | 'moving' | 'checked';

export function secretsStage(secrets: CryptographyPage['secrets']): SecretsStage {
  if (!secrets.writing_cascade) return 'waiting';
  return secrets.move.checked_at ? 'checked' : 'moving';
}

/** The layers of a sealed value by name, the inner one first. */
export function layerNames(layers: string[]): string {
  return layers.map(algorithmName).join(' + ');
}
