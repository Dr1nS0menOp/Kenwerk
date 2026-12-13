// SPDX-License-Identifier: Apache-2.0
import { ApiError } from './api';

const PAYLOAD_TOO_LARGE = 413;

/** How an upload failed, as far as the words shown to a person differ. */
export type UploadFailureKind = 'too-large' | 'lost' | 'other';

/**
 * Tells a refusal for size that Kenwerk did not word itself from the rest. Something in front of the
 * server (a reverse proxy with its own limit) answers 413 with a body that is not Kenwerk's JSON, so
 * `errorOf` keeps the code "error" and the proxy's words, which over HTTP/2 are none at all. A person
 * then saw an empty notice. A refusal Kenwerk worded has its own code and message, and is shown as it is.
 */
export function uploadFailureKind(error: unknown): UploadFailureKind {
  if (error instanceof ApiError && error.status === PAYLOAD_TOO_LARGE && error.code === 'error')
    return 'too-large';
  // A lost connection reaches the browser as a TypeError, whose words are the browser's own.
  if (error instanceof TypeError) return 'lost';
  return 'other';
}
