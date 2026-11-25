import { readFile } from 'node:fs/promises';
import { homedir } from 'node:os';
import { join } from 'node:path';
import OpenAI from 'openai';
import { createApp } from './app.js';

const keyPath = join(homedir(), '.config', 'openai-stream-service', 'api-key');
const apiKey = process.env.OPENAI_API_KEY?.trim() || (await readFile(keyPath, 'utf8').catch(error => {
  if (error.code === 'ENOENT') return '';
  throw error;
})).trim();
if (!apiKey) {
  console.error('请设置 OPENAI_API_KEY，或将密钥存入 ' + keyPath + ' 后再启动。');
  process.exit(1);
}

const port = Number(process.env.PORT ?? 8787);
if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error('PORT 必须在 1 到 65535 之间。');
const client = new OpenAI({
  apiKey, baseURL: 'https://api.openai.com/v1', maxRetries: 0, timeout: 120_000,
  logLevel: 'off',
});
const model = process.env.OPENAI_MODEL?.trim() || 'gpt-5.4-mini';
const builtInModels = ['gpt-6.2-sol', 'gpt-6.2-astra', 'gpt-6-luna', 'gpt-5.5', 'gpt-5.4', 'gpt-5.4-mini'];
const configured = process.env.OPENAI_MODELS?.split(',').map(id => id.trim()).filter(Boolean);
let models = [...new Set([model, ...(configured?.length ? configured : builtInModels)])];
try {
  const catalog = await client.models.list({ timeout: 4000 });
  const available = new Set(catalog.data.map(entry => entry.id));
  // A key may be allowed to call a configured default without listing that model.
  models = models.filter(id => id === model || available.has(id));
} catch {
  console.warn('未能读取 OpenAI 模型目录，使用服务配置中的模型列表。');
}
const server = createApp({
  client, model, models,
  transcriptionModel: process.env.OPENAI_TRANSCRIPTION_MODEL || 'gpt-4o-mini-transcribe',
});
server.listen(port, '127.0.0.1', () => {
  console.log('服务已启动 http://127.0.0.1:' + port);
});
