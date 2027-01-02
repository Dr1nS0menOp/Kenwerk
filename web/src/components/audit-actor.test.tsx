// SPDX-License-Identifier: Apache-2.0
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { describe, expect, it } from 'vitest';
import { renderToStaticMarkup } from 'react-dom/server';
import '../i18n';
import { AuditActor } from './audit-actor';

describe('who did an event of an audit log', () => {
  // Without a client to ask with, a lookup of a person cannot even be drawn.
  it('shows a part of the system as it is named, and looks nobody up', () => {
    for (const type of ['system', 'anonymous']) {
      expect(renderToStaticMarkup(<AuditActor type={type} id="worker" name="worker" />)).toBe('worker');
    }
    expect(renderToStaticMarkup(<AuditActor type="system" name="system" />)).toBe('system');
  });

  it('looks a person up', () => {
    const client = new QueryClient();
    const markup = renderToStaticMarkup(
      <QueryClientProvider client={client}>
        <AuditActor type="user" id="0190a000-0000-7000-8000-000000000001" name="0190a000" />
      </QueryClientProvider>,
    );
    expect(markup).toContain('0190a000');
    const asked = client
      .getQueryCache()
      .getAll()
      .map((query) => JSON.stringify(query.queryKey));
    expect(asked.filter((key) => key.includes('0190a000-0000-7000-8000-000000000001'))).toHaveLength(1);
  });
});
