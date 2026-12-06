import { test, expect } from '@playwright/test';
import { chromium } from 'playwright';
import { createServer } from 'node:http';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const origin = 'http://127.0.0.1:4392';
const original = '# 学习笔记\n\n## 基础\n\n### 1. 什么是概率？\n\n概率用于描述不确定性。\n\n### 2. 什么是抽样？\n\n抽样原有回答。\n\n## 实践\n\n### 3. 如何验证？\n\n全文独有的背景事实。\n';
const errors = [], prompts = [];
let directory, service, upstream, browser, page, peer, context, documentPath, canceled = 0;
const api = async (target, url, method = 'GET', data) => {
  const device = await target.evaluate(() => localStorage.getItem('doraread-device'));
  const response = await target.request.fetch(origin + url, { method, data, headers: { 'X-DoraRead-Request': '1', 'X-DoraRead-Device': device || 'default' } });
  expect(response.ok()).toBe(true); return response.json();
};
async function selectText(text) {
  await page.evaluate(text => {
    const walker = document.createTreeWalker(document.querySelector('.reader-container .markdown-body'), NodeFilter.SHOW_TEXT);
    let node; while (node = walker.nextNode()) {
      const start = node.textContent.indexOf(text); if (start < 0) continue;
      node.parentElement.scrollIntoView({ block: 'center' });
      const range = document.createRange(); range.setStart(node, start); range.setEnd(node, start + text.length);
      window.getSelection().removeAllRanges(); window.getSelection().addRange(range); return;
    }
    throw Error('Missing selection');
  }, text);
  await page.getByRole('button', { name: 'AI 提问', exact: true }).click();
  await page.getByRole('button', { name: '展开提问窗口', exact: true }).click();
}
const closeModal = () => page.getByRole('dialog').getByRole('button', { name: '关闭', exact: true }).click();
async function ask(question) {
  await page.getByRole('textbox', { name: '向 AI 提问' }).fill(question);
  await page.locator('.ai-compose-actions').getByRole('button', { name: /发送问题|继续提问/ }).click();
  await expect(page.locator('.ai-answer-heading').first()).toContainText('回答完成');
}

