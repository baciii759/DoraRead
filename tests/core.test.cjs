const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { Store, emptyDoc, hash, mergeAnnotations, validateDocument, contained, migrateUserDataDirectory } = require('../electron/core.cjs');
const directory = () => fs.mkdtempSync(path.join(os.tmpdir(), 'doraread-unit-'));
const thread = () => ({ id: 'thread-1', anchor: { quote: '原文', start: 3, prefix: '前文', suffix: '后文' }, createdAt: 1, resolved: false, messages: [{ id: 'message-1', text: '补充', author: '我', createdAt: 1 }] });

test('the local catalog survives recent removal and keeps PDF reading state', t => {
  const dir = directory(); t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const store = new Store(dir);
  for (let i = 0; i < 45; i++) store.touch(`/notes/${i}.md`, `Document ${i}`);
  store.touch('/notes/paper.pdf', 'Paper');
  store.state.recents = store.state.recents.filter(item => item.path !== '/notes/paper.pdf');
  store.updateDocument('/notes/paper.pdf', { ...emptyDoc(), pdf: { page: 2, zoom: 'fit-page', rotation: 90 } });
  const recovered = new Store(dir);
  assert.equal(Object.keys(recovered.state.catalog).length, 46);
  assert.equal(recovered.state.recents.some(item => item.path === '/notes/paper.pdf'), false);
  assert.deepEqual(recovered.document('/notes/paper.pdf').pdf, { page: 2, zoom: 'fit-page', rotation: 90 });
});

test('comments, bookmarks, recents and settings survive a new process state', t => {
  const dir = directory(); t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const store = new Store(dir);
  store.touch('/notes/阅读.md', '阅读');
  const state = { ...emptyDoc(), comments: [thread()], bookmarks: [{ id: 'bookmark-1', anchor: thread().anchor, createdAt: 1 }], scroll: .63 };
  store.updateDocument('/notes/阅读.md', state);
  store.setPrefs({ theme: 'dark', fontSize: 22, author: '读者' });
  const recovered = new Store(dir);
  assert.deepEqual(recovered.document('/notes/阅读.md'), state);
  assert.equal(recovered.state.prefs.author, '读者');
  assert.equal(recovered.state.prefs.theme, 'dark');
  assert.equal(recovered.state.recents[0].path, '/notes/阅读.md');
  if (process.platform !== 'win32') assert.equal(fs.statSync(store.file).mode & 0o777, 0o600);
});

test('a corrupted library recovers the last valid backup and preserves corrupt data', t => {
  const dir = directory(); t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const store = new Store(dir);
  store.updateDocument('/notes/a.md', { ...emptyDoc(), comments: [thread()] });
  store.setPrefs({ fontSize: 21 });
  fs.writeFileSync(store.file, '{broken');
  const recovered = new Store(dir);
  assert.match(recovered.warning, /备份/);
  assert.equal(recovered.document('/notes/a.md').comments.length, 1);
  assert.ok(fs.readdirSync(dir).some(x => x.startsWith('library.json.recovered-')));
  recovered.flush();
  assert.doesNotThrow(() => JSON.parse(fs.readFileSync(store.file, 'utf8')));
});

test('repeated imports merge without duplicating threads and preserve reading position', () => {
  const existing = { ...emptyDoc(), comments: [thread()], scroll: .5 };
  const incoming = { ...emptyDoc(), comments: [{ ...thread(), resolved: true }] };
  const merged = mergeAnnotations(mergeAnnotations(existing, incoming), incoming);
  assert.equal(merged.comments.length, 1); assert.equal(merged.comments[0].resolved, true); assert.equal(merged.scroll, .5);
});

test('malformed annotations and duplicate identities are rejected', () => {
  assert.throws(() => validateDocument({ ...emptyDoc(), comments: [{ ...thread(), messages: [] }] }));
  assert.throws(() => validateDocument({ ...emptyDoc(), comments: [thread(), thread()] }));
  assert.throws(() => validateDocument({ ...emptyDoc(), comments: [{ ...thread(), anchor: { quote: '', start: 0 } }] }));
  assert.throws(() => validateDocument({ ...emptyDoc(), comments: [{ ...thread(), messages: [{ id: 'x', text: ' ', author: '我', createdAt: 1 }] }] }));
});

test('reader preferences are bounded and ignore unsupported values', t => {
  const dir = directory(); t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const store = new Store(dir);
  store.setPrefs({ theme: 'arbitrary', fontSize: 999, contentWidth: -50, lineHeight: .1, author: '   ', sidebar: 'true' });
  assert.equal(store.state.prefs.theme, 'light'); assert.equal(store.state.prefs.fontSize, 26);
  assert.equal(store.state.prefs.contentWidth, 540); assert.equal(store.state.prefs.lineHeight, 1.4);
  assert.equal(store.state.prefs.author, '我'); assert.equal(store.state.prefs.sidebar, true);
});

test('directory checks reject traversal and sibling-prefix tricks', () => {
  assert.equal(contained('/notes/doc', '/notes/doc/sub/picture.png'), true);
  assert.equal(contained('/notes/doc', '/notes/document/picture.png'), false);
  assert.equal(contained('/notes/doc', '/notes/private.png'), false);
  assert.notEqual(hash('one'), hash('two'));
});

test('legacy desktop data is copied once without modifying the old directory', t => {
  const root = directory(); t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const legacy = path.join(root, '墨读 Folio'); const current = path.join(root, 'DoraRead');
  fs.mkdirSync(path.join(legacy, 'nested'), { recursive: true });
  fs.writeFileSync(path.join(legacy, 'library.json'), '{"version":1}');
  fs.writeFileSync(path.join(legacy, 'nested', 'cloud-auth.json'), '{"token":"old"}');
  assert.equal(migrateUserDataDirectory(current, legacy), true);
  assert.equal(fs.readFileSync(path.join(current, 'library.json'), 'utf8'), '{"version":1}');
  assert.equal(fs.readFileSync(path.join(current, 'nested', 'cloud-auth.json'), 'utf8'), '{"token":"old"}');
  fs.writeFileSync(path.join(current, 'library.json'), '{"version":2}');
  assert.equal(migrateUserDataDirectory(current, legacy), false);
  assert.equal(fs.readFileSync(path.join(current, 'library.json'), 'utf8'), '{"version":2}');
  assert.equal(fs.readFileSync(path.join(legacy, 'library.json'), 'utf8'), '{"version":1}');
});
