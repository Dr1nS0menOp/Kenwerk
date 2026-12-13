// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { ApiError } from './api';
import { uploadFailureKind } from './upload-failure';

describe('uploadFailureKind', () => {
  it('knows a refusal for size that came from something in front of the server', () => {
    // A reverse proxy answers 413 in its own words, or in none over HTTP/2: errorOf keeps the code "error".
    expect(uploadFailureKind(new ApiError(413, 'error', ''))).toBe('too-large');
    expect(uploadFailureKind(new ApiError(413, 'error', 'Request Entity Too Large'))).toBe('too-large');
  });

  it('leaves a refusal that Kenwerk worded itself to its own words', () => {
    expect(
      uploadFailureKind(new ApiError(413, 'too_large', 'The upload is larger than the limit of 1 MiB.')),
    ).toBe('other');
  });

  it('knows an upload the connection lost', () => {
    expect(uploadFailureKind(new TypeError('The upload did not reach the server.'))).toBe('lost');
  });

  it('treats anything else as another failure', () => {
    expect(uploadFailureKind(new ApiError(500, 'error', ''))).toBe('other');
    expect(uploadFailureKind(undefined)).toBe('other');
    expect(uploadFailureKind(new Error('x'))).toBe('other');
  });
});
