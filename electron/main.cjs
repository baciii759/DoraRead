const { app, BrowserWindow, ipcMain, dialog, Menu, shell, clipboard, protocol, net, nativeTheme } = require('electron');
const fs = require('node:fs');
const fsp = require('node:fs/promises');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const crypto = require('node:crypto');
const { Store, hash, supported, mergeAnnotations, contained, validateDocument, migrateUserDataDirectory } = require('./core.cjs');

app.setName('DoraRead');
const dataOverride = process.env.DORAREAD_DATA_DIR || process.env.FOLIO_DATA_DIR;
const userData = dataOverride ? path.resolve(dataOverride) : path.join(app.getPath('appData'), 'DoraRead');
if (!dataOverride) migrateUserDataDirectory(userData, path.join(app.getPath('appData'), '墨读 Folio'));
app.setPath('userData', userData);
protocol.registerSchemesAsPrivileged([{ scheme: 'doraread-asset', privileges: { standard: true, secure: true, supportFetchAPI: true, corsEnabled: true } }]);
let win, store, closing = false, quitRequested = false;
const opened = new Map();
const assetRoots = new Map();
const pendingFiles = [];
const devURL = process.env.DORAREAD_DEV_URL || process.env.FOLIO_DEV_URL;
let cloudOrigin = '';
let cloudLinks = {};
let cloudConfigWrite = Promise.resolve();
function persistCloudLinks() {
  cloudConfigWrite = cloudConfigWrite.catch(() => {}).then(async () => {
    const file = path.join(app.getPath('userData'), 'cloud.json');
    await fsp.writeFile(file + '.tmp', JSON.stringify({ url: cloudOrigin, localFiles: cloudLinks }, null, 2), { mode: 0o600 });
    await fsp.rename(file + '.tmp', file);
  });
  return cloudConfigWrite;
}
const guidePath = path.join(app.getAppPath(), 'examples', '欢迎使用 DoraRead.md');
const send = command => win?.webContents.send('command', command);
const filters = [{ name: 'Markdown、PDF 与文本', extensions: ['md', 'markdown', 'mdown', 'mkd', 'txt', 'pdf'] }];

