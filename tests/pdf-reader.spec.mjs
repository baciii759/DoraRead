import { test, expect } from '@playwright/test';
import { chromium, webkit, devices } from 'playwright';
import { webkit as compatibleWebkit } from 'playwright-webkit-legacy';
import { createServer } from 'node:http';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir, release } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { testPDF } from './fixtures/pdf.mjs';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..'), origin = 'http://127.0.0.1:4404';
for (const engine of ['Chrome desktop', 'WebKit mobile']) test.describe.serial(`PDF reading with ${engine}`, () => {
  let directory, service, upstream, browser, context, page, doc;
  const errors = [], requests = [];
  async function api(url, method = 'GET', data) { const response = await page.request.fetch(origin + url, { method, data, headers: { 'X-DoraRead-Request': '1' } }); expect(response.ok()).toBe(true); return response.json(); }
  async function library() { if (engine.includes('mobile')) await page.locator('.mobile-navigation').getByRole('button', { name: '书库', exact: true }).click(); }
  test.beforeAll(async () => {
    directory = await mkdtemp(path.join(tmpdir(), 'doraread-pdf-'));
    upstream = createServer(async (req, res) => {
      res.setHeader('Content-Type', 'application/json');
      if (req.url === '/api/models') { res.end(JSON.stringify({ models: ['fixture'], default_model: 'fixture', model_details: { fixture: { context_window: 128000 } } })); return; }
      let raw = ''; for await (const data of req) raw += data; const body = JSON.parse(raw); requests.push(body);
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      const text = body.format?.name === 'agent_route' ? JSON.stringify({ action: 'answer' }) : '针对 PDF 所选文字的回答。';
      res.end('event: delta\ndata: ' + JSON.stringify({ text }) + '\n\nevent: done\ndata: {}\n\n');
    }); await new Promise(resolve => upstream.listen(0, '127.0.0.1', resolve));
    const file = path.join(project, 'deploy/doraread-server-local');
    const initialized = spawnSync(file, ['-data', directory, '-init'], { input: JSON.stringify({ username: 'reader', password: 'pdf-test-password-only' }), encoding: 'utf8' }); expect(initialized.status).toBe(0);
    service = spawn(file, ['-data', directory, '-origin', origin, '-listen', '127.0.0.1:4404', '-static', path.join(project, 'dist'), '-examples', path.join(project, 'examples')], { env: { ...process.env, DORAEVAL_BASE_URL: '', DORAREAD_AI_BRIDGE: 'http://127.0.0.1:' + upstream.address().port }, stdio: 'ignore' });
    await expect.poll(async () => { try { return (await fetch(origin + '/api/health')).status; } catch { return 0; } }).toBe(200);
    const frozen = process.platform === 'darwin' && Number(release().split('.')[0]) <= 23;
    browser = engine.includes('Chrome') ? await chromium.launch({ channel: 'chrome', headless: true }) : frozen ? await compatibleWebkit.launch({ executablePath: webkit.executablePath(), headless: true }) : await webkit.launch({ headless: true });
    context = await browser.newContext(engine.includes('mobile') ? { ...devices['iPhone 13'], viewport: { width: 390, height: 844 } } : { viewport: { width: 1480, height: 950 } });
    page = await context.newPage(); page.on('pageerror', error => errors.push(error.message)); if (frozen && engine.includes('WebKit')) Object.defineProperty(Object.getPrototypeOf(page.locator('body')), '_apiName', { value: 'Locator' });
    await page.goto(origin); await page.locator('input[name=username]').fill('reader'); await page.locator('input[name=password]').fill('pdf-test-password-only'); await page.getByRole('button', { name: '进入阅读空间' }).click(); await expect(page.locator('.markdown-body h1')).toBeVisible();
  });
  test.afterAll(async () => { if (browser) await browser.close(); if (service?.exitCode === null) { const done = new Promise(resolve => service.once('exit', resolve)); service.kill(); await done; } if (upstream) await new Promise(resolve => { upstream.close(resolve); upstream.closeAllConnections(); }); if (directory) await rm(directory, { recursive: true, force: true }); });
  test('imports, renders and searches PDF text with original binary stored in the cloud', async () => {
    await library(); const chooser = page.waitForEvent('filechooser'); await page.locator('.open-file-button').click(); await (await chooser).setFiles({ name: 'PDF 阅读验证.pdf', mimeType: 'application/pdf', buffer: testPDF() });
    await expect(page.locator('.pdf-toolbar')).toBeVisible(); await expect(page.locator('.pdf-page-slot')).toHaveCount(3);
    await expect(page.locator('.pdf-text-layer').first()).toContainText('中文解析验证');
    await expect.poll(() => page.locator('.pdf-page canvas').first().evaluate(canvas => canvas.width)).toBeGreaterThan(100);
    doc = (await api('/api/documents')).documents.find(item => item.name === 'PDF 阅读验证.pdf'); expect(doc.kind).toBe('pdf');
    const original = await page.request.get(origin + '/api/documents/' + doc.path.slice(6) + '/pdf'); expect((await original.body()).equals(testPDF())).toBe(true);
    await page.keyboard.press('ControlOrMeta+f'); await page.getByRole('textbox', { name: '在正文中查找' }).fill('中文解析验证'); await expect(page.locator('.match-count')).toHaveText('1 / 3'); await expect(page.locator('.pdf-text-decoration.is-search-active')).toBeVisible();
    await page.getByRole('button', { name: '关闭查找', exact: true }).click();
  });
  test('navigates, zooms, rotates and restores the saved page', async () => {
    await page.getByRole('button', { name: '下一页', exact: true }).click(); await expect(page.getByRole('textbox', { name: 'PDF 页码' })).toHaveValue('2');
    await page.getByRole('combobox', { name: 'PDF 缩放' }).selectOption('1.25'); await page.getByRole('button', { name: '旋转 PDF', exact: true }).click();
    await expect.poll(async () => (await api('/api/documents/' + doc.path.slice(6))).state.pdf?.rotation).toBe(90);
    await page.reload(); await expect(page.getByRole('textbox', { name: 'PDF 页码' })).toHaveValue('2'); await expect(page.getByRole('combobox', { name: 'PDF 缩放' })).toHaveValue('1.25');
    await page.getByRole('button', { name: '旋转 PDF', exact: true }).click(); await page.getByRole('button', { name: '旋转 PDF', exact: true }).click(); await page.getByRole('button', { name: '旋转 PDF', exact: true }).click(); await page.getByRole('combobox', { name: 'PDF 缩放' }).selectOption('fit-width');
  });
  test('quotes PDF text into comments and AI and creates an editable Markdown draft', async ({}, info) => {
    await expect(page.locator('.pdf-text-layer').filter({hasText:'中文解析验证'}).first()).toBeVisible();
    await page.evaluate(() => {
      const span = [...document.querySelectorAll('.pdf-text-layer span')].find(item => item.textContent.includes('中文解析验证')); span.scrollIntoView({ block: 'center' });
      const range = document.createRange(); range.selectNodeContents(span); const selection = window.getSelection(); selection.removeAllRanges(); selection.addRange(range);
    });
    await page.locator('.selection-toolbar').getByRole('button', { name: '评论', exact: true }).click(); await page.getByRole('textbox', { name: '评论内容（支持 Markdown）', exact: true }).fill('这是一条 PDF 旁注。'); await page.getByRole('button', { name: '发布', exact: true }).click();
    await expect(page.locator('.thread-message')).toContainText('PDF 旁注');
    const stored = await api('/api/documents/' + doc.path.slice(6)); expect(stored.state.comments[0].anchor.page).toBeGreaterThan(0); expect(stored.state.comments[0].anchor.quote).toContain('中文解析验证');
    await page.getByRole('button',{name:'引用旁注到 AI',exact:true}).click();
    await page.getByRole('textbox',{name:'AI 对话内容'}).fill('解释引用文字');await page.getByRole('button',{name:'发送',exact:true}).click();
    await expect(page.locator('.chat-turn-status').last()).toHaveText('回答完成');expect(requests.at(-1).prompt).toContain('中文解析验证');expect(requests.at(-1).prompt).toContain('selectedPage');
    if (engine.includes('mobile')) await page.locator('.mobile-navigation').getByRole('button', { name: '阅读', exact: true }).click();
    await page.getByRole('button', { name: '可编辑解析稿', exact: true }).click(); await expect(page.locator('.reader-container .markdown-body')).toContainText('中文解析验证'); await expect(page.locator('.reader-container .markdown-body h2')).toHaveCount(3);
    await page.getByRole('button', { name: '源文视图', exact: true }).click(); const source = page.getByRole('textbox', { name: 'Markdown 源文', exact: true }); await source.fill((await source.inputValue()) + '\n\n解析稿的新补充。'); await page.locator('.source-heading').getByRole('button', { name: '保存', exact: true }).click();
    await expect.poll(async () => (await api('/api/documents/' + doc.path.slice(6))).kind).toBe('pdf');
    await page.getByRole('button', { name: '阅读视图', exact: true }).click(); await page.screenshot({ path: info.outputPath('pdf-parsed-markdown.png'), animations: 'disabled' });
    expect(errors).toEqual([]);
  });
  test('reads scanned pages, keeps page notes and downloads the original without conversion', async () => {
    await library(); const chooser=page.waitForEvent('filechooser');await page.locator('.open-file-button').click();await(await chooser).setFiles({name:'扫描件.pdf',mimeType:'application/pdf',buffer:testPDF({pages:1,scanned:true})});
    await expect(page.locator('.pdf-no-text')).toContainText('没有可提取的文字层');
    await expect(page.getByRole('button',{name:'可编辑解析稿',exact:true})).toBeDisabled();
    await page.getByRole('button',{name:'为当前页添加书签',exact:true}).click();
    await page.getByRole('button',{name:'添加页注',exact:true}).click();await page.getByRole('textbox',{name:'评论内容（支持 Markdown）',exact:true}).fill('扫描页的阅读备注');await page.getByRole('button',{name:'发布',exact:true}).click();
    const list=await api('/api/documents'),scan=list.documents.find(item=>item.name==='扫描件.pdf'),stored=await api('/api/documents/'+scan.path.slice(6));
    expect(stored.state.comments[0].anchor.page).toBe(1);expect(stored.state.bookmarks[0].anchor.page).toBe(1);
    if(engine.includes('mobile'))await page.locator('.mobile-navigation').getByRole('button',{name:'阅读',exact:true}).click();
    await expect(page.locator('.pdf-comment-marker')).toBeVisible();
    const pending=page.waitForEvent('download');await page.getByRole('button',{name:'下载 PDF 原件',exact:true}).click();const download=await pending;expect(download.suggestedFilename()).toBe('扫描件.pdf');
    expect(errors).toEqual([]);
  });
});
