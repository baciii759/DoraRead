const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');

const DEFAULT_PREFS = {
  theme: 'light', fontSize: 17, lineHeight: 1.9, contentWidth: 740,
  fontFamily: 'sans', sidebar: true, comments: true, author: '我',
  restoreSession: true, showLineNumbers: true,
};
const freshState = () => ({ version: 1, prefs: { ...DEFAULT_PREFS }, recents: [], catalog: {}, docs: {}, session: { paths: [], active: null } });
const hash = value => crypto.createHash('sha256').update(value).digest('hex');
const supported = file => /\.(pdf|md|markdown|mdown|mkd|txt)$/i.test(file);
const emptyDoc = () => ({ comments: [], bookmarks: [], highlights: [], scroll: 0 });

function copyDirectory(source, destination) {
  fs.mkdirSync(destination, { recursive: true, mode: 0o700 });
  for (const entry of fs.readdirSync(source, { withFileTypes: true })) {
    const input = path.join(source, entry.name);
    const output = path.join(destination, entry.name);
    if (entry.isDirectory()) {
      copyDirectory(input, output);
    } else if (entry.isFile()) {
      fs.copyFileSync(input, output, fs.constants.COPYFILE_EXCL);
      fs.chmodSync(output, fs.statSync(input).mode & 0o777);
    } else if (entry.isSymbolicLink()) {
      let type = 'file';
      try { if (fs.statSync(input).isDirectory()) type = 'dir'; } catch { /* Keep the dangling file link. */ }
      fs.symlinkSync(fs.readlinkSync(input), output, type);
    }
  }
}

function migrateUserDataDirectory(directory, legacyDirectory) {
  if (!directory || !legacyDirectory || path.resolve(directory) === path.resolve(legacyDirectory)) return false;
  if (!fs.existsSync(legacyDirectory) || !fs.statSync(legacyDirectory).isDirectory()) return false;
  if (fs.existsSync(directory) && fs.readdirSync(directory).length > 0) return false;
  const temporary = directory + '.migrating-' + process.pid;
  fs.rmSync(temporary, { recursive: true, force: true });
  fs.mkdirSync(path.dirname(directory), { recursive: true });
  copyDirectory(legacyDirectory, temporary);
  if (fs.existsSync(directory)) fs.rmdirSync(directory);
  fs.renameSync(temporary, directory);
  return true;
}

class Store {
  constructor(directory) {
    fs.mkdirSync(directory, { recursive: true });
    this.file = path.join(directory, 'library.json');
    this.warning = '';
    this.state = freshState();
    try {
      this.state = this.parse(fs.readFileSync(this.file, 'utf8'));
    } catch (error) {
      if (error.code !== 'ENOENT') {
        try { this.state = this.parse(fs.readFileSync(this.file + '.bak', 'utf8')); this.warning = '资料库已从备份恢复。'; }
        catch { this.warning = '资料库无法读取，已保留原文件，并建立新的资料库。'; }
        fs.copyFileSync(this.file, this.file + '.recovered-' + Date.now());
      }
    }
  }
  parse(text) {
    const value = JSON.parse(text);
    if (!value || value.version !== 1 || !Array.isArray(value.recents) || !value.docs || typeof value.docs !== 'object') throw new Error('资料库格式无效');
    const catalog = Object.fromEntries(Object.keys(value.docs).map(file => [file, {path:file,name:path.basename(file),title:path.basename(file,path.extname(file)),openedAt:0}]));
    for (const item of value.recents) catalog[item.path] = item;
    return { ...freshState(), ...value, catalog: {...catalog, ...value.catalog}, prefs: { ...DEFAULT_PREFS, ...value.prefs } };
  }
  flush() {
    const tmp = this.file + '.tmp';
    const data = JSON.stringify(this.state, null, 2);
    if (fs.existsSync(this.file)) {
      try { this.parse(fs.readFileSync(this.file, 'utf8')); fs.copyFileSync(this.file, this.file + '.bak'); } catch { /* Keep the last valid backup. */ }
    }
    const fd = fs.openSync(tmp, 'w', 0o600);
    try { fs.writeFileSync(fd, data); fs.fsyncSync(fd); } finally { fs.closeSync(fd); }
    fs.renameSync(tmp, this.file);
  }
  touch(file, title) {
    const previous = this.state.recents.find(x => x.path === file);
    this.state.recents = [{ path: file, name: path.basename(file), title, openedAt: Date.now(), pinned: previous?.pinned ?? false }, ...this.state.recents.filter(x => x.path !== file)];
    this.state.catalog[file] = {...this.state.recents[0]};
    // Pinned documents are never evicted by the recent-file limit.
    let count = 0;
    this.state.recents = this.state.recents.filter(x => x.pinned || count++ < 40);
    this.flush();
  }
  document(file) { return this.state.docs[file] || emptyDoc(); }
  updateDocument(file, state) { this.state.docs[file] = validateDocument(state); this.flush(); }
  setPrefs(value) {
    const next = { ...this.state.prefs };
    for (const key of ['sidebar', 'comments', 'restoreSession', 'showLineNumbers']) if (typeof value[key] === 'boolean') next[key] = value[key];
    if (['light', 'dark', 'sepia', 'system'].includes(value.theme)) next.theme = value.theme;
    if (['sans', 'serif', 'mono'].includes(value.fontFamily)) next.fontFamily = value.fontFamily;
    for (const [key, min, max] of [['fontSize', 13, 26], ['lineHeight', 1.4, 2.4], ['contentWidth', 540, 1040]]) {
      if (Number.isFinite(value[key])) next[key] = Math.min(max, Math.max(min, value[key]));
    }
    if (typeof value.author === 'string') next.author = value.author.trim().slice(0, 40) || '我';
    this.state.prefs = next;
    this.flush();
    return next;
  }
}