function trusted(event) {
  if (!win || event.sender !== win.webContents || event.senderFrame !== win.webContents.mainFrame) throw new Error('无效的请求来源');
  const url = event.senderFrame.url;
  if (cloudOrigin ? new URL(url).origin !== cloudOrigin : devURL ? !url.startsWith(devURL + '/') && url !== devURL : url !== pathToFileURL(path.join(__dirname, '../dist/index.html')).href) throw new Error('无效的请求页面');
}
function handle(name, fn) { ipcMain.handle(name, async (event, ...args) => { trusted(event); return fn(...args); }); }
function known(file) { if (typeof file !== 'string' || !opened.has(file)) throw new Error('请先打开文件'); return opened.get(file); }
async function readDocument(input, touch = true) {
  if (typeof input !== 'string' || !supported(input)) throw new Error('请选择 Markdown、PDF 或文本文件');
  const file = await fsp.realpath(input);
  const stat = await fsp.stat(file);
  if (!stat.isFile()) throw new Error('这个路径不是文件');
  if (stat.size > 20 * 1024 * 1024) throw new Error('暂时支持 20 MB 以内的文档');
  const buffer = await fsp.readFile(file);
  const isPDF = /\.pdf$/i.test(file);
  let content;
  try { content = isPDF ? '' : new TextDecoder('utf-8', { fatal: true }).decode(buffer); }
  catch { throw new Error('文件不是 UTF-8 编码，请转换为 UTF-8 后打开'); }
  content = content.replace(/^\uFEFF/, '');
  const previous = opened.get(file);
  const token = previous?.token ?? crypto.randomUUID();
  const record = { token, hash: hash(buffer), readonly: isPDF || contained(path.join(app.getAppPath(), 'examples'), file), bom: buffer.subarray(0, 3).equals(Buffer.from([0xef, 0xbb, 0xbf])) };
  opened.set(file, record);
  assetRoots.set(token, path.dirname(file));
  if (!previous) fs.watchFile(file, { interval: 800, persistent: false }, (curr, prev) => {
    if (curr.mtimeMs !== prev.mtimeMs || curr.size !== prev.size) win?.webContents.send('file-changed', { path: file, missing: curr.nlink === 0 });
  });
  const title = content.match(/^#\s+(.+)$/m)?.[1]?.replace(/[*_`]/g, '') ?? path.basename(file, path.extname(file));
  if (touch) { store.touch(file, title); app.addRecentDocument(file); }
  return { path: file, name: path.basename(file), content, version: record.hash, modifiedAt: stat.mtimeMs, assetBase: `doraread-asset://document/${token}/`, kind: isPDF ? 'pdf' : undefined, sourceData: isPDF ? buffer.toString('base64') : undefined, state: store.document(file), readonly: record.readonly };
}
async function readMany(paths) {
  const files = [], errors = [];
  for (const p of paths.slice(0, 30)) {
    try { files.push(await readDocument(p)); } catch (e) { errors.push(`${path.basename(String(p))}：${e.message}`); }
  }
  return { files, errors, recents: store.state.recents };
}
async function openDialog() {
  const result = await dialog.showOpenDialog(win, { title: '打开 Markdown 或 PDF', filters, properties: ['openFile', 'multiSelections'] });
  return result.canceled ? { files: [], errors: [], recents: store.state.recents } : readMany(result.filePaths);
}
function escapeHTML(value) { return value.replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]); }
function makeMenu() {
  const item = (label, accelerator, command) => ({ label, accelerator, click: () => send(command) });
  Menu.setApplicationMenu(Menu.buildFromTemplate([
    ...(process.platform === 'darwin' ? [{ label: 'DoraRead', submenu: [{ role: 'about', label: '关于 DoraRead' }, { type: 'separator' }, item('阅读设置…', 'CmdOrCtrl+,', 'settings'), { type: 'separator' }, { role: 'hide', label: '隐藏 DoraRead' }, { role: 'hideOthers', label: '隐藏其他' }, { role: 'unhide', label: '显示全部' }, { type: 'separator' }, { role: 'quit', label: '退出 DoraRead' }] }] : []),
    { label: '文件', submenu: [item('新建文档…', 'CmdOrCtrl+N', 'new-document'), item('打开文件…', 'CmdOrCtrl+O', 'open'), item('关闭标签页', 'CmdOrCtrl+W', 'close-tab'), { type: 'separator' }, item('保存修改', 'CmdOrCtrl+S', 'save'), item('另存为…', 'CmdOrCtrl+Shift+S', 'save-as'), { type: 'separator' }, item('导出 PDF…', 'CmdOrCtrl+Shift+E', 'export-pdf'), item('导出 HTML…', undefined, 'export-html'), item('导出批注…', undefined, 'export-annotations'), item('导入批注…', undefined, 'import-annotations'), { type: 'separator' }, item('打印…', 'CmdOrCtrl+P', 'print')] },
    { label: '编辑', submenu: [{ role: 'undo', label: '撤销' }, { role: 'redo', label: '重做' }, { type: 'separator' }, { role: 'cut', label: '剪切' }, { role: 'copy', label: '复制' }, { role: 'paste', label: '粘贴' }, { role: 'selectAll', label: '全选' }, { type: 'separator' }, item('查找…', 'CmdOrCtrl+F', 'find'), item('添加评论', 'CmdOrCtrl+Shift+M', 'comment')] },
    { label: '阅读', submenu: [item('显示 / 隐藏侧栏', 'CmdOrCtrl+\\', 'sidebar'), item('显示 / 隐藏评论', 'CmdOrCtrl+Shift+C', 'comments'), item('专注阅读', 'CmdOrCtrl+Shift+F', 'focus'), item('查看 / 编辑源文', 'CmdOrCtrl+E', 'source'), item('放大文字', 'CmdOrCtrl+=', 'zoom-in'), item('缩小文字', 'CmdOrCtrl+-', 'zoom-out'), item('重置字号', 'CmdOrCtrl+0', 'zoom-reset'), { type: 'separator' }, { role: 'togglefullscreen', label: '进入全屏' }] },
    { label: '窗口', submenu: [{ role: 'minimize', label: '最小化' }, { role: 'zoom', label: '缩放' }, { role: 'front', label: '全部置于前面' }] },
    { label: '帮助', submenu: [item('使用指南', undefined, 'guide'), item('键盘快捷键', 'CmdOrCtrl+/', 'shortcuts'), ...(!app.isPackaged ? [{ role: 'toggleDevTools', label: '开发者工具' }] : [])] },
  ]));
}

