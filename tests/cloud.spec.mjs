import { test, expect } from '@playwright/test';
import { chromium, _electron as electron } from 'playwright';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, writeFile, readFile, mkdir, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { DatabaseSync } from 'node:sqlite';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const origin = 'http://127.0.0.1:4388';
let directory, server, browser, context, page, desktop, appPage;
const errors = [];
function startServer() {
  server = spawn(path.join(project, 'deploy/doraread-server-local'), ['-data', path.join(directory, 'data'), '-origin', origin, '-listen', '127.0.0.1:4388', '-static', path.join(project, 'dist'), '-examples', path.join(project, 'examples')], { stdio: ['ignore', 'ignore', 'pipe'] });
}
async function ready() { await expect.poll(async () => { try { return (await fetch(origin + '/api/health')).status; } catch { return 0; } }).toBe(200); }
async function select(target, quote) {
  await target.evaluate(quote => {
    const root = document.querySelector('.markdown-body'), walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT); let node;
    while (node = walker.nextNode()) { const index = node.textContent.indexOf(quote); if (index >= 0) { node.parentElement.scrollIntoView({ block: 'center' }); const range = document.createRange(); range.setStart(node, index); range.setEnd(node, index + quote.length); window.getSelection().removeAllRanges(); window.getSelection().addRange(range); return; } }
    throw new Error('quote missing');
  }, quote);
  await target.locator('.selection-toolbar').getByRole('button', { name: '评论' }).click();
}
async function desktopCommand(command) { await desktop.evaluate(({ BrowserWindow }, value) => BrowserWindow.getAllWindows()[0].webContents.send('command', value), command); }

