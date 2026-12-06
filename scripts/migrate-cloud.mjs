import fs from 'node:fs/promises';
import path from 'node:path';
import { createHash } from 'node:crypto';
import { fileURLToPath } from 'node:url';
import { isDeepStrictEqual } from 'node:util';
import { cloudEndpoint } from './cloud-endpoint.mjs';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const endpoint = await cloudEndpoint();
const userData = process.env.DORAREAD_MIGRATION_DATA || process.env.FOLIO_MIGRATION_DATA || path.join(process.env.HOME, 'Library/Application Support/DoraRead');
const credentials = JSON.parse(await fs.readFile(path.join(project, 'private/cloud-account.json'), 'utf8'));
const login = await fetch(endpoint + '/api/login', { method: 'POST', headers: { 'X-DoraRead-Request': '1', 'Content-Type': 'application/json' }, body: JSON.stringify(credentials) });
if (!login.ok) throw new Error('无法登录云端资料库');
const cookie = login.headers.getSetCookie().find(value => value.startsWith('doraread_session='))?.split(';')[0];
if (!cookie) throw new Error('登录未返回有效会话');
async function api(url, method = 'GET', value) {
  const response = await fetch(endpoint + url, { method, headers: { Cookie: cookie, 'X-DoraRead-Request': '1', 'X-DoraRead-Device': 'migration', ...(value === undefined ? {} : { 'Content-Type': 'application/json' }) }, body: value === undefined ? undefined : JSON.stringify(value) });
  const result = await response.json(); if (!response.ok) throw new Error(result.error || '迁移请求失败'); return result;
}
const libraryFile = path.join(userData, 'library.json');
const original = await fs.readFile(libraryFile, 'utf8');
const library = JSON.parse(original);
const backup = path.join(project, 'backups', 'local-' + new Date().toISOString().replace(/[:.]/g, '-'));
await fs.mkdir(backup, { recursive: true, mode: 0o700 });
await fs.writeFile(path.join(backup, 'library.json'), original, { mode: 0o600 });
const paths = [...new Set([...library.recents.map(file => file.path), ...Object.keys(library.docs), ...(library.session?.paths || [])])];
const mapping = {}, records = [];
for (const file of paths) {
  if (file.startsWith('cloud:')) { mapping[file] = file; continue; }
  const example = file.includes('/app.asar/examples/') ? path.join(project, 'examples', path.basename(file)) : file;
  let content;
  try { content = new TextDecoder('utf-8', { fatal: true }).decode(await fs.readFile(example)); }
  catch (error) { if (library.docs[file]?.comments?.length) throw new Error('带评论的文档无法读取，停止迁移：' + file); console.log('Skipped unavailable recent file:', path.basename(file)); continue; }
  const state = library.docs[file] || { comments: [], bookmarks: [], scroll: 0 };
  const sourceKey = createHash('sha256').update(file).digest('hex');
  await fs.writeFile(path.join(backup, sourceKey + '.md'), content, { mode: 0o600 });
  const assets = [], sources = [...content.matchAll(/!\[[^\]]*\]\(\s*<?([^\s)>]+)>?(?:\s+["'][^"']*["'])?\s*\)|<img\b[^>]*\bsrc=["']([^"']+)["']/gi)].map(match => match[1] || match[2]);
  for (const source of sources) {
    if (/^(?:[a-z][a-z\d+.-]*:|\/\/)/i.test(source)) continue;
    const relative = decodeURIComponent(source.split('#')[0].split('?')[0]).replace(/^\.\//, '');
    const root = await fs.realpath(path.dirname(example));
    let asset; try { asset = await fs.realpath(path.resolve(root, relative)); } catch { continue; }
    if (!asset.startsWith(root + path.sep) || !/\.(png|jpe?g|gif|webp|avif|svg|bmp|ico)$/i.test(asset)) continue;
    const data = await fs.readFile(asset); assets.push({ path: path.relative(root, asset).split(path.sep).join('/'), data: data.toString('base64') });
  }
  const document = await api('/api/documents/import', 'POST', { name: path.basename(file), content, state, sourceKey, assets });
  const remote = await api('/api/documents/' + document.path.slice(6));
  if (remote.content !== content || !isDeepStrictEqual(remote.state.comments, state.comments) || !isDeepStrictEqual(remote.state.bookmarks, state.bookmarks)) throw new Error('迁移回读校验失败，保留本地备份并停止：' + path.basename(file));
  mapping[file] = document.path; records.push({ localPath: file, cloudPath: document.path, comments: state.comments.length, bookmarks: state.bookmarks.length, version: document.version });
}
await api('/api/prefs', 'PATCH', library.prefs);
for (const recent of library.recents.slice().reverse()) {
  const cloud = mapping[recent.path]; if (!cloud) continue;
  await api('/api/documents/' + cloud.slice(6) + '/touch', 'POST');
  if (recent.pinned) { const remote = (await api('/api/bootstrap')).recents.find(value => value.path === cloud); if (!remote?.pinned) await api('/api/documents/' + cloud.slice(6) + '/pin', 'POST'); }
}
const session = { paths: (library.session.paths || []).map(file => mapping[file]).filter(Boolean), active: mapping[library.session.active] || null };
await api('/api/session', 'PUT', session);
const manifest = { endpoint, completedAt: new Date().toISOString(), backup, records, session };
await fs.writeFile(path.join(project, 'private/cloud-migration.json'), JSON.stringify(manifest, null, 2), { mode: 0o600 });
const localFiles = Object.fromEntries(records.filter(record => !record.localPath.includes('/app.asar/')).map(record => [record.cloudPath, { path: record.localPath, version: record.version }]));
await fs.writeFile(path.join(userData, 'cloud.json'), JSON.stringify({ url: endpoint, localFiles }, null, 2), { mode: 0o600 });
await fs.writeFile(path.join(userData, 'cloud-auth.json'), JSON.stringify({ token: cookie.slice('doraread_session='.length) }), { mode: 0o600 });
console.log(JSON.stringify({ endpoint, backup, documents: records.length, comments: records.reduce((sum, r) => sum + r.comments, 0), bookmarks: records.reduce((sum, r) => sum + r.bookmarks, 0), verified: true }, null, 2));
