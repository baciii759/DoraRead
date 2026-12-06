import type { LibraryDocument, Bootstrap, DocumentState, OpenResult, ReaderDocument, Recent, RemoteSnapshot } from '../types';

type Native = Window['doraread'];
const copy = <T,>(value: T): T => structuredClone(value);
const id = (path: string) => encodeURIComponent(path.replace(/^cloud:/, ''));
const fileTypes = '.pdf,.md,.markdown,.mdown,.mkd,.txt,.png,.jpg,.jpeg,.gif,.webp,.avif,.svg,.bmp,.ico';

export class ApiError extends Error { constructor(public status: number, message: string) { super(message); } }
let device = localStorage.getItem('doraread-device');
if (!device) { device = crypto.randomUUID(); localStorage.setItem('doraread-device', device); }
export async function request<T = unknown>(url: string, method = 'GET', body?: unknown, signal?: AbortSignal): Promise<T> {
  const response = await fetch(url, { method, credentials: 'same-origin', signal, headers: { 'X-DoraRead-Request': '1', 'X-DoraRead-Device': device!, ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) }, body: body === undefined ? undefined : JSON.stringify(body) });
  const value = await response.json().catch(() => ({}));
  if (!response.ok) { if (response.status === 401) window.dispatchEvent(new Event('doraread-login-required')); throw new ApiError(response.status, value.error || ([502, 503, 504].includes(response.status) ? '服务正在重启或暂时不可用，请稍后重试' : '服务暂时无法连接')); }
  return value as T;
}
export function chooseFiles(accept: string, multiple = false): Promise<File[]> {
  return new Promise(resolve => {
    const input = document.createElement('input'); input.type = 'file'; input.accept = accept; input.multiple = multiple;
    input.addEventListener('change', () => resolve([...input.files || []]), { once: true });
    input.addEventListener('cancel', () => resolve([]), { once: true }); input.click();
  });
}
function download(data: BlobPart, name: string, type: string) {
  const url = URL.createObjectURL(new Blob([data], { type }));
  const link = document.createElement('a'); link.href = url; link.download = name; link.click();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
}

