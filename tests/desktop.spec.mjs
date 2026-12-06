import { test, expect } from '@playwright/test';
import { _electron as electron } from 'playwright';
import { mkdtemp, writeFile, readFile, rm, mkdir, realpath } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
let directory, file, app, page;
const errors = [];
async function launch() {
  app = await electron.launch({ args: [project], env: { ...process.env, DORAREAD_ALLOW_MULTIPLE: '1', DORAREAD_DATA_DIR: path.join(directory, 'data') } });
  page = await app.firstWindow();
  page.on('pageerror', error => errors.push(error.message));
  page.on('console', message => { if (message.type() === 'error' && !message.text().includes('Failed to load resource')) console.log('Renderer:', message.text().slice(0, 700)); });
  await expect(page.locator('.loading-screen')).toHaveCount(0);
  await expect(page.locator('.markdown-body h1')).toBeVisible();
}
async function command(name) { await app.evaluate(({ BrowserWindow }, command) => BrowserWindow.getAllWindows()[0].webContents.send('command', command), name); }
async function nativeOpen(paths) {
  await app.evaluate(({ dialog }, paths) => { dialog.showOpenDialog = async () => ({ canceled: false, filePaths: paths }); }, paths);
  await command('open');
}
async function nativeSave(output) {
  await app.evaluate(({ dialog }, output) => { dialog.showSaveDialog = async () => ({ canceled: false, filePath: output }); }, output);
}
async function selectText(quote) {
  await page.evaluate(quote => {
    const root = document.querySelector('.markdown-body');
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    let node;
    while (node = walker.nextNode()) {
      const start = node.textContent.indexOf(quote);
      if (start !== -1) {
        node.parentElement.scrollIntoView({ block: 'center' });
        const range = document.createRange(); range.setStart(node, start); range.setEnd(node, start + quote.length);
        window.getSelection().removeAllRanges(); window.getSelection().addRange(range); return;
      }
    }
    throw new Error('Selection not found: ' + quote);
  }, quote);
  await expect(page.locator('.selection-toolbar')).toBeVisible();
}

