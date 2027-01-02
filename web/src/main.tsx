// SPDX-License-Identifier: Apache-2.0
import { CSPProvider } from '@base-ui/react/csp-provider';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClientProvider } from '@tanstack/react-query';
import { ApiError } from './api';
import { App } from './app';
import { askWhenShown, createPersonClient } from './person-cache';
import { dropOldDrafts, dropOldSharedCopies, dropUnkeyedData } from './personal';
import { applyStoredTheme } from './preferences';
import { drawBeforeNextInput } from './press-once';
import './i18n';
import './design/app.css';

const client = createPersonClient({
  queries: {
    staleTime: 5_000,
    refetchOnWindowFocus: false,
    retry: (count, error) => !(error instanceof ApiError && error.status < 500) && count < 2,
  },
});

drawBeforeNextInput();
askWhenShown(client);
applyStoredTheme();
dropUnkeyedData();
dropOldDrafts();
// Older versions kept a copy of each shared document in the browser; none is kept any more.
void dropOldSharedCopies();

const root = document.getElementById('root');
if (root) {
  createRoot(root).render(
    <StrictMode>
      {/* Base UI writes no <style> element, which the Content Security Policy refuses (spec 123). */}
      <CSPProvider disableStyleElements>
        <QueryClientProvider client={client}>
          <App />
        </QueryClientProvider>
      </CSPProvider>
    </StrictMode>,
  );
}
