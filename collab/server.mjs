// SPDX-License-Identifier: Apache-2.0
// Starts the service for editing together with the settings of its environment.
import { createService } from './service.mjs';

const API_URL = (process.env.KENWERK_API_URL ?? 'http://localhost:8080').replace(/\/$/, '');
const TOKEN = process.env.KENWERK_COLLAB_TOKEN ?? '';
const PORT = Number(process.env.KENWERK_COLLAB_PORT ?? 1234);

if (!TOKEN) {
  console.error('KENWERK_COLLAB_TOKEN is not set');
  process.exit(1);
}

await createService({ apiURL: API_URL, token: TOKEN, port: PORT }).listen();
console.log(`collab listening on ${PORT}`);
