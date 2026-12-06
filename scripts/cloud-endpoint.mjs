import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';

export async function cloudEndpoint() {
  let value = process.env.DORAREAD_CLOUD_URL || process.env.FOLIO_CLOUD_URL;
  if (!value) {
    try {
      const file = path.join(os.homedir(), 'Library/Application Support/DoraRead/cloud.json');
      value = JSON.parse(await fs.readFile(file, 'utf8')).url;
    } catch (error) {
      if (error.code !== 'ENOENT') throw error;
    }
  }
  if (!value) throw new Error('Configure DORAREAD_CLOUD_URL or the local App cloud.json before connecting.');
  const url = new URL(value);
  if (url.username || url.password || url.pathname !== '/' || url.search || url.hash ||
      (url.protocol !== 'https:' && !(url.protocol === 'http:' && ['localhost', '127.0.0.1'].includes(url.hostname)))) {
    throw new Error('Use an HTTPS server origin without credentials, a path, a query or a fragment.');
  }
  return url.origin;
}
