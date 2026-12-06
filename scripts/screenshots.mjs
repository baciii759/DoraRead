import { _electron as electron } from 'playwright';
import { mkdtemp, mkdir, rm } from 'node:fs/promises';
import path from 'node:path';
import os from 'node:os';
import { fileURLToPath } from 'node:url';
const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const data = await mkdtemp(path.join(os.tmpdir(), 'doraread-preview-'));
const output = path.join(project, 'docs', 'screenshots');
await mkdir(output, { recursive: true });
const app = await electron.launch({ args: [project], env: { ...process.env, DORAREAD_ALLOW_MULTIPLE: '1', DORAREAD_DATA_DIR: data } });
try {
  const page = await app.firstWindow();
  await page.locator('.markdown-body h1').waitFor();
  await page.locator('.loading-screen').waitFor({ state: 'detached' });
  const quote = '不必急着读完。在让你停下来的地方，留下一点思考。';
  await page.evaluate(quote => {
    const root = document.querySelector('.markdown-body');
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    let node;
    while (node = walker.nextNode()) {
      const start = node.textContent.indexOf(quote);
      if (start >= 0) { const range = document.createRange(); range.setStart(node, start); range.setEnd(node, start + quote.length); const selection = window.getSelection(); selection.removeAllRanges(); selection.addRange(range); return; }
    }
    throw new Error('Preview quote missing');
  }, quote);
  await page.locator('.selection-toolbar').getByRole('button', { name: '评论' }).click();
  await page.getByRole('textbox', { name: '评论内容' }).fill('给自己留出消化内容的时间。在有共鸣的地方停下来，记录此刻的理解。');
  await page.getByRole('button', { name: '发布', exact: true }).click();
  await page.getByRole('textbox', { name: '回复评论', exact: true }).fill('也可以把这段加入书签，下一次回来重读。');
  await page.getByRole('button', { name: '发送回复' }).click();
  await page.locator('.reader-scroller').evaluate(el => { el.scrollTop = 0; });
  await page.locator('.toast').waitFor({ state: 'detached' });
  await page.screenshot({ path: path.join(output, 'doraread-light.png'), animations: 'disabled' });
  await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].webContents.send('command', 'settings'));
  await page.getByRole('button', { name: '夜读', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: '关闭', exact: true }).click();
  await page.screenshot({ path: path.join(output, 'doraread-dark.png'), animations: 'disabled' });
  await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].webContents.send('command', 'settings'));
  await page.getByRole('button', { name: '暖纸', exact: true }).click();
  await page.screenshot({ path: path.join(output, 'doraread-settings.png'), animations: 'disabled' });
  await page.getByRole('dialog').getByRole('button', { name: '关闭', exact: true }).click();
  await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].webContents.send('command', 'focus'));
  await page.screenshot({ path: path.join(output, 'doraread-focus.png'), animations: 'disabled' });
  console.log(output);
} finally { await app.close(); await rm(data, { recursive: true, force: true }); }