function registerIPC() {
  handle('local-links', () => cloudLinks);
  handle('link-local', async (cloudPath, file, version) => {
    if (!cloudOrigin || !/^cloud:[a-f0-9]{32}$/.test(cloudPath)) return false;
    const record = known(file); if (record.readonly) return false;
    const content = new TextDecoder('utf-8', { fatal: true }).decode(await fsp.readFile(file));
    if (hash(content) !== version) return false;
    cloudLinks[cloudPath] = { path: file, version };
    await persistCloudLinks(); return true;
  });
  handle('mirror-local', async (cloudPath, content, expected) => {
    const link = cloudLinks[cloudPath];
    if (!link || link.version !== expected || typeof content !== 'string' || Buffer.byteLength(content) > 20 * 1024 * 1024) return null;
    const record = known(link.path);
    const local = new TextDecoder('utf-8', { fatal: true }).decode(await fsp.readFile(link.path));
    if (hash(local) !== expected) return { conflict: true, content: local, version: expected };
    await fsp.writeFile(link.path, (record.bom ? '\uFEFF' : '') + content, 'utf8');
    link.version = hash(content); record.hash = hash(await fsp.readFile(link.path));
    await persistCloudLinks(); return { version: link.version };
  });
  handle('collect-assets', async file => {
    known(file);
    if (/\.pdf$/i.test(file)) return [];
    const content = await fsp.readFile(file, 'utf8'), root = path.dirname(file);
    const sources = [...content.matchAll(/!\[[^\]]*\]\(\s*<?([^\s)>]+)>?(?:\s+["'][^"']*["'])?\s*\)|<img\b[^>]*\bsrc=["']([^"']+)["']/gi)].map(match => match[1] || match[2]);
    const assets = [], seen = new Set(); let total = 0;
    for (const source of sources) {
      if (/^(?:[a-z][a-z\d+.-]*:|\/\/)/i.test(source)) continue;
      let local; try { local = decodeURIComponent(source.split('#')[0].split('?')[0]); } catch { continue; }
      const target = await fsp.realpath(path.resolve(root, local));
      if (!contained(root, target) || !/\.(png|jpe?g|gif|webp|avif|svg|bmp|ico)$/i.test(target)) throw new Error('图片需位于文档目录或其子目录');
      const relative = path.relative(root, target).split(path.sep).join('/'); if (seen.has(relative)) continue;
      seen.add(relative); const data = await fsp.readFile(target); total += data.length;
      if (total > 20 * 1024 * 1024 || assets.length >= 100) throw new Error('每份文档最多导入 100 张、总计 20 MB 的图片');
      assets.push({ path: relative, data: data.toString('base64') });
    }
    return assets;
  });
  handle('list-documents', async () => {
    const result = [];
    for (const item of Object.values(store.state.catalog)) {
      try { const stat = await fsp.stat(item.path); if (!stat.isFile()) continue;
        result.push({...item,kind:/\.pdf$/i.test(item.name)?'pdf':undefined,version:opened.get(item.path)?.hash||'',modifiedAt:stat.mtimeMs,readonly:/\.pdf$/i.test(item.name),scroll:store.document(item.path).scroll,commentsCount:store.document(item.path).comments.length});
      } catch { /* Missing local files remain in the catalog for reconnection. */ }
    }
    return result;
  });
  handle('bootstrap', () => ({ prefs: store.state.prefs, recents: store.state.recents, session: store.state.session, warning: store.warning, welcomePath: guidePath, dark: nativeTheme.shouldUseDarkColors }));
  handle('open', openDialog);
  handle('open-paths', paths => { if (!Array.isArray(paths)) throw new Error('无效的文件列表'); return readMany(paths); });
  handle('reopen', file => readMany([file]));
  handle('refresh', file => { known(file); return readDocument(file, false); });
  handle('relative', async (from, target) => {
    known(from);
    if (typeof target !== 'string' || /^[a-z][a-z\d+.-]*:/i.test(target)) throw new Error('无效的相对链接');
    const file = path.resolve(path.dirname(from), decodeURIComponent(target.split('#')[0].split('?')[0]));
    return readMany([file]);
  });
  handle('save-document', (file, state) => { known(file); store.updateDocument(file, state); return true; });
  handle('save-prefs', prefs => store.setPrefs(prefs));
  handle('save-session', value => {
    if (!value || !Array.isArray(value.paths)) throw new Error('会话格式无效');
    store.state.session = { paths: value.paths.filter(x => typeof x === 'string' && opened.has(x)).slice(0, 30), active: typeof value.active === 'string' ? value.active : null };
    store.flush(); return true;
  });
  handle('remove-recent', file => { store.state.recents = store.state.recents.filter(x => x.path !== file); store.flush(); return store.state.recents; });
  handle('pin-recent', file => { const item = store.state.recents.find(x => x.path === file); if (item) item.pinned = !item.pinned; store.flush(); return store.state.recents; });
  handle('save', async (file, content, expected) => {
    const record = known(file);
    if (record.readonly) throw new Error('使用指南请通过「另存为」保存副本');
    if (typeof content !== 'string' || Buffer.byteLength(content) > 20 * 1024 * 1024) throw new Error('文档内容过大');
    if (hash(await fsp.readFile(file)) !== expected) throw new Error('文件已在其他应用中修改。请先复制修改内容，再重新载入文件，或选择「另存为」');
    // Reuse the original inode and permissions for external editors and symlinks.
    await fsp.writeFile(file, (record.bom ? '\uFEFF' : '') + content, 'utf8');
    return readDocument(file, false);
  });
  handle('save-as', async (from, content) => {
    known(from);
    if (typeof content !== 'string' || Buffer.byteLength(content) > 20 * 1024 * 1024) throw new Error('文档内容过大');
    const result = await dialog.showSaveDialog(win, { title: '另存为 Markdown', defaultPath: path.basename(from, path.extname(from)) + ' 副本.md', filters });
    if (result.canceled) return null;
    await fsp.writeFile(result.filePath, content, 'utf8');
    const document = await readDocument(result.filePath);
    store.updateDocument(document.path, store.document(from));
    document.state = store.document(document.path);
    return { document, recents: store.state.recents };
  });
  handle('create-document', async title => {
    const value = typeof title === 'string' ? title.trim() : '';
    if (!value || Buffer.byteLength(value) > 240) throw new Error('请输入 1 到 240 字节的文档名称');
    const name = value.replace(/\.(md|markdown|mdown|mkd|txt)$/i, '').trim();
    const clean = name.replace(/[\\/:*?"<>|\u0000-\u001f]/g, '-').replace(/[. ]+$/, '').trim();
    if (!clean) throw new Error('请输入 1 到 240 字节的文档名称');
    const result = await dialog.showSaveDialog(win, {
      title: '新建 Markdown 文档',
      defaultPath: path.join(app.getPath('documents'), clean.slice(0, 120) + '.md'),
      filters: [{ name: 'Markdown', extensions: ['md', 'markdown'] }],
    });
    if (result.canceled) return null;
    const output = /\.(md|markdown|mdown|mkd)$/i.test(result.filePath) ? result.filePath : result.filePath + '.md';
    await fsp.writeFile(output, '# ' + clean + '\n\n', 'utf8');
    const document = await readDocument(output);
    return { document, recents: store.state.recents };
  });
  handle('copy', text => { if (typeof text === 'string') clipboard.writeText(text); return true; });
  handle('window-control', action => {
    if (!win) return false;
    if (action === 'minimize') win.minimize();
    else if (action === 'maximize') { if (win.isMaximized()) win.unmaximize(); else win.maximize(); }
    else if (action === 'close') win.close();
    else throw new Error('不支持的窗口操作');
    return true;
  });
  handle('external', async input => { const url = new URL(input); if (!['https:', 'http:', 'mailto:'].includes(url.protocol)) throw new Error('不支持打开这个链接'); await shell.openExternal(url.href); });
  handle('reveal', file => { known(file); shell.showItemInFolder(file); });
  handle('import-annotations', async file => {
    known(file);
    const result = await dialog.showOpenDialog(win, { title: '导入批注', properties: ['openFile'], filters: [{ name: 'DoraRead 批注', extensions: ['json'] }] });
    if (result.canceled) return null;
    const stat = await fsp.stat(result.filePaths[0]);
    if (stat.size > 8 * 1024 * 1024) throw new Error('批注文件过大');
    const payload = JSON.parse(await fsp.readFile(result.filePaths[0], 'utf8'));
    if (!['doraread-annotations', 'folio-annotations'].includes(payload.format) || payload.version !== 1) throw new Error('这不是 DoraRead 批注文件');
    const currentHash = hash(await fsp.readFile(file));
    if (payload.documentHash !== currentHash) {
      const confirm = await dialog.showMessageBox(win, { type: 'question', message: '文档与导出批注时的内容不同', detail: '将根据引文尝试重新定位。请确认这是对应的文档。', buttons: ['取消', '仍然导入'], defaultId: 0, cancelId: 0 });
      if (confirm.response !== 1) return null;
    }
    const state = mergeAnnotations(store.document(file), payload.state);
    store.updateDocument(file, state); return state;
  });
  handle('export', async payload => {
    const cloudDocument = cloudOrigin && /^cloud:[a-f0-9]{32}$/.test(payload.path);
    const record = cloudDocument ? { hash: payload.documentHash } : known(payload.path);
    if (!['pdf', 'html', 'annotations', 'print'].includes(payload.format)) throw new Error('无效的导出类型');
    const name = cloudDocument ? path.basename(String(payload.name || '文档.md')).slice(0, 250) : payload.path;
    const title = path.basename(name, path.extname(name));
    const ext = { pdf: 'pdf', html: 'html', annotations: 'doraread.json' }[payload.format];
    let output;
    if (ext) {
      const result = await dialog.showSaveDialog(win, { title: '导出文档', defaultPath: title + '.' + ext, filters: [{ name: ext === 'doraread.json' ? 'DoraRead 批注' : ext.toUpperCase(), extensions: [ext] }] });
      if (result.canceled) return null;
      output = result.filePath;
    }
    if (payload.format === 'annotations') {
      await fsp.writeFile(output, JSON.stringify({ format: 'doraread-annotations', version: 1, document: path.basename(name), documentHash: record.hash, exportedAt: new Date().toISOString(), state: cloudDocument ? validateDocument(payload.state) : store.document(payload.path) }, null, 2));
    } else if (!cloudDocument && /\.pdf$/i.test(payload.path) && payload.format === 'pdf') {
      if (path.resolve(output) !== path.resolve(payload.path)) await fsp.copyFile(payload.path, output);
    } else {
      if (typeof payload.html !== 'string' || typeof payload.css !== 'string' || payload.html.length > 40 * 1024 * 1024) throw new Error('导出内容无效');
      const html = `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data: https:; style-src 'unsafe-inline'; font-src data:;"><title>${escapeHTML(title)}</title><style>${payload.css.replace(/<\/style/gi, '<\\/style')}</style><body><article class="markdown-body">${payload.html}</article></body></html>`;
      if (payload.format === 'html') await fsp.writeFile(output, html);
      else {
        const printWindow = new BrowserWindow({ show: false, webPreferences: { sandbox: true, contextIsolation: true, nodeIntegration: false } });
        try {
          await printWindow.loadURL('data:text/html;charset=utf-8,' + encodeURIComponent(html));
          await printWindow.webContents.executeJavaScript('Promise.all([document.fonts.ready,...Array.from(document.images).map(i=>i.complete?Promise.resolve():new Promise(r=>{i.onload=r;i.onerror=r}))]).then(()=>true)');
          if (payload.format === 'pdf') await fsp.writeFile(output, await printWindow.webContents.printToPDF({ printBackground: true, pageSize: 'A4', margins: { top: .6, bottom: .6, left: .6, right: .6 } }));
          else await new Promise((resolve, reject) => printWindow.webContents.print({ silent: false, printBackground: true }, (success, reason) => success ? resolve() : reject(new Error(reason || '打印已取消'))));
        } finally { printWindow.destroy(); }
      }
    }
    return output || 'printed';
  });
  handle('close-ready', () => { closing = true; if (quitRequested) app.quit(); else win.close(); return true; });
}

async function createWindow() {
  win = new BrowserWindow({
    width: 1480, height: 950, minWidth: 920, minHeight: 620, show: false,
    title: 'DoraRead', backgroundColor: '#f7f8f6',
    ...(process.platform === 'darwin' ? { titleBarStyle: 'hiddenInset', trafficLightPosition: { x: 22, y: 23 } } : process.platform === 'win32' ? { frame: false } : {}),
    webPreferences: { preload: path.join(__dirname, 'preload.cjs'), contextIsolation: true, sandbox: true, nodeIntegration: false, spellcheck: false, additionalArguments: cloudOrigin ? ['--doraread-cloud'] : [] },
  });
  win.webContents.setWindowOpenHandler(() => ({ action: 'deny' }));
  win.webContents.on('will-navigate', event => event.preventDefault());
  win.webContents.session.setPermissionRequestHandler((_wc, _permission, callback) => callback(false));
  win.on('close', event => { if (!closing) { event.preventDefault(); send('before-close'); } });
  win.on('closed', () => { win = null; if (!quitRequested) closing = false; });
  win.once('ready-to-show', () => win.show());
  if (cloudOrigin) {
    try { await win.loadURL(cloudOrigin + '/'); }
    catch (error) { win.show(); await dialog.showMessageBox(win, { type: 'error', message: '暂时无法连接云端资料库', detail: '请检查网络后重新打开 DoraRead。文件与评论仍保存在 CVM。', buttons: ['关闭'] }); closing = true; app.quit(); }
  } else if (devURL) await win.loadURL(devURL); else await win.loadFile(path.join(__dirname, '../dist/index.html'));
}

app.on('open-file', (event, file) => { event.preventDefault(); if (win?.webContents.isLoading() === false && store) readMany([file]).then(result => win.webContents.send('files-opened', result)); else pendingFiles.push(file); });
if (!(process.env.DORAREAD_ALLOW_MULTIPLE || process.env.FOLIO_ALLOW_MULTIPLE) && !app.requestSingleInstanceLock()) app.quit();
else {
  app.on('second-instance', (_event, argv) => {
    win?.show(); win?.focus();
    const paths = argv.filter(x => supported(x) && path.isAbsolute(x));
    if (paths.length) readMany(paths).then(result => win?.webContents.send('files-opened', result));
  });
  app.whenReady().then(async () => {
    store = new Store(app.getPath('userData'));
    const userConfig = path.join(app.getPath('userData'), 'cloud.json');
    const configPath = fs.existsSync(userConfig) ? userConfig : app.isPackaged ? path.join(__dirname, 'cloud-default.json') : userConfig;
    if (fs.existsSync(configPath)) {
      const config = JSON.parse(await fsp.readFile(configPath, 'utf8'));
      const endpoint = new URL(config.url);
      if (endpoint.protocol !== 'https:' && !(endpoint.protocol === 'http:' && ['127.0.0.1', 'localhost'].includes(endpoint.hostname))) throw new Error('云端服务必须使用 HTTPS');
      if (endpoint.username || endpoint.password) throw new Error('服务地址不能包含密码');
      cloudOrigin = endpoint.origin;
      for (const [cloudPath, link] of Object.entries(config.localFiles || {})) {
        if (!/^cloud:[a-f0-9]{32}$/.test(cloudPath) || typeof link.path !== 'string' || !/^[a-f0-9]{64}$/.test(link.version)) continue;
        try { const file = await readDocument(link.path, false); if (!file.readonly) cloudLinks[cloudPath] = { path: file.path, version: link.version }; }
        catch { /* Missing local copies remain available from the server. */ }
      }
      const authPath = path.join(app.getPath('userData'), 'cloud-auth.json');
      if (fs.existsSync(authPath)) {
        const auth = JSON.parse(await fsp.readFile(authPath, 'utf8'));
        const { session } = require('electron');
        await session.defaultSession.cookies.set({ url: cloudOrigin, name: 'doraread_session', value: auth.token, httpOnly: true, secure: endpoint.protocol === 'https:', sameSite: 'strict', path: '/', expirationDate: Date.now() / 1000 + 90 * 86400 });
        await session.defaultSession.cookies.flushStore(); await fsp.unlink(authPath);
      }
    }
    protocol.handle('doraread-asset', async request => {
      try {
        const url = new URL(request.url);
        const [, token, ...segments] = url.pathname.split('/');
        const root = assetRoots.get(token);
        if (url.hostname !== 'document' || !root) return new Response('Not found', { status: 404 });
        const file = await fsp.realpath(path.resolve(root, decodeURIComponent(segments.join('/'))));
        const realRoot = await fsp.realpath(root);
        if (!contained(realRoot, file) || !/\.(png|jpe?g|gif|webp|avif|svg|bmp|ico)$/i.test(file)) return new Response('Forbidden', { status: 403 });
        const response = await net.fetch(pathToFileURL(file).href);
        const headers = new Headers(response.headers);
        headers.set('Access-Control-Allow-Origin', '*');
        headers.set('Content-Security-Policy', "default-src 'none'; style-src 'unsafe-inline'; sandbox");
        return new Response(response.body, { status: response.status, headers });
      } catch { return new Response('Not found', { status: 404 }); }
    });
    registerIPC(); makeMenu(); await createWindow();
  });
  // Drain Finder/CLI files through bootstrap so events cannot race renderer initialization.
  app.on('activate', () => { if (!win) createWindow(); });
  app.on('window-all-closed', () => { if (process.platform !== 'darwin') app.quit(); });
  app.on('before-quit', event => { quitRequested = true; if (win && !closing) { event.preventDefault(); send('before-close'); } });
}

// Included in the bootstrap response after startup, including cold Finder opens.
ipcMain.handle('pending-files', event => { trusted(event); return pendingFiles.splice(0).concat(process.argv.filter(x => path.isAbsolute(x) && supported(x))); });
