// SPDX-License-Identifier: Apache-2.0
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { ApiError } from './api';
import { App } from './app';
import { dropOldDrafts, dropOldSharedCopies, dropUnkeyedData } from './personal';
import { applyStoredTheme } from './preferences';
import './i18n';
import './design/tokens.css';
import './design/base.css';
import './design/controls.css';
import './design/layout.css';
import './design/document.css';
import './design/blocks.css';
import './design/organise.css';
import './design/together.css';
import './design/chain.css';
import './design/automation.css';

const client = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 5_000,
      refetchOnWindowFocus: false,
      retry: (count, error) => !(error instanceof ApiError && error.status < 500) && count < 2,
    },
  },
});

applyStoredTheme();
dropUnkeyedData();
dropOldDrafts();
// Older versions kept a copy of each shared document in the browser; none is kept any more.
void dropOldSharedCopies();

const root = document.getElementById('root');
if (root) {
  createRoot(root).render(
    <StrictMode>
      <QueryClientProvider client={client}>
        <App />
      </QueryClientProvider>
    </StrictMode>,
  );
}