function validateDocument(input) {
  if (!input || !Array.isArray(input.comments) || !Array.isArray(input.bookmarks)) throw new Error('批注资料格式无效');
  const string = (x, max = 20000) => typeof x === 'string' && x.length <= max;
  const ids = new Set();
  const validateAnchor = a => a && string(a.quote) && a.quote.length > 0 && string(a.prefix, 100) && string(a.suffix, 100) && Number.isInteger(a.start) && a.start >= 0 && (a.page === undefined || Number.isInteger(a.page) && a.page >= 1 && a.page <= 2000);
  for (const thread of input.comments) {
    if (!string(thread.id, 100) || !thread.id || ids.has(thread.id) || !validateAnchor(thread.anchor) || typeof thread.resolved !== 'boolean' || !Array.isArray(thread.messages) || !thread.messages.length) throw new Error('评论格式无效');
    ids.add(thread.id);
    for (const m of thread.messages) {
      if (!string(m.id, 100) || !m.id || ids.has(m.id) || !string(m.text) || !m.text.trim() || !string(m.author, 100) || !Number.isFinite(m.createdAt)) throw new Error('回复格式无效');
      ids.add(m.id);
    }
  }
  for (const b of input.bookmarks) if (!string(b.id, 100) || !validateAnchor(b.anchor) || !Number.isFinite(b.createdAt)) throw new Error('书签格式无效');
  const highlights = Array.isArray(input.highlights) ? input.highlights : [];
  for (const h of highlights) {
    if (!string(h.id, 100) || !h.id || ids.has(h.id) || !validateAnchor(h.anchor) || !Number.isFinite(h.createdAt)) throw new Error('高亮格式无效');
    ids.add(h.id);
  }
  const normalized = { comments: input.comments, bookmarks: input.bookmarks, highlights, scroll: Number.isFinite(input.scroll) ? Math.max(0, Math.min(1, input.scroll)) : 0 };
  if (input.pdf) {
    const {page, zoom, rotation} = input.pdf;
    if (!Number.isInteger(page) || page < 1 || page > 2000 || !Number.isInteger(rotation) || ![0,90,180,270].includes(rotation) || !(zoom === 'fit-width' || zoom === 'fit-page' || Number.isFinite(zoom) && zoom >= .1 && zoom <= 4)) throw new Error('PDF 阅读位置无效');
    normalized.pdf = {page, zoom, rotation};
  }
  if (JSON.stringify(normalized).length > 8 * 1024 * 1024) throw new Error('批注资料过大');
  return normalized;
}

function mergeAnnotations(existing, incoming) {
  const valid = validateDocument(incoming);
  // Same IDs are replaced by explicit import, avoiding duplicated threads on repeated imports.
  const merge = (a, b) => [...a.filter(x => !b.some(y => y.id === x.id)), ...b];
  return { ...existing, comments: merge(existing.comments, valid.comments), bookmarks: merge(existing.bookmarks, valid.bookmarks), highlights: merge(existing.highlights || [], valid.highlights) };
}

function contained(root, file) {
  const relative = path.relative(root, file);
  return relative === '' || (!relative.startsWith('..' + path.sep) && relative !== '..' && !path.isAbsolute(relative));
}

module.exports = { Store, DEFAULT_PREFS, emptyDoc, hash, supported, validateDocument, mergeAnnotations, contained, migrateUserDataDirectory };