test.describe.serial('Web and desktop share the CVM library', () => {
  test.beforeAll(async () => {
    directory = await mkdtemp(path.join(tmpdir(), 'doraread-cloud-'));
    const initialized = spawnSync(path.join(project, 'deploy/doraread-server-local'), ['-data', path.join(directory, 'data'), '-init'], { input: JSON.stringify({ username: 'reader', password: 'a-long-test-password-for-doraread' }), encoding: 'utf8' });
    expect(initialized.status).toBe(0); startServer(); await ready();
    browser = await chromium.launch({ channel: 'chrome', headless: true }); context = await browser.newContext({ viewport: { width: 1480, height: 950 } }); page = await context.newPage(); page.on('pageerror', error => errors.push(error.message));
  });
  test.afterAll(async () => {
    if (desktop) await desktop.close(); if (browser) await browser.close();
    if (server && server.exitCode === null) { const exited = new Promise(resolve => server.once('exit', resolve)); server.kill(); await exited; }
    if (directory) await rm(directory, { recursive: true, force: true });
  });

  test('requires login and imports a local Markdown into the server with a comment', async () => {
    await page.goto(origin); await expect(page.getByRole('button', { name: '进入阅读空间' })).toBeVisible();
    await page.locator('input[name=username]').fill('reader'); await page.locator('input[name=password]').fill('a-long-test-password-for-doraread'); await page.getByRole('button', { name: '进入阅读空间' }).click();
    await expect(page.locator('.markdown-body h1')).toHaveText('阅读，是与文字的对话');
    const file = path.join(directory, '云端资料.md'); await writeFile(file, '# 云端资料\n\n文件与评论都要在两端同步。\n\n## 内容\n\n值得留下书签。');
    const chooser = page.waitForEvent('filechooser'); await page.getByRole('button', { name: '打开 Markdown / PDF ⌘ O' }).click(); await (await chooser).setFiles(file);
    await expect(page.locator('.markdown-body h1')).toHaveText('云端资料');
    await select(page, '文件与评论都要在两端同步'); await page.getByRole('textbox', { name: '评论内容' }).fill('来自 Web 的评论。'); await page.getByRole('button', { name: '发布', exact: true }).click();
    await expect(page.locator('.thread-message')).toHaveCount(1);
    await expect(page.getByText('云端已保存', { exact: true })).toBeVisible();
  });

  test('desktop pulls the same file and comments and pushes replies and file edits back to Web', async () => {
    const nativeData = path.join(directory, 'desktop'); await mkdir(nativeData);
    await writeFile(path.join(nativeData, 'cloud.json'), JSON.stringify({ url: origin }));
    const cookie = (await context.cookies()).find(cookie => cookie.name === 'doraread_session');
    await writeFile(path.join(nativeData, 'cloud-auth.json'), JSON.stringify({ token: cookie.value }));
    desktop = await electron.launch({ args: [project], env: { ...process.env, DORAREAD_ALLOW_MULTIPLE: '1', DORAREAD_DATA_DIR: nativeData } }); appPage = await desktop.firstWindow(); appPage.on('pageerror', error => errors.push(error.message));
    await expect(appPage.locator('.markdown-body h1')).toHaveText('云端资料'); await expect(appPage.locator('.thread-message')).toHaveCount(1);
    await appPage.locator('.comment-quote').click(); await appPage.getByRole('textbox', { name: '回复评论（支持 Markdown）', exact: true }).fill('来自桌面 App 的回复。'); await appPage.getByRole('button', { name: '发送回复' }).click();
    await expect(page.locator('.thread-message')).toHaveCount(2);
    await desktopCommand('source'); const editor = appPage.getByRole('textbox', { name: 'Markdown 源文', exact: true }); await editor.fill((await editor.inputValue()).replace('# 云端资料', '# 桌面修改后的资料')); await desktopCommand('save'); await desktopCommand('source');
    await expect(page.locator('.markdown-body h1')).toHaveText('桌面修改后的资料');
    await page.getByRole('button', { name: '源文视图' }).click(); const webEditor = page.getByRole('textbox', { name: 'Markdown 源文', exact: true }); await webEditor.fill((await webEditor.inputValue()) + '\n\nWeb 端补充的内容。'); await page.locator('.source-heading').getByRole('button', { name: '保存', exact: true }).click(); await page.getByRole('button', { name: '阅读视图' }).click();
    await expect(appPage.locator('.reader-container .markdown-body')).toContainText('Web 端补充的内容。');
  });

  test('preserves an unsaved draft when the other client changes the file', async () => {
    await page.getByRole('button', { name: '源文视图' }).click(); const editor = page.getByRole('textbox', { name: 'Markdown 源文', exact: true }); await editor.fill((await editor.inputValue()) + '\n\n尚未保存的 Web 草稿。');
    await desktopCommand('source'); const nativeEditor = appPage.getByRole('textbox', { name: 'Markdown 源文', exact: true }); await nativeEditor.fill((await nativeEditor.inputValue()) + '\n\n桌面已保存的新版本。'); await desktopCommand('save'); await desktopCommand('source');
    await expect(page.locator('.external-change')).toBeVisible(); await page.locator('.source-heading').getByRole('button', { name: '保存', exact: true }).click();
    await expect(page.getByText(/文件已在另一端修改/)).toBeVisible(); await expect(editor).toHaveValue(/尚未保存的 Web 草稿/);
    await page.getByRole('button', { name: '重新载入', exact: true }).click(); await page.getByRole('button', { name: '放弃源文修改' }).click(); await page.getByRole('button', { name: '阅读视图' }).click(); await expect(page.locator('.reader-container .markdown-body')).toContainText('桌面已保存的新版本。');
  });

  test('server restart retains both file changes and discussion data', async () => {
    const exited = new Promise(resolve => server.once('exit', resolve)); server.kill(); await exited; startServer(); await ready(); await page.reload();
    await expect(page.locator('.markdown-body h1')).toHaveText('桌面修改后的资料'); await expect(page.locator('.thread-message')).toHaveCount(2); await expect(page.locator('.reader-container .markdown-body')).toContainText('桌面已保存的新版本。');
    expect(errors).toEqual([]);
    const database = new DatabaseSync(path.join(directory, 'data/doraread.db'), { readOnly: true });
    try {
      const docs = database.prepare('SELECT metadata FROM documents').all().map(row => JSON.parse(row.metadata));
      const doc = docs.find(doc => doc.name === '云端资料.md'); expect(doc.state.comments[0].messages).toHaveLength(2);
      const body = database.prepare('SELECT content FROM document_versions WHERE document_id=? AND version=?').get(doc.id, doc.version);
      expect(Buffer.from(body.content).toString('utf8')).toContain('桌面已保存的新版本。');
    } finally { database.close(); }
    await page.screenshot({ path: test.info().outputPath('doraread-cloud.png'), animations: 'disabled' });
  });

  test('retains an unsent comment locally and synchronizes it after reconnecting and reloading', async () => {
    await context.setOffline(true);
    await select(page, '值得留下书签');
    await page.getByRole('textbox', { name: '评论内容' }).fill('断网期间也不能丢失的评论。');
    await page.getByRole('button', { name: '发布', exact: true }).click();
    await expect(page.locator('.thread-message')).toHaveCount(3);
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('doraread-unsent-comments') || '[]').length)).toBe(1);
    await context.setOffline(false);
    page.once('dialog', dialog => dialog.accept());
    await page.reload();
    await expect(page.locator('.thread-message')).toHaveCount(3);
    await expect(appPage.locator('.thread-message')).toHaveCount(3);
    await expect.poll(() => page.evaluate(() => JSON.parse(localStorage.getItem('doraread-unsent-comments') || '[]').length)).toBe(0);
  });

  test('imports desktop files with images and synchronizes external edits and cloud edits with the local copy', async () => {
    const file = path.join(directory, '桌面导入.md');
    await writeFile(file, '# 桌面导入\n\n![配图](./local.svg)\n\n保留本地文件关联。');
    await writeFile(path.join(directory, 'local.svg'), await readFile(path.join(project, 'examples/doraread-mark.svg')));
    await desktop.evaluate(({ dialog }, file) => { dialog.showOpenDialog = async () => ({ canceled: false, filePaths: [file] }); }, file);
    await desktopCommand('open');
    await expect(appPage.locator('.markdown-body h1')).toHaveText('桌面导入');
    await expect.poll(() => appPage.locator('.markdown-body img').evaluate(img => img.complete && img.naturalWidth)).toBe(680);
    await expect(page.locator('.recent-file-main', { hasText: '桌面导入' })).toBeVisible(); await page.locator('.recent-file-main', { hasText: '桌面导入' }).click();
    await expect(page.locator('.markdown-body h1')).toHaveText('桌面导入');
    await writeFile(file, '# 外部编辑后的文件\n\n![配图](./local.svg)\n\n本地编辑器保存的内容。');
    await expect(page.locator('.markdown-body h1')).toHaveText('外部编辑后的文件');
    await expect(appPage.locator('.markdown-body h1')).toHaveText('外部编辑后的文件');
    await page.getByRole('button', { name: '源文视图' }).click(); const editor = page.getByRole('textbox', { name: 'Markdown 源文', exact: true });
    await editor.fill((await editor.inputValue()) + '\n\nWeb 修改也回写到本地关联文件。'); await page.locator('.source-heading').getByRole('button', { name: '保存', exact: true }).click(); await page.getByRole('button', { name: '阅读视图' }).click();
    await expect.poll(async () => (await readFile(file, 'utf8')).includes('Web 修改也回写到本地关联文件。')).toBe(true);
  });
});