test.describe.serial('DoraRead real desktop workflow', () => {
  test.beforeAll(async () => {
    directory = await realpath(await mkdtemp(path.join(tmpdir(), 'doraread-desktop-')));
    file = path.join(directory, '阅读测试.md');
    const markdown = '# 一份值得细读的文档\n\n这是文档的开场。\n\n## 阅读与评论\n\n这一段文字值得留下思考。后面还有新的内容。\n\n第二段有 **加粗** 和 `inline code`。\n\n## 代码与公式\n\n```typescript\nconst reading = "slow";\nconsole.log(reading);\n```\n\n| 项目 | 结果 |\n| --- | --- |\n| 表格 | 正常 |\n\n公式 $E=mc^2$。\n\n```mermaid\nflowchart LR\nA[阅读] --> B[思考]\n```\n\n![本地图片](./picture.svg)\n\n[下一份文档](./第二份.md)\n\n<script>window.DORAREAD_XSS = true</script><img src=x onerror="window.DORAREAD_XSS=true">\n\n' + Array.from({ length: 30 }, (_, i) => `## 第 ${i + 1} 节\n\n这里是一段用于检验阅读位置恢复的文字。慢慢阅读，细细思考。\n\n`).join('');
    await writeFile(file, markdown);
    await writeFile(path.join(directory, '第二份.md'), '# 第二份文档\n\n这是相对链接打开的文档。');
    await writeFile(path.join(directory, 'picture.svg'), '<svg xmlns="http://www.w3.org/2000/svg" width="200" height="60"><rect width="200" height="60" fill="#cbdabb"/></svg>');
    await launch();
  });
  test.afterAll(async () => { if (app) await app.close(); if (directory) await rm(directory, { recursive: true, force: true }); });

  test('opens files through the native file action and renders full Markdown safely', async () => {
    await nativeOpen([file]);
    await expect(page.locator('.markdown-body h1')).toHaveText('一份值得细读的文档');
    await expect(page.locator('.outline-item')).toHaveCount(33);
    await expect(page.locator('.markdown-body table')).toHaveCount(1);
    await expect(page.locator('.katex')).toHaveCount(1);
    await expect(page.locator('.code-block .hljs-keyword')).toHaveCount(1);
    await expect(page.locator('.mermaid-source svg')).toHaveCount(1);
    await expect.poll(() => page.locator('.markdown-body img[alt="本地图片"]').evaluate(img => img.complete && img.naturalWidth)).toBe(200);
    expect(await page.evaluate(() => window.DORAREAD_XSS)).toBeUndefined();
    expect(await page.locator('.markdown-body').evaluate(root => !!root.querySelector('script,[onerror]'))).toBe(false);
    await expect(page.locator('.recent-file-main', { hasText: '阅读测试' })).toBeVisible();
    expect(await page.evaluate(() => typeof window.require)).toBe('undefined');
  });

  test('creates a selection comment, reply, bookmark, and resolves then reopens the discussion', async () => {
    await selectText('这一段文字值得留下思考');
    await page.locator('.selection-toolbar').getByRole('button', { name: '评论' }).click();
    await expect(page.getByRole('textbox', { name: '评论内容' })).toBeFocused();
    await page.getByRole('textbox', { name: '评论内容' }).fill('给这句话补充一份具体的例子。');
    await page.getByRole('button', { name: '发布', exact: true }).click();
    await expect(page.locator('.thread-message')).toHaveCount(1);
    await expect(page.locator('.annotation-marker')).toHaveCount(1);
    await page.getByRole('textbox', { name: '回复评论（支持 Markdown）', exact: true }).fill('同意，可以在下一版文档加入。');
    await page.getByRole('button', { name: '发送回复' }).click();
    await expect(page.locator('.thread-message')).toHaveCount(2);
    await page.getByRole('button', { name: '标记解决' }).click();
    await page.locator('.comment-filter-tabs').getByRole('button', { name: /已解决/ }).click();
    await expect(page.getByText('这段讨论已解决')).toBeVisible();
    await page.getByRole('button', { name: '重新打开', exact: true }).click();
    await page.locator('.comment-filter-tabs').getByRole('button', { name: /进行中/ }).click();
    await expect(page.locator('.thread-message')).toHaveCount(2);
    await selectText('第二段有');
    await page.locator('.selection-toolbar').getByRole('button', { name: '添加书签' }).click();
    await page.locator('.sidebar-section-tabs').getByRole('button', { name: /书签/ }).click();
    await expect(page.locator('.saved-bookmark')).toHaveCount(1);
    await expect.poll(async () => JSON.parse(await readFile(path.join(directory, 'data/library.json'), 'utf8')).docs[file].comments[0].messages.length).toBe(2);
  });

  test('finds text, follows relative links, and switches appearance', async () => {
    await command('find');
    await page.getByRole('textbox', { name: '在正文中查找' }).fill('慢慢阅读');
    await expect(page.locator('.match-count')).toHaveText('1 / 30');
    await page.getByRole('button', { name: '下一个匹配项' }).click();
    await expect(page.locator('.match-count')).toHaveText('2 / 30');
    await page.getByRole('button', { name: '关闭查找' }).click();
    await page.locator('.markdown-body a', { hasText: '下一份文档' }).click();
    await expect(page.locator('.markdown-body h1')).toHaveText('第二份文档');
    await page.getByRole('tab', { name: '阅读测试.md' }).click();
    await command('settings');
    await page.getByRole('button', { name: '夜读', exact: true }).click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await page.getByRole('textbox', { name: '评论署名' }).fill('阅读者');
    await page.getByRole('dialog').getByRole('button', { name: '关闭', exact: true }).click();
  });

  test('exports real PDF, HTML, and portable annotations, and imports idempotently', async () => {
    const pdf = path.join(directory, 'output.pdf'), html = path.join(directory, 'output.html'), notes = path.join(directory, 'notes.doraread.json');
    await nativeSave(pdf); await command('export-pdf');
    await expect.poll(async () => { try { return (await readFile(pdf)).subarray(0, 5).toString(); } catch { return ''; } }).toBe('%PDF-');
    await nativeSave(html); await command('export-html');
    await expect.poll(async () => { try { return (await readFile(html, 'utf8')).includes('data:image/svg+xml'); } catch { return false; } }).toBe(true);
    const exported = await readFile(html, 'utf8');
    expect(exported).toContain('<math'); expect(exported).toContain('<svg'); expect(exported).not.toContain('data-copy-code');
    await nativeSave(notes); await command('export-annotations');
    await expect.poll(async () => { try { return JSON.parse(await readFile(notes, 'utf8')).state.comments[0].messages.length; } catch { return 0; } }).toBe(2);
    await app.evaluate(({ dialog }, file) => { dialog.showOpenDialog = async () => ({ canceled: false, filePaths: [file] }); }, notes);
    await command('import-annotations');
    await expect(page.getByText('批注已导入', { exact: true })).toBeVisible();
    await expect(page.locator('.comment-card')).toHaveCount(1);
  });

  test('handles source edits and external conflicts without overwriting changes', async () => {
    await command('source');
    const editor = page.getByRole('textbox', { name: 'Markdown 源文', exact: true });
    const original = await editor.inputValue();
    await editor.fill(original.replace('一份值得细读的文档', '已保存的文档'));
    await command('save');
    await expect.poll(async () => (await readFile(file, 'utf8')).startsWith('# 已保存的文档')).toBe(true);
    await editor.fill(original.replace('一份值得细读的文档', '尚未保存的草稿'));
    await writeFile(file, original.replace('一份值得细读的文档', '外部编辑的文档'));
    await expect(page.locator('.external-change')).toBeVisible();
    await command('save');
    await expect(page.getByText(/文件已在其他应用中修改/)).toBeVisible();
    expect((await readFile(file, 'utf8')).startsWith('# 外部编辑的文档')).toBe(true);
    await page.getByRole('button', { name: '重新载入', exact: true }).click();
    await expect(page.getByRole('dialog', { name: '保存源文修改？' })).toBeVisible();
    await page.getByRole('button', { name: '放弃源文修改' }).click();
    await expect(editor).toHaveValue(/外部编辑的文档/);
    await command('source');
    await expect(page.locator('.markdown-body h1')).toHaveText('外部编辑的文档');
    expect(await page.locator('.annotation-marker').count()).toBe(1);
  });

  test('restores annotations, bookmarks, settings, tabs and scroll after restarting the app', async () => {
    await page.locator('.reader-scroller').evaluate(el => { el.scrollTop = (el.scrollHeight - el.clientHeight) * .6; });
    await expect.poll(async () => JSON.parse(await readFile(path.join(directory, 'data/library.json'), 'utf8')).docs[file].scroll).toBeGreaterThan(.58);
    await app.close(); app = null;
    await launch();
    await expect(page.locator('.markdown-body h1')).toHaveText('外部编辑的文档');
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(page.getByRole('tab')).toHaveCount(3);
    await expect(page.locator('.thread-message')).toHaveCount(2);
    await page.locator('.sidebar-section-tabs').getByRole('button', { name: /书签/ }).click();
    await expect(page.locator('.saved-bookmark')).toHaveCount(1);
    await expect.poll(() => page.locator('.reader-scroller').evaluate(el => el.scrollTop / (el.scrollHeight - el.clientHeight))).toBeGreaterThan(.55);
    expect(errors).toEqual([]);
  });

  test('keeps comments when referenced text disappears and blocks asset traversal', async () => {
    const original = await readFile(file, 'utf8');
    await writeFile(file, original.replace('这一段文字值得留下思考', '这段原文已经重新编写'));
    await expect(page.getByText('原文已变动，暂时无法定位引文')).toBeVisible();
    await expect(page.locator('.thread-message')).toHaveCount(2);
    const traversalStatus = await page.evaluate(async () => {
      const image = document.querySelector('img[alt="本地图片"]');
      const base = image.src.replace(/picture.svg$/, '');
      return (await fetch(base + encodeURIComponent('../private.svg'))).status;
    });
    expect([403, 404]).toContain(traversalStatus);
  });
});
