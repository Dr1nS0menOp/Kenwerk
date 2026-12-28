// SPDX-License-Identifier: Apache-2.0

const UUID_BYTES = 16;
const VERSION_BYTE = 6;
const VARIANT_BYTE = 8;

/** Marks random bytes as a UUID of version 4 (RFC 9562, section 5.4). */
function markedAsVersion4(byte: number, index: number): number {
  if (index === VERSION_BYTE) return (byte & 0x0f) | 0x40;
  if (index === VARIANT_BYTE) return (byte & 0x3f) | 0x80;
  return byte;
}

/**
 * A random id. Browsers offer crypto.randomUUID only on https and on localhost, and an installation
 * can be tried on plain http, so this asks for random bytes, which every page may have.
 */
export function randomId(): string {
  const bytes = Array.from(crypto.getRandomValues(new Uint8Array(UUID_BYTES)), markedAsVersion4);
  const hex = bytes.map((byte) => byte.toString(16).padStart(2, '0')).join('');
  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join('-');
}