export function createCloudBridge(native?: Native): Native {
  const documents = new Map<string, ReaderDocument>();
  const stateBase = new Map<string, DocumentState>();
  const queues = new Map<string, Promise<unknown>>();
  const localPaths = new Map<string, string>();
  let links: Record<string, { path: string; version: string }> = {};
  const linksReady = native?.localLinks?.().then(value => { links = value; for (const [cloud, local] of Object.entries(value)) localPaths.set(cloud, local.path); }) || Promise.resolve();
  const fileListeners = new Set<(value: { path: string; missing: boolean; localContent?: string; baseVersion?: string }) => void>();
  const syncingFiles = new Set<string>();
  const pendingLocalFiles = new Set<string>();
  async function mirror(doc: ReaderDocument) {
    await linksReady; const link = links[doc.path];
    if (!native?.mirrorLocal || !link || link.version === doc.version || syncingFiles.has(doc.path)) return;
    syncingFiles.add(doc.path);
    try {
      const result = await native.mirrorLocal(doc.path, doc.content, link.version);
      if (result?.conflict) fileListeners.forEach(callback => callback({ path: doc.path, missing: false, localContent: result.content, baseVersion: result.version }));
      else if (result) link.version = result.version;
    } finally { syncingFiles.delete(doc.path); }
  }
  async function localChanged(file: string) {
    await linksReady;
    const pair = Object.entries(links).find(([, value]) => value.path === file); if (!pair || !native || syncingFiles.has(pair[0])) return;
    pendingLocalFiles.add(file);
    const [cloudPath, link] = pair; syncingFiles.add(cloudPath);
    try {
      const local = await native.refresh(file);
      const remote = await request<ReaderDocument>(`/api/documents/${id(cloudPath)}`);
      const contentHash = [...new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(local.content)))].map(value => value.toString(16).padStart(2, '0')).join('');
      if (contentHash === remote.version) { link.version = remote.version; await native.linkLocal?.(cloudPath, file, remote.version); pendingLocalFiles.delete(file); return; }
      if (contentHash === link.version) { pendingLocalFiles.delete(file); return; }
      if (remote.version !== link.version) { pendingLocalFiles.delete(file); fileListeners.forEach(callback => callback({ path: cloudPath, missing: false, localContent: local.content, baseVersion: link.version })); return; }
      const saved = await mutate<ReaderDocument>(`/api/documents/${id(cloudPath)}`, 'PUT', { content: local.content, version: link.version });
      link.version = saved.version; await native.linkLocal?.(cloudPath, file, saved.version);
      pendingLocalFiles.delete(file);
      fileListeners.forEach(callback => callback({ path: cloudPath, missing: false }));
    } finally { syncingFiles.delete(cloudPath); }
  }
  type Unsent = { base: DocumentState; next: DocumentState; status: number };
  let restored: [string, Unsent][] = [];
  try { restored = JSON.parse(localStorage.getItem('doraread-unsent-comments') || '[]'); } catch { /* Invalid local cache does not replace server data. */ }
  const unsent = new Map<string, Unsent>(Array.isArray(restored) ? restored.filter(entry => Array.isArray(entry) && typeof entry[0] === 'string' && entry[1]?.base && entry[1]?.next) : []);
  const persistUnsent = () => localStorage.setItem('doraread-unsent-comments', JSON.stringify([...unsent]));
  const listeners = new Set<(value: RemoteSnapshot) => void>();
  let sequence = -1, pending = 0, epoch = 0, timer: ReturnType<typeof setInterval> | undefined;
  const remember = (doc: ReaderDocument) => {
    const draft = unsent.get(doc.path);
    if (draft) doc = { ...doc, state: copy(draft.next) };
    documents.set(doc.path, copy(doc)); stateBase.set(doc.path, copy(doc.state)); return doc;
  };
  async function mutate<T>(url: string, method: string, body?: unknown) {
    pending++; epoch++;
    try { return await request<T>(url, method, body); } finally { pending--; }
  }
  async function recents() { return (await request<Bootstrap>('/api/bootstrap')).recents; }
  async function poll() {
    if (pending || !listeners.size || document.visibilityState === 'hidden') return;
    for (const file of pendingLocalFiles) { try { await localChanged(file); } catch { return; } }
    const retries = [...unsent].filter(([, value]) => value.status !== 409 && value.status !== 400);
    if (retries.length) {
      for (const [path, value] of retries) {
        try { await bridge.saveDocument(path, value.next); if (!unsent.size) window.dispatchEvent(new Event('doraread-sync-restored')); }
        catch { return; }
      }
    }
    const generation = epoch;
    try {
      const snapshot = await request<RemoteSnapshot & { sequence: number }>(`/api/sync?after=${sequence}`);
      if (pending || generation !== epoch || snapshot.sequence < sequence) return;
      sequence = snapshot.sequence;
      if (snapshot.documents) {
        snapshot.documents = snapshot.documents.map(remember); listeners.forEach(listener => listener(snapshot));
        for (const doc of snapshot.documents) void mirror(doc).catch(() => {});
      }
    } catch { /* Reads retry automatically; failed writes still reject visibly. */ }
  }
  async function upload(file: { name: string; content: string; state?: DocumentState; path?: string; kind?: 'pdf'; sourceData?: string }, assets: { path: string; data: string }[] = []) {
    let sourceKey = '';
    if (file.path) { const hash = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(file.path)); sourceKey = [...new Uint8Array(hash)].map(x => x.toString(16).padStart(2, '0')).join(''); }
    if (file.kind === 'pdf' && file.sourceData) {
      const {parsePDF, base64Bytes} = await import('../lib/pdf');
      const parsed = await parsePDF(base64Bytes(file.sourceData), file.name);
      const imported = remember(await mutate<ReaderDocument>('/api/documents/import-pdf', 'POST', {name: file.name, data: file.sourceData, sourceKey, ...parsed}));
      if (file.path) localPaths.set(imported.path, file.path);
      return imported;
    }
    const doc = remember(await mutate<ReaderDocument>('/api/documents/import', 'POST', { name: file.name, content: file.content, state: file.state, sourceKey, assets }));
    if (file.path) {
      localPaths.set(doc.path, file.path);
      if (native?.linkLocal && await native.linkLocal(doc.path, file.path, doc.version)) links[doc.path] = { path: file.path, version: doc.version };
    }
    return doc;
  }
  async function openBrowserFiles(files: File[]): Promise<OpenResult> {
    const result: OpenResult = { files: [], errors: [], recents: [] };
    const images = files.filter(file => /\.(png|jpe?g|gif|webp|avif|svg|bmp|ico)$/i.test(file.name));
    for (const file of files.filter(file => /\.(pdf|md|markdown|mdown|mkd|txt)$/i.test(file.name))) {
      try {
        if (/\.pdf$/i.test(file.name)) {
          if (file.size > 20 * 1024 * 1024) throw new Error('PDF 超过 20 MB');
          const {bytesBase64} = await import('../lib/pdf');
          result.files.push(await upload({name: file.name, content: '', kind: 'pdf', sourceData: await bytesBase64(new Uint8Array(await file.arrayBuffer()))}));
          continue;
        }
        if (!/\.(md|markdown|mdown|mkd|txt)$/i.test(file.name)) throw new Error('请选择 Markdown 或文本文件');
        if (file.size > 20 * 1024 * 1024) throw new Error('文档超过 20 MB');
        const content = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer());
        const assets: { path: string; data: string }[] = [];
        for (const image of images) {
          if (image.size > 20 * 1024 * 1024) throw new Error('图片超过 20 MB');
          const base64 = await new Promise<string>((resolve, reject) => { const reader = new FileReader(); reader.onload = () => resolve(String(reader.result).split(',')[1]); reader.onerror = reject; reader.readAsDataURL(image); });
          const references = [...content.matchAll(/!\[[^\]]*\]\(\s*<?([^\s)>]+)>?(?:\s+["'][^"']*["'])?\s*\)|<img\b[^>]*\bsrc=["']([^"']+)["']/gi)].map(match => match[1] || match[2]);
          for (const reference of references) {
            if (/^(?:[a-z][a-z\d+.-]*:|\/\/|\/)/i.test(reference)) continue;
            const relative = decodeURIComponent(reference.split('#')[0].split('?')[0]).replace(/^\.\//, '');
            if (relative.split('/').at(-1) === image.name && !relative.split('/').includes('..') && !assets.some(asset => asset.path === relative)) assets.push({ path: relative, data: base64 });
          }
        }
        result.files.push(await upload({ name: file.name, content }, assets));
      } catch (error) { result.errors.push(`${file.name}：${(error as Error).message}`); }
    }
    if (!result.files.length && !result.errors.length && files.length) result.errors.push('请至少选择一份 Markdown、PDF 或文本文件；图片可以一起选择');
    result.recents = await recents(); return result;
  }
  const bridge: Native = {
    cloud: true,
    async listDocuments() { return (await request<{documents: LibraryDocument[]}>('/api/documents')).documents; },
    async createDocument(title) {
      const result = await mutate<{ document: ReaderDocument; recents: Recent[] }>('/api/documents', 'POST', { title });
      return { document: remember(result.document), recents: result.recents };
    },
    async bootstrap() {
      const value = await request<Bootstrap>('/api/bootstrap');
      if (unsent.size) { value.warning = '有批注尚未同步，草稿已在这台设备保留。网络恢复后会重试；内容冲突需要重新检查。'; value.unsynced = true; }
      return value;
    },
    async pendingFiles() { return native ? await native.pendingFiles() : []; },
    async open() {
      if (!native) return openBrowserFiles(await chooseFiles(fileTypes, true));
      const result = await native.open();
      const uploaded: OpenResult = { files: [], errors: result.errors, recents: [] };
      for (const file of result.files) {
        try { const assets = native.collectAssets ? await native.collectAssets(file.path) : []; uploaded.files.push(await upload(file, assets)); }
        catch (error) { uploaded.errors.push(`${file.name}：${(error as Error).message}`); }
      }
      uploaded.recents = await recents(); return uploaded;
    },
    async openPaths(paths) {
      const result: OpenResult = { files: [], errors: [], recents: [] };
      for (const path of paths) {
        try {
          if (path.startsWith('cloud:')) { const opened = await bridge.reopen(path); result.files.push(...opened.files); }
          else if (native) {
            const local = await native.reopen(path); result.errors.push(...local.errors);
            for (const file of local.files) result.files.push(await upload(file, native.collectAssets ? await native.collectAssets(file.path) : []));
          }
        } catch (error) { result.errors.push((error as Error).message); }
      }
      result.recents = await recents(); return result;
    },
    async openBrowserFiles(files) { return openBrowserFiles(files); },
    async reopen(path) {
      if (!path.startsWith('cloud:')) return bridge.openPaths([path]);
      const result = await mutate<OpenResult>(`/api/documents/${id(path)}/touch`, 'POST'); result.files.forEach(remember); return result;
    },
    async relative(from, target) { const result = await mutate<OpenResult>(`/api/documents/${id(from)}/relative`, 'POST', { target }); result.files.forEach(remember); return result; },
    async refresh(path) { return remember(await request<ReaderDocument>(`/api/documents/${id(path)}`)); },
    async save(path, content, version) { const doc = remember(await mutate<ReaderDocument>(`/api/documents/${id(path)}`, 'PUT', { content, version })); await mirror(doc); return doc; },
    async saveAs(path, content) { const result = await mutate<{ document: ReaderDocument; recents: Recent[] }>(`/api/documents/${id(path)}/copy`, 'POST', { content }); remember(result.document); return result; },
    async saveDocument(path, state) {
      const base = copy(stateBase.get(path) || documents.get(path)?.state || { comments: [], bookmarks: [], scroll: 0 });
      const next = copy(state); stateBase.set(path, next); epoch++; pending++;
      // Persist before sending so a reload or interrupted connection cannot drop a comment.
      unsent.set(path, { base: unsent.get(path)?.base || base, next, status: 0 });
      try { persistUnsent(); } catch (error) { pending--; throw new Error('本机草稿空间不足，请导出批注后重试'); }
      const previous = queues.get(path) || Promise.resolve();
      const work = previous.catch(() => {}).then(async () => {
        const original = unsent.get(path)?.base || base;
        try {
          await request(`/api/documents/${id(path)}/state`, 'PATCH', { base: original, next });
          const latest = unsent.get(path);
          if (latest?.next === next) unsent.delete(path);
          else if (latest) latest.base = next;
          persistUnsent(); return true;
        } catch (error) {
          const latest = unsent.get(path);
          if (latest) latest.status = error instanceof ApiError ? error.status : 0;
          persistUnsent(); throw error;
        }
      }).finally(() => { pending--; });
      queues.set(path, work); return work;
    },
    savePrefs: value => mutate('/api/prefs', 'PATCH', value),
    saveSession: value => mutate('/api/session', 'PUT', value),
    removeRecent: path => mutate(`/api/documents/${id(path)}/recent`, 'DELETE'),
    pinRecent: path => mutate(`/api/documents/${id(path)}/pin`, 'POST'),
    async exportFile(payload) {
      const doc = await bridge.refresh(payload.path);
      if (doc.kind === 'pdf' && payload.format === 'pdf' && doc.sourceURL) {
        const response = await fetch(doc.sourceURL, {credentials: 'same-origin'}); if (!response.ok) throw new Error('PDF 原件无法下载');
        download(await response.arrayBuffer(), doc.name, 'application/pdf'); return doc.name;
      }
      if (native) return native.exportFile({ ...payload, name: doc.name, state: doc.state, documentHash: doc.version });
      if (payload.format === 'annotations') {
        download(JSON.stringify({ format: 'doraread-annotations', version: 1, document: doc.name, documentHash: doc.version, exportedAt: new Date().toISOString(), state: doc.state }, null, 2), doc.name + '.doraread.json', 'application/json');
      } else {
        const markup = `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data: https:; style-src 'unsafe-inline'; font-src data:;"><style>${payload.css || ''}</style><body><article class="markdown-body">${payload.html || ''}</article></body></html>`;
        if (payload.format === 'html') download(markup, doc.name.replace(/\.[^.]+$/, '') + '.html', 'text/html');
        else {
          const frame = document.createElement('iframe'); frame.className = 'print-frame'; frame.setAttribute('sandbox', 'allow-same-origin allow-modals');
          const src = URL.createObjectURL(new Blob([markup], { type: 'text/html' })); frame.src = src; document.body.append(frame);
          await new Promise<void>((resolve, reject) => { frame.onload = () => { try { frame.contentWindow?.focus(); frame.contentWindow?.print(); resolve(); } catch (e) { reject(e); } }; frame.onerror = () => reject(new Error('打印页面未能加载')); });
          setTimeout(() => { URL.revokeObjectURL(src); frame.remove(); }, 60000);
        }
      }
      return payload.format === 'pdf' || payload.format === 'print' ? '打印窗口（可选择存为 PDF）' : '浏览器下载';
    },
    async importAnnotations(path) {
      const [file] = await chooseFiles('.json'); if (!file) return null;
      if (file.size > 8 * 1024 * 1024) throw new Error('批注文件过大');
      const value = JSON.parse(await file.text());
      if (!['doraread-annotations', 'folio-annotations'].includes(value.format) || value.version !== 1 || !value.state) throw new Error('这不是 DoraRead 批注文件');
      const doc = await bridge.refresh(path);
      if (value.documentHash !== doc.version && !confirm('文档内容与导出时不同，是否继续导入并尝试定位引文？')) return null;
      const merge = <T extends { id: string }>(base: T[], next: T[]) => [...base.filter(a => !next.some(b => a.id === b.id)), ...next];
      const state = { ...doc.state, comments: merge(doc.state.comments, Array.isArray(value.state.comments) ? value.state.comments : []), bookmarks: merge(doc.state.bookmarks, Array.isArray(value.state.bookmarks) ? value.state.bookmarks : []), highlights: merge(doc.state.highlights || [], Array.isArray(value.state.highlights) ? value.state.highlights : []) };
      await bridge.saveDocument(path, state); return (await bridge.refresh(path)).state;
    },
    async reveal(path) { const local = localPaths.get(path); if (native && local) await native.reveal(local); else { const doc = await bridge.refresh(path); download(doc.content, doc.name, 'text/markdown'); } },
    async external(url) { if (native) return native.external(url); const parsed = new URL(url); if (!['http:', 'https:', 'mailto:'].includes(parsed.protocol)) throw new Error('链接类型不支持'); window.open(parsed.href, '_blank', 'noopener,noreferrer'); },
    async copy(text) {
      if (native) return native.copy(text);
      await navigator.clipboard.writeText(text); return true;
    },
    pathForFile: file => native?.pathForFile(file) || '',
    onCommand(callback) {
      const unsubscribe = native?.onCommand(callback);
      const keyboard = (event: KeyboardEvent) => {
        if (native || !(event.metaKey || event.ctrlKey)) return;
        const commands: Record<string, string> = { o: 'open', f: event.shiftKey ? 'focus' : 'find', m: 'comment', e: event.shiftKey ? 'export-pdf' : 'source', s: event.shiftKey ? 'save-as' : 'save', p: 'print', ',': 'settings', '/': 'shortcuts', '\\': 'sidebar', c: 'comments' };
        if (event.key.toLowerCase() === 'm' && !event.shiftKey || event.key.toLowerCase() === 'c' && !event.shiftKey) return;
        const command = commands[event.key.toLowerCase()]; if (command) { event.preventDefault(); callback(command); }
      };
      document.addEventListener('keydown', keyboard); return () => { unsubscribe?.(); document.removeEventListener('keydown', keyboard); };
    },
    onFiles(callback) {
      return native ? native.onFiles(result => { void (async () => {
        const uploaded: OpenResult = { files: [], errors: result.errors, recents: [] };
        for (const file of result.files) uploaded.files.push(await upload(file, native.collectAssets ? await native.collectAssets(file.path) : []));
        uploaded.recents = await recents(); callback(uploaded);
      })().catch(error => window.dispatchEvent(new CustomEvent('doraread-error', { detail: (error as Error).message }))); }) : () => {};
    },
    onFileChanged(callback) {
      fileListeners.add(callback);
      const unsubscribe = native?.onFileChanged(value => {
        if (value.missing) return;
        void localChanged(value.path).catch(error => window.dispatchEvent(new CustomEvent('doraread-error', { detail: (error as Error).message })));
      });
      void linksReady.then(async () => { for (const link of Object.values(links)) await localChanged(link.path); }).catch(() => {});
      return () => { fileListeners.delete(callback); unsubscribe?.(); };
    },
    onRemoteChange(callback) {
      listeners.add(callback);
      if (!timer) timer = setInterval(() => void poll(), 2000);
      void poll(); const visible = () => { if (document.visibilityState === 'visible') void poll(); }; document.addEventListener('visibilitychange', visible);
      return () => { listeners.delete(callback); document.removeEventListener('visibilitychange', visible); if (!listeners.size) { clearInterval(timer); timer = undefined; } };
    },
    async closeReady() { if (native) return native.closeReady(); return true; },
  };
  return bridge;
}
