import { test, expect } from '@playwright/test';
import { chromium, webkit, devices } from 'playwright';
import { webkit as compatibleWebkit } from 'playwright-webkit-legacy';
import { createServer } from 'node:http';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir, release } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const origin = 'http://127.0.0.1:4394';
const quoteA = '概率用于描述不确定性。';
const quoteB = '抽样用于从概率分布中选取结果。';
const original = `# 侧栏阅读\n\n## 基础\n\n### 1. 什么是概率？\n\n${quoteA}\n\n${Array.from({ length: 24 }, (_, i) => `第 ${i+1} 段用于保留阅读空间。`.repeat(5)).join('\n\n')}\n\n### 2. 什么是抽样？\n\n${quoteB}\n\n仅全文模式发送的背景事实。\n`;
async function api(page, route, method = 'GET', data) {
 const response = await page.request.fetch(origin + route, { method, data, headers: { 'X-DoraRead-Request': '1', 'X-DoraRead-Device': await page.evaluate(() => localStorage.getItem('doraread-device')) || 'default' } });
 expect(response.ok()).toBe(true); return response.json();
}
function zipFixture(files) {
 const result = spawnSync('python3', ['-c', 'import sys,json,io,zipfile\nb=io.BytesIO()\nwith zipfile.ZipFile(b,"w",zipfile.ZIP_DEFLATED) as z:\n for name,content in json.loads(sys.stdin.read()).items(): z.writestr(name,content)\nsys.stdout.buffer.write(b.getvalue())'], { input: JSON.stringify(files) });
 expect(result.status).toBe(0); return result.stdout;
}
for (const engine of ['Chrome desktop', 'WebKit mobile']) {
 test.describe.serial(`Sidebar AI with ${engine}`, () => {
  let directory, service, upstream, browser, context, page, peer, docPath;
  const prompts = [], errors = []; let canceled = 0;
  const chat = target => target.locator('.chat-document-session:not([hidden]) .ai-chat');
  const openAI = async target => { await expect(target.locator('.reader-container .markdown-body h1')).toBeVisible(); await expect(async()=>{if(!await chat(target).isVisible())await target.getByRole('button',{name:'AI 对话',exact:true}).click();await expect(chat(target)).toBeVisible({timeout:1000});}).toPass({timeout:10000}); };
  async function reloadPage() { await expect(page.locator('.statusbar')).toContainText('云端已保存'); await page.waitForLoadState('networkidle'); await page.reload(); }
  async function select(text) {
   if (engine.includes('mobile')) await page.locator('.mobile-navigation').getByRole('button', { name: '阅读', exact: true }).click();
   await page.evaluate(async text => {
    const walker = document.createTreeWalker(document.querySelector('.reader-container .markdown-body'), NodeFilter.SHOW_TEXT); let node;
    while (node = walker.nextNode()) { const start = node.textContent.indexOf(text); if (start < 0) continue; node.parentElement.scrollIntoView({ block: 'center' }); await new Promise(resolve => requestAnimationFrame(resolve)); const range = document.createRange(); range.setStart(node, start); range.setEnd(node, start + text.length); window.getSelection().removeAllRanges(); window.getSelection().addRange(range); return; }
    throw Error('Missing selection');
   }, text);
   await page.getByRole('button', { name: 'AI 提问', exact: true }).click(); await expect(chat(page).locator('.chat-reference')).toContainText(text);
  }
  async function ask(question, complete = true) {
   await chat(page).getByRole('textbox', { name: 'AI 对话内容' }).fill(question); await chat(page).getByRole('button', { name: '发送', exact: true }).click();
   if (complete) { await expect(chat(page).locator('.chat-turn-status').last()).toHaveText('回答完成'); }
  }
  test.beforeAll(async () => {
   directory = await mkdtemp(path.join(tmpdir(), 'doraread-chat-'));
   upstream = createServer(async (req, res) => {
    if (req.url === '/api/models') { res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify({ default_model: 'test-model', models: ['test-model', 'other-model'], model_details: {'test-model':{label:'Fixture model',context_label:'1M',context_window:1048576,reasoning_effort:['low','high']}} })); return; }
    let body = ''; for await (const chunk of req) body += chunk;
    const input = JSON.parse(body); prompts.push(input); res.writeHead(200, { 'Content-Type': 'text/event-stream' });
    if(input.format?.name==='agent_route'){res.end('event: delta\ndata: '+JSON.stringify({text:JSON.stringify({action:'answer'})})+'\n\nevent: done\ndata: {}\n\n');return;}
    if (input.format) {
     const data = JSON.parse(input.prompt.slice(input.prompt.indexOf('\n') + 1));
     const plan = { action: data.mode === 'auto' ? 'new' : data.mode, targetId: data.mode === 'auto' ? 'h1' : data.targetId, title: data.mode==='existing' ? '' : '新的知识点？', markdown: '补充后的说明。', summary: '与基础章节主题一致。' };
     res.end('event: delta\ndata: '+JSON.stringify({ text: JSON.stringify({ changes: [plan] }) })+'\n\nevent: done\ndata: {}\n\n'); return;
    }
    const question = input.prompt.slice(input.prompt.lastIndexOf('用户本次提问：\n') + '用户本次提问：\n'.length);
    if (question === '保持生成') {
     res.flushHeaders();res.write('event: delta\ndata: {"text":"尚未完成的回答。"}\n\n');res.write(': '+ ' '.repeat(4096)+'\n\n');
     const timer = setTimeout(() => res.end('event: done\ndata: {}\n\n'), 30000); res.on('close', () => { canceled++; clearTimeout(timer); }); return;
    }
    res.end('event: reasoning\ndata: {"text":"已核对相关上下文。"}\n\nevent: delta\ndata: '+JSON.stringify({ text: '逐步解释：'+question+'。\n\n这是一条可供补充的回答。' })+'\n\nevent: done\ndata: {"usage":{"input_tokens":4096,"cached_tokens":3072,"output_tokens":128}}\n\n');
   });
   await new Promise(resolve => upstream.listen(0, '127.0.0.1', resolve));
   const initialized = spawnSync(path.join(project, 'deploy/doraread-server-local'), ['-data', path.join(directory, 'data'), '-init'], { input: JSON.stringify({ username: 'reader', password: 'a-long-test-password-for-doraread' }), encoding: 'utf8' }); expect(initialized.status).toBe(0);
   service = spawn(path.join(project, 'deploy/doraread-server-local'), ['-data', path.join(directory, 'data'), '-origin', origin, '-listen', '127.0.0.1:4394', '-static', path.join(project, 'dist'), '-examples', path.join(project, 'examples')], { env: { ...process.env, DORAREAD_AI_BRIDGE: 'http://127.0.0.1:'+upstream.address().port }, stdio: 'ignore' });
   await expect.poll(async () => { try { return (await fetch(origin+'/api/health')).status; } catch { return 0; } }).toBe(200);
   const frozen = process.platform === 'darwin' && Number(release().split('.')[0]) <= 23;
   browser = engine.includes('Chrome') ? await chromium.launch({ channel: 'chrome', headless: true }) : frozen ? await compatibleWebkit.launch({ executablePath: webkit.executablePath(), headless: true }) : await webkit.launch({ headless: true });
   context = await browser.newContext(engine.includes('mobile') ? { ...devices['iPhone 13'], viewport: { width: 390, height: 844 } } : { viewport: { width: 1480, height: 950 } });
   page = await context.newPage(); page.on('pageerror', error => errors.push(error.message));
   if (engine.includes('WebKit') && frozen) Object.defineProperty(Object.getPrototypeOf(page.locator('body')), '_apiName', { value: 'Locator' });
   await page.goto(origin); await page.locator('input[name=username]').fill('reader'); await page.locator('input[name=password]').fill('a-long-test-password-for-doraread'); await page.getByRole('button', { name: '进入阅读空间' }).click(); await expect(page.locator('.reader-container .markdown-body h1')).toBeVisible();
   const imported = await api(page, '/api/documents/import', 'POST', { name: '侧栏阅读.md', content: original }); docPath = imported.path;
   await api(page, '/api/session', 'PUT', { paths: [docPath], active: docPath }); await api(page, '/api/prefs', 'PATCH', { theme: 'dark' }); await reloadPage(); await expect(page.locator('.reader-container .markdown-body h1')).toHaveText('侧栏阅读');
   const peerContext = await browser.newContext({ viewport: { width: 1480, height: 950 } }); await peerContext.addCookies(await context.cookies()); peer = await peerContext.newPage(); await peer.goto(origin);
  });
  test.afterAll(async () => {
   if (browser) await browser.close(); if (service?.exitCode === null) { const exit = new Promise(resolve => service.once('exit', resolve)); service.kill(); await exit; }
   if (upstream) await new Promise(resolve => { upstream.close(resolve); upstream.closeAllConnections(); }); if (directory) await rm(directory, { recursive: true, force: true });
  });

  test('imports ZIP Skill rules as a preview, preserves manual invocation, and rejects a missing SKILL.md', async () => {
   if (engine.includes('mobile')) await page.locator('.mobile-navigation').getByRole('button', { name: '设置', exact: true }).click(); else await page.getByRole('button', { name: '阅读设置 ⌘,' }).click();
   await page.getByRole('button', { name: /AI Skill/ }).click();
   let chooser = page.waitForEvent('filechooser'); await page.getByRole('button', { name: '导入 Skill', exact: true }).click(); await (await chooser).setFiles({ name: 'writing-skill.zip', mimeType: 'application/zip', buffer: zipFixture({ 'writing/SKILL.md': '---\nname: 写作规则\ndisable-model-invocation: true\n---\n\nCHAT_SKILL_MARKER：使用清晰的中文。', 'writing/scripts/run.sh': 'exit 42' }) });
   await expect(page.getByRole('textbox', { name: 'Skill 名称' })).toHaveValue('写作规则'); await expect(page.getByRole('checkbox', { name: '提问时默认选中' })).not.toBeChecked(); await expect(page.locator('.skill-message')).toContainText('其余 1 个附件未导入');
   expect((await api(page, '/api/ai/skills')).skills).toHaveLength(0);
   await page.getByRole('button', { name: '保存 Skill', exact: true }).click(); await expect(page.locator('.skill-message')).toContainText('Skill 已保存到云端');
   chooser = page.waitForEvent('filechooser'); await page.getByRole('button', { name: '导入 Skill', exact: true }).click(); await (await chooser).setFiles({ name: 'missing.zip', mimeType: 'application/zip', buffer: zipFixture({ 'README.md': 'No rule file' }) }); await expect(page.getByRole('alert')).toContainText('没有 SKILL.md');
   expect((await api(peer, '/api/ai/skills')).skills).toHaveLength(1);
   await page.getByRole('dialog').getByRole('button', { name: '关闭', exact: true }).click();
  });

  test('uses multiple selections within one conversation and synchronizes turns across clients and reloads', async ({}, info) => {
   await select(quoteA); await expect(page.getByRole('tab', { name: 'AI 对话', exact: true })).toHaveAttribute('aria-selected','true');
   await chat(page).getByRole('button',{name:'选择 MCP 与 Skill',exact:true}).click();const skill=page.getByRole('menuitemcheckbox',{name:'写作规则',exact:true});if(await skill.getAttribute('aria-checked')!=='true')await skill.click();await page.keyboard.press('Escape');await chat(page).getByRole('button',{name:'回答模型',exact:true}).click();await page.getByRole('option',{name:'other-model',exact:true}).click();
   await ask('解释第一段'); await expect(chat(page).locator('.cache-usage').last()).toHaveText('缓存 75.0%'); expect(prompts.at(-1).instructions).toContain('CHAT_SKILL_MARKER'); expect(prompts.at(-1).prompt).not.toContain('documentContent'); expect(prompts.at(-1).prompt).not.toContain('仅全文模式发送的背景事实');
   await select(quoteB); await expect(chat(page).locator('.chat-turn')).toHaveCount(1); await ask('结合上一轮比较');
   expect(prompts.at(-1).prompt).toContain(quoteA); expect(prompts.at(-1).prompt).toContain(quoteB); await expect(chat(page).locator('.chat-turn')).toHaveCount(2);
   await openAI(peer); await expect(chat(peer).locator('.chat-turn')).toHaveCount(2);
   await reloadPage(); await openAI(page); await expect(chat(page).locator('.chat-turn')).toHaveCount(2); await expect(chat(page).locator('.cache-usage').first()).toHaveText('缓存 75.0%'); await expect(chat(page).getByRole('button',{name:'回答模型',exact:true})).toContainText('other-model');
   await page.screenshot({ path: info.outputPath('sidebar-conversation.png'), animations: 'disabled' });
   await api(page, '/api/documents/import', 'POST', { name: '另一份资料.md', content: '# 另一份资料\n\n另一份文档自己的正文。' });
   if (engine.includes('mobile')) { await page.locator('.mobile-navigation').getByRole('button', { name: '阅读', exact: true }).click(); await page.locator('.mobile-navigation').getByRole('button', { name: '书库', exact: true }).click(); }
   await page.getByRole('button', { name: '另一份资料', exact: true }).click(); await expect(page.locator('.reader-container .markdown-body h1')).toHaveText('另一份资料');
   if (engine.includes('mobile')) await openAI(page);
   await expect(chat(page).locator('.chat-turn')).toHaveCount(0); await ask('这份文档讲什么'); expect(prompts.at(-1).prompt).toContain('另一份文档自己的正文'); expect(prompts.at(-1).prompt).not.toContain('解释第一段');
   expect((await api(page, '/api/ai/conversations?path='+encodeURIComponent((await api(page, '/api/bootstrap')).session.active))).turns[0].context.anchor.quote).toBe('另一份资料');
   if (engine.includes('mobile')) await page.locator('.mobile-navigation').getByRole('button', { name: '阅读', exact: true }).click();
   await page.getByRole('tab', { name: '侧栏阅读.md', exact: true }).click(); if (engine.includes('mobile')) await openAI(page); await expect(chat(page).locator('.chat-turn')).toHaveCount(2);
  });

  test('keeps generation while the sidebar is hidden and saves partial answers after an explicit stop', async () => {
   await ask('保持生成', false); await expect(chat(page).locator('.chat-turn').last()).toContainText('尚未完成的回答。');
   if (engine.includes('mobile')) { await page.locator('.mobile-navigation').getByRole('button', { name: '阅读', exact: true }).click(); } else await page.getByRole('tab', { name: /^旁注/ }).click();
   expect(canceled).toBe(0);
   if (engine.includes('mobile')) await openAI(page); else await page.getByRole('tab', { name: 'AI 对话', exact: true }).click();
   await chat(page).getByRole('button', { name: '停止生成', exact: true }).click(); await expect.poll(() => canceled).toBeGreaterThan(0); await expect(chat(page).locator('.chat-turn-status').last()).toHaveText('回答未完成');
   await expect(chat(peer).locator('.chat-turn')).toHaveCount(3); await expect(chat(peer).locator('.chat-turn-status').last()).toHaveText('回答未完成');
  });

  test('previews new and existing-question supplements from chat answers, preserving the conversation and document until save', async ({}, info) => {
   await chat(page).locator('.chat-turn').first().getByRole('button', { name: '补充到文档', exact: true }).click();
   const modal = page.getByRole('dialog', { name: '结合全文整理补充', exact: true }); await modal.getByRole('combobox', { name: '整理范围' }).selectOption('turn'); await modal.getByRole('combobox', { name: '补充方式' }).selectOption('new'); await modal.getByRole('combobox', { name: '补充目标' }).selectOption('h1'); await modal.getByRole('button', { name: '生成补充预览', exact: true }).click();
   await expect(modal.locator('.ai-supplement-preview')).toContainText('3. 新的知识点？'); expect(prompts.at(-1).prompt).toContain('仅全文模式发送的背景事实'); expect(prompts.at(-1).prompt).toContain('解释第一段'); expect(prompts.at(-1).prompt).not.toContain('结合上一轮比较'); expect((await api(peer, '/api/documents/'+docPath.slice(6))).content).toBe(original);
   await page.screenshot({ path: info.outputPath('sidebar-supplement.png'), animations: 'disabled' });
   await modal.getByRole('button', { name: '保存补充', exact: true }).click(); await expect(modal).toHaveCount(0);
   if (engine.includes('mobile')) await openAI(page);
   await expect(chat(page).locator('.chat-turn')).toHaveCount(3); expect((await api(peer, '/api/documents/'+docPath.slice(6))).content).toContain('### 3. 新的知识点？');
   await chat(page).locator('.chat-turn').first().getByRole('button', { name: '补充到文档', exact: true }).click(); await modal.getByRole('combobox', { name: '补充方式' }).selectOption('existing'); await modal.getByRole('combobox', { name: '补充目标' }).selectOption('h2'); await modal.getByRole('button', { name: '生成补充预览', exact: true }).click(); await expect(modal.locator('.supplement-target')).toContainText('1. 什么是概率？'); await modal.getByRole('button', { name: '保存补充', exact: true }).click(); await expect(modal).toHaveCount(0);
   const saved = await api(peer, '/api/documents/'+docPath.slice(6)); expect(saved.content).toMatch(/什么是概率？[\s\S]*补充后的说明。[\s\S]*### 2\./);
  });

  test('saves an answer as a cloud comment and keeps mobile controls within short and narrow viewports', async () => {
   if (engine.includes('mobile')) await openAI(page);
   await chat(page).locator('.chat-turn').first().getByRole('button', { name: '存为旁注', exact: true }).click();
   await expect(page.getByRole('tab', { name: /^旁注/ })).toHaveAttribute('aria-selected','true');
   const saved = await api(peer, '/api/documents/'+docPath.slice(6)); expect(saved.state.comments).toHaveLength(1); expect(saved.state.comments[0].anchor.quote).toBe(quoteA);
   if (engine.includes('mobile')) {
    await page.getByRole('tab', { name: 'AI 对话', exact: true }).click();
    for (const size of [{width:320,height:568},{width:390,height:420},{width:844,height:390}]) {
     await page.setViewportSize(size); await expect(chat(page).getByRole('textbox', { name: 'AI 对话内容' })).toBeVisible();
     expect(await chat(page).evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true);
     await chat(page).getByRole('button', { name: '发送', exact: true }).scrollIntoViewIfNeeded(); await expect(chat(page).getByRole('button', { name: '发送', exact: true })).toBeInViewport();
    }
   }
   expect(errors).toEqual([]);
  });

  test('preserves model metadata, reasoning effort and saved reasoning across reloads', async () => {
   await reloadPage(); await openAI(page);
   await chat(page).getByRole('button',{name:'回答模型',exact:true}).click();await page.getByRole('option',{name:/Fixture model/}).click();
   await expect(chat(page).getByRole('button',{name:'回答模型',exact:true})).toContainText('Fixture model');await chat(page).getByRole('button',{name:'回答模型',exact:true}).click();await expect(page.getByRole('option',{name:/Fixture model/})).toContainText('1M');await page.keyboard.press('Escape');
   await chat(page).getByRole('combobox',{name:'对话参考范围'}).selectOption('document');
   await chat(page).getByRole('button',{name:'回答模型',exact:true}).click();await page.getByRole('button',{name:'选择 Fixture model 的推理强度',exact:true}).click();await page.getByRole('menuitemradio',{name:'High',exact:true}).click(); await ask('验证模型兼容');
   expect(prompts.at(-1).reasoning_effort).toBe('high'); await expect(chat(page).locator('.thinking-panel').last()).toContainText('已核对相关上下文');
   await reloadPage(); await openAI(page); await expect(chat(page).locator('.thinking-panel').last()).toContainText('已核对相关上下文');
   await expect(chat(page).getByRole('button',{name:'回答模型',exact:true})).toContainText('High');
   await chat(page).getByRole('button',{name:'展开提问窗口',exact:true}).click();
   const expanded=page.locator('.ai-modal');
   await expect(expanded.getByRole('button',{name:'回答模型',exact:true})).toContainText('High');
   await expanded.getByRole('button',{name:'关闭',exact:true}).click();
  });
 });
}
