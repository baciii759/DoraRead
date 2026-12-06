import { _electron as electron, chromium } from 'playwright';
import { expect } from '@playwright/test';
import fs from 'node:fs/promises';
import path from 'node:path';
import os from 'node:os';
import { fileURLToPath } from 'node:url';
import { isDeepStrictEqual } from 'node:util';
import { cloudEndpoint } from './cloud-endpoint.mjs';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const endpoint = await cloudEndpoint();
const credentials = JSON.parse(await fs.readFile(path.join(project, 'private/cloud-account.json'), 'utf8'));
const manifest = JSON.parse(await fs.readFile(path.join(project, 'private/cloud-migration.json'), 'utf8'));
const bundle = process.argv[2] ? path.resolve(process.argv[2]) : path.join(project, 'release/mac-arm64/DoraRead.app');
const response = await fetch(endpoint + '/api/login', { method: 'POST', headers: { 'X-DoraRead-Request': '1', 'Content-Type': 'application/json' }, body: JSON.stringify(credentials) });
if (!response.ok) throw new Error('Cloud login failed');
const cookie = response.headers.getSetCookie().find(value => value.startsWith('doraread_session='))?.split(';')[0];
if (!cookie) throw new Error('Cloud session missing');
const protectedResponse = await fetch(endpoint + '/api/bootstrap'); expect(protectedResponse.status).toBe(401);
let checkedComments = 0;
let activeComments = 0;
const original = JSON.parse(await fs.readFile(path.join(manifest.backup, 'library.json'), 'utf8'));
for (const record of manifest.records) {
  const docResponse = await fetch(endpoint + '/api/documents/' + record.cloudPath.slice(6), { headers: { Cookie: cookie } });
  expect(docResponse.ok).toBe(true); const doc = await docResponse.json(); expect(doc.state.comments).toHaveLength(record.comments); checkedComments += record.comments;
  expect(isDeepStrictEqual(doc.state.comments, original.docs[record.localPath]?.comments || [])).toBe(true);
  if (!record.localPath.includes('/app.asar/')) {
    const localContent = new TextDecoder('utf-8', { fatal: true }).decode(await fs.readFile(record.localPath));
    expect(doc.content).toBe(localContent);
  }
  if (record.cloudPath === manifest.session.active) activeComments = doc.state.comments.filter(comment => !comment.resolved).length;
}
const data = await fs.mkdtemp(path.join(os.tmpdir(), 'doraread-live-check-'));
await fs.writeFile(path.join(data, 'cloud-auth.json'), JSON.stringify({ token: cookie.slice('doraread_session='.length) }), { mode: 0o600 });
let app, browser;
try {
  app = await electron.launch({ executablePath: path.join(bundle, 'Contents/MacOS/DoraRead'), args: [], env: { ...process.env, DORAREAD_ALLOW_MULTIPLE: '1', DORAREAD_DATA_DIR: data } });
  const page = await app.firstWindow(); await expect(page.locator('.loading-screen')).toHaveCount(0); await expect(page.locator('.markdown-body h1')).toBeVisible();
  expect(new URL(page.url()).origin).toBe(endpoint); expect(await page.evaluate(() => window.doraread.cloud)).toBe(true); expect(await app.evaluate(({ app }) => app.isPackaged)).toBe(true);
  await expect(page.locator('.comment-card')).toHaveCount(activeComments);
  const before = await page.locator('.recent-files').evaluate(el => ({ height: el.scrollHeight, width: el.clientWidth }));
  await page.locator('.recent-more').first().click(); await expect(page.getByRole('menu', { name: '文件操作' })).toBeVisible(); expect(await page.locator('.recent-files').evaluate(el => ({ height: el.scrollHeight, width: el.clientWidth }))).toEqual(before); await page.keyboard.press('Escape');
  await page.screenshot({ path: path.join(project, 'docs/screenshots/doraread-desktop-cvm.png'), animations: 'disabled' });
  browser = await chromium.launch({ channel: 'chrome', headless: true }); const context = await browser.newContext({ viewport: { width: 1480, height: 950 } });
  await context.addCookies([{ name: 'doraread_session', value: cookie.slice('doraread_session='.length), url: endpoint, httpOnly: true, secure: true, sameSite: 'Strict' }]);
  const web = await context.newPage(); await web.goto(endpoint); await expect(web.locator('.markdown-body h1')).toBeVisible(); await expect(web.locator('.comment-card')).toHaveCount(activeComments); await web.screenshot({ path: path.join(project, 'docs/screenshots/doraread-web-cvm.png'), animations: 'disabled' });
  const exit = app.waitForEvent('close'); await app.evaluate(({ app }) => { setTimeout(() => app.quit(), 50); }); await exit; app = null;
  const result = { endpoint, migratedDocuments: manifest.records.length, comments: checkedComments, fullCommentContent: true, linkedLocalContent: true, packagedDesktop: true, web: true, authenticated: true, dropdown: true };
  await fs.writeFile(path.join(project, 'private/cloud-verification.json'), JSON.stringify(result, null, 2), { mode: 0o600 });
  console.log(JSON.stringify(result, null, 2));
} finally { if (app) await app.close(); if (browser) await browser.close(); await fs.rm(data, { recursive: true, force: true }); }
