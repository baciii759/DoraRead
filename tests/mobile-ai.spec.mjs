import { test, expect } from '@playwright/test';
import { chromium, webkit, devices } from 'playwright';
import { webkit as compatibleWebkit } from 'playwright-webkit-legacy';
import { createServer } from 'node:http';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, writeFile, rm } from 'node:fs/promises';
import { tmpdir, release } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const origin = 'http://127.0.0.1:4390';
const quote = '在手机上留下思考，也能同步到电脑。';
async function select(page, text) {
  await page.evaluate(text => {
    const root = document.querySelector('.markdown-body'), walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    let node; while (node = walker.nextNode()) {
      const start = node.textContent.indexOf(text); if (start < 0) continue;
      node.parentElement.scrollIntoView({ block: 'center' });
      const range = document.createRange(); range.setStart(node, start); range.setEnd(node, start + text.length);
      const selection = window.getSelection(); selection.removeAllRanges(); selection.addRange(range); return;
    }
    throw new Error('Selection text missing');
  }, text);
  await expect(page.locator('.selection-toolbar')).toBeVisible();
}
async function expectFits(page, locator) {
  await expect.poll(async () => {
    const box = await locator.boundingBox(), size = page.viewportSize();
    return !!box && box.x >= -1 && box.y >= -1 && box.x + box.width <= size.width + 1 && box.y + box.height <= size.height + 1;
  }).toBe(true);
  const rect = await locator.boundingBox(); expect(rect).toBeTruthy();
  const viewport = page.viewportSize();
  expect(rect.x).toBeGreaterThanOrEqual(-1); expect(rect.x + rect.width).toBeLessThanOrEqual(viewport.width + 1);
  expect(rect.y).toBeGreaterThanOrEqual(-1); expect(rect.y + rect.height).toBeLessThanOrEqual(viewport.height + 1);
}

