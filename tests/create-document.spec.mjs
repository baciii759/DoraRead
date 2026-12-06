import { test, expect } from '@playwright/test';
import { chromium, _electron as electron } from 'playwright';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const serverBinary = path.join(project, `deploy/doraread-server-local${process.platform === 'win32' ? '.exe' : ''}`);

test.describe.serial('Create a Markdown document from the library', () => {
  const origin = 'http://127.0.0.1:4407';
  let directory, server, browser, page;
  const errors = [];

  test.beforeAll(async () => {
    directory = await mkdtemp(path.join(tmpdir(), 'doraread-create-'));
    const initialized = spawnSync(serverBinary, ['-data', path.join(directory, 'data'), '-init'], {
      input: JSON.stringify({ username: 'reader', password: 'create-document-password' }),
      encoding: 'utf8',
    });
    expect(initialized.status).toBe(0);
    server = spawn(serverBinary, ['-data', path.join(directory, 'data'), '-origin', origin, '-listen', '127.0.0.1:4407', '-static', path.join(project, 'dist'), '-examples', path.join(project, 'examples')], { stdio: 'ignore' });
    await expect.poll(async () => { try { return (await fetch(origin + '/api/health')).status; } catch { return 0; } }).toBe(200);
    browser = await chromium.launch({ channel: 'chrome', headless: true });
    page = await browser.newPage({ viewport: { width: 1480, height: 950 } });
    page.on('pageerror', error => errors.push(error.message));
    await page.goto(origin);
    await page.locator('input[name=username]').fill('reader');
    await page.locator('input[name=password]').fill('create-document-password');
    await page.getByRole('button', { name: '进入阅读空间' }).click();
    await expect(page.locator('.markdown-body h1')).toBeVisible();
  });

  test.afterAll(async () => {
    if (browser) await browser.close();
    if (server?.exitCode === null) {
      const exited = new Promise(resolve => server.once('exit', resolve));
      server.kill();
      await exited;
    }
    if (directory) await rm(directory, { recursive: true, force: true });
  });

  test('creates, opens and saves a named document', async () => {
    await page.getByRole('button', { name: '查看所有文档', exact: true }).click();
    await page.locator('.library-view-heading').getByRole('button', { name: '新建文档', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: '新建文档', exact: true });
    await dialog.getByRole('textbox', { name: '文档名称', exact: true }).fill('手动新建验证');
    await dialog.getByRole('button', { name: '创建文档', exact: true }).click();
    const editor = page.getByRole('textbox', { name: 'Markdown 源文', exact: true });
    await expect(editor).toBeVisible();
    await expect(editor).toHaveValue('# 手动新建验证\n\n');
    await editor.fill('# 手动新建验证\n\n这是通过界面创建的文档。\n');
    await page.locator('.source-heading').getByRole('button', { name: '保存', exact: true }).click();
    await expect(page.getByText('云端已保存', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: '查看所有文档', exact: true }).click();
    await page.getByRole('button', { name: '阅读 手动新建验证.md', exact: true }).click();
    await expect(page.locator('.markdown-body h1')).toHaveText('手动新建验证');
    await expect(page.locator('.reading-paper')).toContainText('这是通过界面创建的文档。');
    expect(errors).toEqual([]);
  });
});

test.describe.serial('Windows desktop client', () => {
  test.skip(process.platform !== 'win32', 'Windows desktop packaging is only available on Windows.');
  let directory, app, page;
  const errors = [];

  test.beforeAll(async () => {
    directory = await mkdtemp(path.join(tmpdir(), 'doraread-windows-'));
    app = await electron.launch({ args: [project], env: { ...process.env, DORAREAD_ALLOW_MULTIPLE: '1', DORAREAD_DATA_DIR: path.join(directory, 'data') } });
    page = await app.firstWindow();
    page.on('pageerror', error => errors.push(error.message));
    await expect(page.locator('.loading-screen')).toHaveCount(0);
    await expect(page.locator('.markdown-body h1')).toBeVisible();
  });

  test.afterAll(async () => {
    if (app) {
      const exited = new Promise(resolve => app.process().once('exit', resolve));
      try { await app.evaluate(({ app: electronApp }) => electronApp.exit(0)); } catch { /* The process may close before the evaluation returns. */ }
      await Promise.race([exited, new Promise(resolve => setTimeout(resolve, 5000))]);
    }
    if (directory) await rm(directory, { recursive: true, force: true });
  });

  test('uses native window controls and creates a local Markdown file with Ctrl+N', async ({}, info) => {
    await expect(page.locator('.window-controls')).toBeVisible();
    await page.locator('.window-controls').getByRole('button', { name: '最大化或还原', exact: true }).click();
    await expect.poll(() => app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].isMaximized())).toBe(true);
    await page.locator('.window-controls').getByRole('button', { name: '最大化或还原', exact: true }).click();
    await expect.poll(() => app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].isMaximized())).toBe(false);

    const file = path.join(directory, '桌面新建文档.md');
    await app.evaluate(({ dialog }, output) => { dialog.showSaveDialog = async () => ({ canceled: false, filePath: output }); }, file);
    await page.keyboard.press('Control+N');
    const dialog = page.getByRole('dialog', { name: '新建文档', exact: true });
    await expect(dialog).toBeVisible();
    await dialog.getByRole('textbox', { name: '文档名称', exact: true }).fill('桌面新建文档.md');
    await dialog.getByRole('button', { name: '创建文档', exact: true }).click();
    const editor = page.getByRole('textbox', { name: 'Markdown 源文', exact: true });
    await expect(editor).toHaveValue('# 桌面新建文档\n\n');
    expect(await readFile(file, 'utf8')).toBe('# 桌面新建文档\n\n');
    await editor.fill('# 桌面新建文档\n\nWindows 客户端草稿。\n');
    await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].webContents.send('command', 'save'));
    await expect.poll(() => readFile(file, 'utf8')).toContain('Windows 客户端草稿。');
    await page.screenshot({ path: info.outputPath('windows-create-document.png'), animations: 'disabled' });
    expect(errors).toEqual([]);
  });
});
