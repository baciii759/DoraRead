import { test, expect } from '@playwright/test';
import { chromium } from 'playwright';
import { createServer } from 'node:http';
import { spawn, spawnSync } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const origin = 'http://127.0.0.1:4399';
const credentials = { username: 'reader', password: 'keyboard-test-password-only' };
let directory, service, upstream, browser, context, page;
let requests, releaseResponse;

test.beforeAll(async () => {
  directory = await mkdtemp(path.join(tmpdir(), 'doraread-keyboard-'));
  upstream = createServer((_request, response) => {
    response.setHeader('Content-Type', 'application/json');
    response.end(JSON.stringify({ default_model: 'test-model', models: ['test-model'] }));
  });
  await new Promise(resolve => upstream.listen(0, '127.0.0.1', resolve));
  const executable = path.join(project, 'deploy/doraread-server-local');
  const initialized = spawnSync(executable, ['-data', directory, '-init'], { input: JSON.stringify(credentials), encoding: 'utf8' });
  expect(initialized.status, initialized.stderr).toBe(0);
  service = spawn(executable, ['-data', directory, '-origin', origin, '-listen', '127.0.0.1:4399', '-static', path.join(project, 'dist'), '-examples', path.join(project, 'examples')], {
    env: { ...process.env, DORAREAD_AI_BRIDGE: `http://127.0.0.1:${upstream.address().port}` }, stdio: 'ignore',
  });
  await expect.poll(async () => { try { return (await fetch(origin + '/api/health')).status; } catch { return 0; } }).toBe(200);
  browser = await chromium.launch({ channel: 'chrome', headless: true });
});

test.beforeEach(async () => {
  requests = [];
  context = await browser.newContext({ viewport: { width: 1480, height: 950 } });
  page = await context.newPage();
  await page.route(/\/api\/ai\/(agent|ask)$/, async route => {
    const input = route.request().postDataJSON();
    requests.push(input);
    if (input.question === '正在处理的提问') await new Promise(resolve => { releaseResponse = resolve; });
    const isAgent = route.request().url().endsWith('/agent');
    await route.fulfill({ status: 200, contentType: 'text/event-stream', body: (isAgent ? 'event: route\ndata: {"action":"answer"}\n\n' : '') + 'event: delta\ndata: {"text":"这是测试回答。"}\n\nevent: done\ndata: {}\n\n' });
  });
  await page.goto(origin);
  await page.getByRole('textbox', { name: '用户名', exact: true }).fill(credentials.username);
  await page.getByRole('textbox', { name: '密码', exact: true }).fill(credentials.password);
  await page.getByRole('button', { name: '进入阅读空间', exact: true }).click();
  await expect(page.locator('.reader-container .markdown-body h1')).toBeVisible();
  await page.getByRole('button', { name: 'AI 对话', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'AI 对话内容', exact: true })).toBeEnabled();
});

test.afterEach(async () => { releaseResponse?.(); releaseResponse = undefined; await context?.close(); });
test.afterAll(async () => {
  await browser?.close();
  if (service) { const exited = new Promise(resolve => service.once('exit', resolve)); service.kill(); await exited; }
  if (upstream) await new Promise(resolve => { upstream.close(resolve); upstream.closeAllConnections(); });
  if (directory) await rm(directory, { recursive: true, force: true });
});

async function confirmIME(input) {
  await input.fill('f');
  await input.dispatchEvent('compositionstart', { data: 'f' });
  await input.dispatchEvent('keydown', { key: 'Enter', code: 'Enter', keyCode: 13, isComposing: true });
  await expect(input).toHaveValue('f');
  await input.dispatchEvent('compositionend', { data: 'f' });
  // Some IMEs end composition before dispatching the final keydown.
  await input.dispatchEvent('keydown', { key: 'Enter', code: 'Enter', keyCode: 229, isComposing: false });
  await expect(input).toHaveValue('f');
}

for (const mode of ['sidebar', 'expanded']) {
  test(`${mode}: IME confirmation keeps the draft; Enter sends and Shift+Enter inserts a newline`, async () => {
    if (mode === 'expanded') await page.getByRole('button', { name: '展开提问窗口', exact: true }).click();
    const input = page.getByRole('textbox', { name: mode === 'expanded' ? '向 AI 提问' : 'AI 对话内容', exact: true });
    await expect(input).toBeEnabled();
    if (mode === 'expanded') await expect(page.locator('.ai-modal').getByRole('button', { name: '回答模型', exact: true })).toBeEnabled();
    await confirmIME(input);
    expect(requests).toHaveLength(0);
    await input.press('Shift+Enter');
    await expect(input).toHaveValue('f\n');
    expect(requests).toHaveLength(0);
    await input.fill('确认后的问题');
    await input.press('Enter');
    await expect.poll(() => requests.length).toBe(1);
    expect(requests[0].question).toBe('确认后的问题');
    if (mode === 'expanded') await expect(page.locator('.ai-answer-heading')).toContainText('回答完成');
    else await expect(page.locator('.chat-turn-status').last()).toHaveText('回答完成');
  });
}

test('IME confirmation does not enqueue a message while another answer is pending', async () => {
  const input = page.getByRole('textbox', { name: 'AI 对话内容', exact: true });
  await input.fill('正在处理的提问');
  await input.press('Enter');
  await expect.poll(() => requests.length).toBe(1);
  await confirmIME(input);
  await expect(page.locator('.chat-queued')).toHaveCount(0);
  releaseResponse(); releaseResponse = undefined;
  await expect(page.locator('.chat-turn-status').last()).toHaveText('回答完成');
  await expect(input).toHaveValue('f');
  expect(requests).toHaveLength(1);
  await input.press('Enter');
  await expect.poll(() => requests.length).toBe(2);
  expect(requests[1].question).toBe('f');
});