for (const engine of ['Chrome', 'WebKit']) {
  test.describe.serial(`Mobile reading and AI with ${engine}`, () => {
    let directory, service, upstream, browser, context, page, peerContext, peer;
    const errors = [], prompts = [];
    let cancellations = 0;
    const nav = name => page.locator('.mobile-navigation').getByRole('button', { name, exact: true });
    test.beforeAll(async () => {
      directory = await mkdtemp(path.join(tmpdir(), 'doraread-mobile-'));
      upstream = createServer(async (req, res) => {
        if (req.url === '/api/models') { res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify({ default_model: 'test-model', models: ['test-model', 'other-model'] })); return; }
        let body = ''; for await (const chunk of req) body += chunk;
        const input = JSON.parse(body); prompts.push(input);
        res.writeHead(200, { 'Content-Type': 'text/event-stream' });
        if (input.prompt.includes('停止测试')) {
          res.write('event: delta\ndata: {"text":"停止前收到的回答。"}\n\n');
          const timer = setTimeout(() => res.end('event: done\ndata: {}\n\n'), 30000);
          res.on('close', () => { cancellations++; clearTimeout(timer); }); return;
        }
        res.write('event: delta\ndata: {"text":"### 解释\\n\\n"}\n\n');
        setTimeout(() => res.end('event: delta\ndata: ' + JSON.stringify({ text: `模型 ${input.model} 给出的具体补充。` }) + '\n\nevent: done\ndata: {}\n\n'), 40);
      });
      await new Promise(resolve => upstream.listen(0, '127.0.0.1', resolve));
      const initialized = spawnSync(path.join(project, 'deploy/doraread-server-local'), ['-data', path.join(directory, 'data'), '-init'], { input: JSON.stringify({ username: 'reader', password: 'a-long-test-password-for-doraread' }), encoding: 'utf8' }); expect(initialized.status).toBe(0);
      service = spawn(path.join(project, 'deploy/doraread-server-local'), ['-data', path.join(directory, 'data'), '-origin', origin, '-listen', '127.0.0.1:4390', '-static', path.join(project, 'dist'), '-examples', path.join(project, 'examples')], { env: { ...process.env, DORAREAD_AI_BRIDGE: 'http://127.0.0.1:' + upstream.address().port }, stdio: 'ignore' });
      await expect.poll(async () => { try { return (await fetch(origin + '/api/health')).status; } catch { return 0; } }).toBe(200);
      // macOS 14 receives a frozen engine; its protocol requires the compatible driver.
      const frozenWebkit = process.platform === 'darwin' && Number(release().split('.')[0]) <= 23;
      browser = await (engine === 'Chrome' ? chromium.launch({ channel: 'chrome', headless: true }) : frozenWebkit ? compatibleWebkit.launch({ executablePath: webkit.executablePath(), headless: true }) : webkit.launch({ headless: true }));
      context = await browser.newContext({ ...devices['iPhone 13'], viewport: { width: 390, height: 844 } });
      page = await context.newPage(); page.on('pageerror', error => errors.push(error.message));
      // New assertions identify locators with this metadata; the frozen driver predates it.
      if (engine === 'WebKit' && frozenWebkit) Object.defineProperty(Object.getPrototypeOf(page.locator('body')), '_apiName', { value: 'Locator' });
    });
    test.afterAll(async () => {
      if (browser) await browser.close();
      if (service?.exitCode === null) { const closed = new Promise(resolve => service.once('exit', resolve)); service.kill(); await closed; }
      if (upstream) await new Promise(resolve => { upstream.close(resolve); upstream.closeAllConnections(); });
      if (directory) await rm(directory, { recursive: true, force: true });
    });

    test('opens files through the mobile library and keeps navigation and wide content within the screen', async () => {
      await page.goto(origin); await page.locator('input[name=username]').fill('reader'); await page.locator('input[name=password]').fill('a-long-test-password-for-doraread'); await page.getByRole('button', { name: '进入阅读空间' }).tap();
      await expect(page.locator('.markdown-body h1')).toBeVisible(); await expect(page.locator('.sidebar')).toBeHidden(); await expect(page.locator('.comments-panel')).toBeHidden();
      await nav('书库').tap(); await expect(page.getByRole('dialog', { name: '文件与目录' })).toBeVisible();
      const file = path.join(directory, '移动阅读.md');
      const paragraphs = Array.from({ length: 15 }, (_, index) => `第 ${index + 1} 段：保持阅读空间，也保留每一条旁注。`).join('\n\n');
      await writeFile(file, `# 移动阅读\n\n${quote}\n\n${paragraphs}\n\n## 第二节\n\n| 标题一 | 标题二 | 标题三 | 标题四 |\n|---|---|---|---|\n| 长表格的第一列 | 第二列 | 第三列 | 第四列 |\n\n\`\`\`js\n${'a'.repeat(240)}\n\`\`\`\n\n没有发送给 AI 的私密段落。`);
      const chooser = page.waitForEvent('filechooser'); await page.locator('.open-file-button').tap(); await (await chooser).setFiles(file);
      await expect(page.locator('.markdown-body h1')).toHaveText('移动阅读'); await expect(page.locator('.sidebar')).toBeHidden();
      for (const viewport of [{ width: 320, height: 568 }, { width: 844, height: 390 }, { width: 390, height: 844 }]) {
        await page.setViewportSize(viewport); await expectFits(page, page.locator('.mobile-navigation')); await expectFits(page, page.locator('.titlebar'));
        expect(await page.locator('.reader-scroller').evaluate(element => element.scrollWidth <= element.clientWidth + 1)).toBe(true);
      }
      await nav('目录').tap(); await page.locator('.outline-item', { hasText: '第二节' }).tap(); await expect(page.locator('.sidebar')).toBeHidden();
      await expect.poll(() => page.locator('.reader-scroller').evaluate(element => element.scrollTop)).toBeGreaterThan(100);
      peerContext = await browser.newContext({ viewport: { width: 1480, height: 950 } }); await peerContext.addCookies(await context.cookies()); peer = await peerContext.newPage(); await peer.goto(origin); await expect(peer.locator('.markdown-body h1')).toHaveText('移动阅读');
    });

    test('creates and replies to selection comments, navigates to quotes, and preserves desktop panel preferences', async () => {
      await select(page, quote); await expectFits(page, page.locator('.selection-toolbar')); await page.locator('.selection-toolbar').getByRole('button', { name: '评论', exact: true }).tap();
      await page.getByRole('textbox', { name: '评论内容（支持 Markdown）', exact: true }).fill('来自手机的旁注。'); await page.getByRole('button', { name: '发布', exact: true }).tap();
      await expect(page.locator('.thread-message')).toHaveCount(1); await expect(peer.locator('.thread-message')).toHaveCount(1);
      await page.locator('.thread-reply-trigger').first().tap(); await page.getByRole('textbox', { name: '回复评论（支持 Markdown）', exact: true }).fill('在手机上回复。'); await page.getByRole('button', { name: '发送回复' }).tap(); await expect(peer.locator('.thread-message')).toHaveCount(2);
      await page.locator('.comment-quote').first().tap(); await expect(page.locator('.comments-panel')).toBeHidden();
      await nav('书库').tap(); const list = page.locator('.recent-files'); const before = await list.evaluate(element => [element.scrollHeight, element.scrollWidth]);
      await page.getByRole('button', { name: '管理 移动阅读.md', exact: true }).tap(); await expectFits(page, page.getByRole('menu', { name: '文件操作' })); await page.getByRole('menuitem', { name: '置顶文件', exact: true }).tap(); expect(await list.evaluate(element => [element.scrollHeight, element.scrollWidth])).toEqual(before);
      await page.getByRole('button', { name: '关闭文件面板' }).tap();
      const prefs = await page.evaluate(async () => (await (await fetch('/api/bootstrap')).json()).prefs); expect(prefs.sidebar).toBe(true); expect(prefs.comments).toBe(true);
      await expect(peer.locator('.sidebar')).toBeVisible(); await expect(peer.locator('.comments-panel')).toBeVisible();
    });

    test('streams an answer with the chosen model, saves it as a cloud comment, and adds a reviewed source draft', async ({}, testInfo) => {
      await select(page, quote); await page.getByRole('button', { name: 'AI 提问', exact: true }).tap(); await page.getByRole('button', { name: '展开提问窗口', exact: true }).tap(); await expect(page.getByRole('dialog', { name: '对这段文字提问' })).toBeVisible();
      await page.getByRole('button',{name:'回答模型',exact:true}).click();await page.getByRole('option',{name:'other-model',exact:true}).click(); await page.getByRole('textbox', { name: '向 AI 提问' }).fill('解释选中文字并给出例子'); await page.getByRole('button', { name: '发送问题', exact: true }).tap();
      await expect(page.locator('.ai-answer')).toContainText('模型 other-model 给出的具体补充。'); await expect(page.locator('.ai-answer-heading')).toContainText('回答完成');
      expect(prompts.at(-1).model).toBe('other-model'); expect(prompts.at(-1).prompt).toContain(quote); expect(prompts.at(-1).prompt).not.toContain('没有发送给 AI 的私密段落');
      await page.getByRole('button',{name:'回答模型',exact:true}).click();await page.getByRole('option',{name:'test-model',exact:true}).click(); await page.getByRole('button', { name: '保存为旁注', exact: true }).tap();
      await expect(page.locator('.ai-modal')).toHaveCount(0); await expect(peer.locator('.thread-message')).toHaveCount(4); await expect(peer.locator('.thread-message').last()).toContainText('OpenAI · other-model');
      await page.getByRole('button', { name: '关闭评论面板' }).tap(); await select(page, quote); await page.getByRole('button', { name: 'AI 提问', exact: true }).tap(); await page.getByRole('button', { name: '展开提问窗口', exact: true }).tap();
      await expect(page.locator('.ai-answer')).toContainText('具体补充'); await page.getByRole('button', { name: '加入源文草稿', exact: true }).tap();
      await expect(page.getByRole('textbox', { name: 'Markdown 源文', exact: true })).toHaveValue(/## 阅读补充/); await page.locator('.source-heading').getByRole('button', { name: '保存', exact: true }).tap();
      await expect(peer.locator('.reader-container .markdown-body')).toContainText('模型 other-model 给出的具体补充。'); await nav('阅读').tap();
      await page.screenshot({ path: testInfo.outputPath(`doraread-mobile-${engine.toLowerCase()}.png`), scale: 'css', animations: 'disabled' });
    });

    test('stops generation and restores partial answers, with accessible controls in a short viewport', async () => {
      await select(page, quote); await page.getByRole('button', { name: 'AI 提问', exact: true }).tap(); await page.getByRole('button', { name: '展开提问窗口', exact: true }).tap(); await page.getByRole('textbox', { name: '向 AI 提问' }).fill('停止测试'); await page.getByRole('button', { name: '继续提问', exact: true }).tap();
      await expect(page.locator('.ai-answer')).toContainText('停止前收到的回答。'); await page.getByRole('button', { name: '停止生成', exact: true }).tap(); await expect(page.locator('.ai-answer-heading')).toContainText('回答未完成'); await expect.poll(() => cancellations).toBeGreaterThan(0);
      await page.locator('.ai-modal').getByRole('button', { name: '关闭', exact: true }).tap(); await select(page, quote); await page.getByRole('button', { name: 'AI 提问', exact: true }).tap(); await page.getByRole('button', { name: '展开提问窗口', exact: true }).tap(); await expect(page.locator('.ai-answer')).toContainText('停止前收到的回答。');
      await page.setViewportSize({ width: 390, height: 420 }); await expectFits(page, page.locator('.ai-modal')); await page.getByRole('button', { name: '复制回答', exact: true }).scrollIntoViewIfNeeded(); await expect(page.getByRole('button', { name: '复制回答', exact: true })).toBeInViewport();
      await page.locator('.ai-modal').getByRole('button', { name: '关闭', exact: true }).tap(); await page.setViewportSize({ width: 390, height: 844 }); await nav('设置').tap(); await expectFits(page, page.locator('.settings-modal')); await expect(page.getByRole('textbox', { name: '评论署名' })).toHaveCSS('font-size', '16px');
      expect(errors).toEqual([]);
    });
  });
}