test.describe.serial('Skill configuration and full document supplements', () => {
  test.beforeAll(async () => {
    directory = await mkdtemp(path.join(tmpdir(), 'doraread-ai-skills-'));
    upstream = createServer(async (request, response) => {
      if (request.url === '/api/models') { response.setHeader('Content-Type', 'application/json'); response.end(JSON.stringify({ default_model: 'test-model', models: ['test-model', 'a-very-long-model-name-for-layout-2026'] })); return; }
      let body = ''; for await (const chunk of request) body += chunk;
      const input = JSON.parse(body); prompts.push(input);
      response.writeHead(200, { 'Content-Type': 'text/event-stream' });
      if (input.format) {
        const data = JSON.parse(input.prompt.slice(input.prompt.indexOf('\n') + 1));
        const plan = { action: data.mode === 'auto' ? 'new' : data.mode, targetId: data.mode === 'auto' ? 'h1' : data.targetId, title: data.mode==='existing' ? '' : '新增的知识点？', markdown: '补充后的明确说明。', summary: '与本章节主题一致，原文中尚未覆盖。' };
        if (data.question.includes('取消整理')) {
          response.write('event: delta\ndata: {"text":"{\\"action\\":"}\n\n');
          const timer = setTimeout(() => response.end(), 30000);
          response.on('close', () => { clearTimeout(timer); canceled++; }); return;
        }
        const changes = data.mode === 'auto' ? [
          { action: 'existing', targetId: 'h5', title: '', markdown: '验证时补充对照组。', summary: '补充实践章节的验证方法。' },
          plan,
          { action: 'new', targetId: 'h4', title: '如何记录结果？', markdown: '记录样本数。', summary: '在实践章节新增记录方法。' },
        ] : [plan];
        response.end('event: delta\ndata: ' + JSON.stringify({ text: JSON.stringify({ changes }) }) + '\n\nevent: done\ndata: {}\n\n'); return;
      }
      response.end('event: delta\ndata: ' + JSON.stringify({ text: '可用于补充的新解释。' }) + '\n\nevent: done\ndata: {}\n\n');
    });
    await new Promise(resolve => upstream.listen(0, '127.0.0.1', resolve));
    const initialized = spawnSync(path.join(project, 'deploy/doraread-server-local'), ['-data', path.join(directory, 'data'), '-init'], { input: JSON.stringify({ username: 'reader', password: 'a-long-test-password-for-doraread' }), encoding: 'utf8' }); expect(initialized.status).toBe(0);
    service = spawn(path.join(project, 'deploy/doraread-server-local'), ['-data', path.join(directory, 'data'), '-origin', origin, '-listen', '127.0.0.1:4392', '-static', path.join(project, 'dist'), '-examples', path.join(project, 'examples')], { env: { ...process.env, DORAREAD_AI_BRIDGE: 'http://127.0.0.1:' + upstream.address().port }, stdio: 'ignore' });
    await expect.poll(async () => { try { return (await fetch(origin + '/api/health')).status; } catch { return 0; } }).toBe(200);
    browser = await chromium.launch({ channel: 'chrome', headless: true });
    context = await browser.newContext({ viewport: { width: 1480, height: 950 }, colorScheme: 'dark' });
    page = await context.newPage(); page.on('pageerror', error => errors.push(error.message));
    await page.goto(origin); await page.locator('input[name=username]').fill('reader'); await page.locator('input[name=password]').fill('a-long-test-password-for-doraread'); await page.getByRole('button', { name: '进入阅读空间' }).click();
    await expect(page.locator('.reader-container .markdown-body h1')).toBeVisible();
    const imported = await api(page, '/api/documents/import', 'POST', { name: '学习笔记.md', content: original }); documentPath = imported.path;
    const bootstrap = await api(page, '/api/bootstrap');
    await api(page, '/api/session', 'PUT', { paths: [documentPath], active: documentPath });
    await api(page, '/api/prefs', 'PATCH', { theme: 'dark', comments: false });
    await page.reload(); await expect(page.locator('.reader-container .markdown-body h1')).toHaveText('学习笔记');
    const peerContext = await browser.newContext({ viewport: { width: 1480, height: 950 } }); await peerContext.addCookies(await context.cookies()); peer = await peerContext.newPage(); await peer.goto(origin);
  });
  test.afterAll(async () => {
    if (browser) await browser.close();
    if (service?.exitCode === null) { const exited = new Promise(resolve => service.once('exit', resolve)); service.kill(); await exited; }
    if (upstream) await new Promise(resolve => { upstream.close(resolve); upstream.closeAllConnections(); });
    if (directory) await rm(directory, { recursive: true, force: true });
  });

  test('imports, edits and shares Skill configuration from the settings panel', async () => {
    await page.getByRole('button', { name: '阅读设置 ⌘,' }).click(); await page.getByRole('button', { name: /AI Skill/ }).click();
    const chooser = page.waitForEvent('filechooser'); await page.getByRole('button', { name: '导入 Skill', exact: true }).click();
    await (await chooser).setFiles({ name: 'SKILL.md', mimeType: 'text/markdown', buffer: Buffer.from('---\nname: 分点解释\n---\n\nSKILL_MARKER：先解释，再给例子。') });
    await expect(page.getByRole('textbox', { name: 'Skill 名称' })).toHaveValue('分点解释');
    await page.getByRole('button', { name: '保存 Skill', exact: true }).click(); await expect(page.getByRole('status')).toContainText('Skill 已保存到云端');
    await page.getByRole('textbox', { name: 'Skill 规则' }).fill('SKILL_MARKER：先解释，再给例子，使用分点。');
    await page.getByRole('button', { name: '保存 Skill', exact: true }).click();
    await expect.poll(async () => (await api(peer, '/api/ai/skills')).skills[0]?.instructions).toContain('使用分点');
    await closeModal();
  });

  test('keeps model text clear of the arrow on desktop and narrow screens, and keeps the prompt when managing Skills', async ({}, testInfo) => {
    await selectText('概率用于描述不确定性。');
    await page.getByRole('textbox', { name: '向 AI 提问' }).fill('保留的问题草稿');
    await expect(page.getByRole('checkbox', { name: '分点解释' })).toBeChecked();
    await page.getByRole('button', { name: '管理 Skill', exact: true }).click(); await page.getByRole('button', { name: '返回提问', exact: true }).click();
    await expect(page.getByRole('textbox', { name: '向 AI 提问' })).toHaveValue('保留的问题草稿');
    await page.getByRole('button',{name:'回答模型',exact:true}).click(); await page.getByRole('option',{name:'a-very-long-model-name-for-layout-2026',exact:true}).click();
    for (const viewport of [{ width: 1480, height: 950 }, { width: 390, height: 844 }, { width: 320, height: 568 }, { width: 844, height: 390 }]) {
      await page.setViewportSize(viewport);
      const modal = page.locator('.ai-modal');
      expect(await modal.evaluate(element => element.scrollWidth <= element.clientWidth + 1)).toBe(true);
      const selector = page.getByRole('button', { name: '回答模型',exact:true }); await selector.scrollIntoViewIfNeeded();
      const metrics = await selector.evaluate(element => { const a=element.querySelector(':scope > svg').getBoundingClientRect(),b=element.getBoundingClientRect(),label=element.querySelector('.model-picker-label').getBoundingClientRect();return {width:b.width,arrowRight:b.right-a.right,labelGap:a.left-label.right}; });
      expect(metrics.width).toBeGreaterThan(100);expect(metrics.arrowRight).toBeGreaterThanOrEqual(8);expect(metrics.labelGap).toBeGreaterThanOrEqual(6);
      if (viewport.width === 1480 || viewport.width === 390) await page.screenshot({ path: testInfo.outputPath(`ai-select-${viewport.width}.png`), animations: 'disabled' });
    }
    await page.setViewportSize({ width: 1480, height: 950 }); await page.getByRole('button',{name:'回答模型',exact:true}).click();await page.getByRole('option',{name:'test-model',exact:true}).click();
    await ask('解释概率'); expect(prompts.at(-1).instructions).toContain('SKILL_MARKER'); expect(prompts.at(-1).prompt).not.toContain('documentContent');
  });

  test('previews mixed question changes and saves them to their sections in one action', async () => {
    await page.getByRole('button', { name: '补充到文档', exact: true }).click();
    await page.getByRole('button', { name: '生成补充预览', exact: true }).click(); await expect(page.locator('.ai-supplement-preview')).toContainText('3. 新增的知识点？');
    await expect(page.locator('.ai-supplement-preview')).toContainText('新增 2 个问题，补充 1 个已有问题');
    await expect(page.locator('.ai-supplement-preview .markdown-body')).toContainText('验证时补充对照组。');
    expect(prompts.at(-1).format.schema.properties.changes.items.required).toContain('targetId');
    expect(prompts.at(-1).prompt).toContain('全文独有的背景事实'); expect(prompts.at(-1).instructions).toContain('SKILL_MARKER'); expect(prompts.at(-1).format.strict).toBe(true);
    const before = await api(peer, '/api/documents/' + documentPath.slice(6)); expect(before.content).toBe(original);
    await page.getByRole('button', { name: '保存补充', exact: true }).click();
    await expect(page.locator('.ai-modal')).toHaveCount(0); await expect(peer.locator('.reader-container .markdown-body')).toContainText('4. 如何验证？');
    const after = await api(peer, '/api/documents/' + documentPath.slice(6)); expect(after.content).toContain('### 3. 新增的知识点？'); expect(after.content).toContain('抽样原有回答。'); expect(after.content).toMatch(/## 基础[\s\S]*### 3\. 新增的知识点？[\s\S]*## 实践[\s\S]*### 4\. 如何验证？[\s\S]*验证时补充对照组。[\s\S]*### 5\. 如何记录结果？/);
  });

  test('supports explicit existing-question supplements, leaves the document untouched after cancellation, and rejects stale previews', async () => {
    await selectText('概率用于描述不确定性。'); await ask('补充已有问题'); await page.getByRole('button', { name: '补充到文档', exact: true }).click();
    await page.getByRole('combobox', { name: '补充方式' }).selectOption('existing'); await page.getByRole('combobox', { name: '补充目标' }).selectOption('h2');
    await page.getByRole('button', { name: '生成补充预览', exact: true }).click(); await expect(page.locator('.supplement-target')).toContainText('1. 什么是概率？');
    const remote = await api(peer, '/api/documents/' + documentPath.slice(6));
    await api(peer, '/api/documents/' + documentPath.slice(6), 'PUT', { version: remote.version, content: remote.content + '\n另一端保存的内容。' });
    await page.getByRole('button', { name: '保存补充', exact: true }).click(); await expect(page.locator('.ai-supplement .ai-error')).toContainText(/已更新|另一端修改/);
    await closeModal(); await expect(page.locator('.reader-container .markdown-body')).toContainText('另一端保存的内容。');
    await selectText('概率用于描述不确定性。'); await ask('取消整理'); await page.getByRole('button', { name: '补充到文档', exact: true }).click();
    await page.getByRole('button', { name: '生成补充预览', exact: true }).click(); await expect(page.getByRole('button',{name:'停止整理',exact:true})).toBeVisible();
    await page.getByRole('button', { name: '停止整理', exact: true }).click(); await expect.poll(() => canceled).toBeGreaterThan(0); await expect(page.locator('.ai-supplement-preview')).toHaveCount(0);
    await closeModal();
  });

  test('provides a full-document entry, blocks unsaved drafts, and edits the chosen existing question', async () => {
    await page.getByRole('button', { name: '更多操作', exact: true }).click(); await page.getByRole('menuitem', { name: '对全文提问', exact: true }).click(); await page.getByRole('button', { name: '展开提问窗口', exact: true }).click();
    await expect(page.getByRole('dialog', { name: '对全文提问' })).toBeVisible(); await ask('全文中概率的解释需要补充'); expect(prompts.at(-1).prompt).toContain('全文独有的背景事实');
    await page.getByRole('button', { name: '补充到文档', exact: true }).click(); await page.getByRole('combobox', { name: '补充方式' }).selectOption('existing'); await page.getByRole('combobox', { name: '补充目标' }).selectOption('h2');
    await page.getByRole('button', { name: '生成补充预览', exact: true }).click(); await expect(page.locator('.ai-supplement-preview')).toContainText('补充后的明确说明。'); await page.getByRole('button', { name: '保存补充', exact: true }).click();
    await expect(page.locator('.ai-modal')).toHaveCount(0); const doc = await api(peer, '/api/documents/' + documentPath.slice(6));
    expect(doc.content).toMatch(/概率用于描述不确定性。[\s\S]*补充后的明确说明。[\s\S]*### 2\. 什么是抽样/);
    await page.getByRole('button', { name: '源文视图', exact: true }).click(); const editor = page.getByRole('textbox', { name: 'Markdown 源文', exact: true }); await editor.fill((await editor.inputValue()) + '\n未保存的草稿。'); await page.getByRole('button', { name: '阅读视图', exact: true }).click();
    await selectText('概率用于描述不确定性。'); await ask('仍可解释选区'); await page.getByRole('button', { name: '补充到文档', exact: true }).click(); await expect(page.locator('.ai-supplement')).toContainText('源文有未保存的修改'); await expect(page.getByRole('button', { name: '生成补充预览', exact: true })).toBeDisabled();
    expect(errors).toEqual([]);
  });
});
