import fs from 'node:fs/promises';
import path from 'node:path';
import os from 'node:os';
import { pathToFileURL } from 'node:url';
import { createRequire } from 'node:module';
import { spawn } from 'node:child_process';

// Runs only on the owner's Mac. It reuses the referenced streaming implementation.
const configDirectory = path.join(os.homedir(), '.config/doraread-ai-bridge');
const config = JSON.parse(await fs.readFile(path.join(configDirectory, 'config.json'), 'utf8'));
const sshTarget = process.env.DORAREAD_SSH_TARGET || process.env.FOLIO_SSH_TARGET || config.sshTarget;
if (typeof sshTarget !== 'string' || !sshTarget || sshTarget.startsWith('-') || /\s/.test(sshTarget)) throw new Error('Configure a valid sshTarget in the private AI bridge config.');
const referenceRequire = createRequire(path.join(config.serviceDirectory, 'package.json'));
const { default: OpenAI } = await import(pathToFileURL(referenceRequire.resolve('openai')).href);
const { createApp } = await import(pathToFileURL(path.join(config.serviceDirectory, 'app.js')).href);
const apiKey = (await fs.readFile(path.join(os.homedir(), '.config/openai-stream-service/api-key'), 'utf8')).trim();
if (!apiKey) throw new Error('The existing OpenAI service has no API key configured');
const client = new OpenAI({ apiKey, baseURL: 'https://api.openai.com/v1', maxRetries: 0, timeout: 120000, logLevel: 'off' });
const model = 'gpt-5.4-mini';
let models = [model, 'gpt-6.2-sol', 'gpt-6.2-astra', 'gpt-6-luna', 'gpt-5.5', 'gpt-5.4'];
try {
  const catalog = await client.models.list({ timeout: 4000 });
  const available = new Set(catalog.data.map(value => value.id)); models = models.filter(value => value === model || available.has(value));
} catch { /* The configured default remains callable without a model catalog. */ }
const server = createApp({ client, model, models, transcriptionModel: process.env.DORAREAD_TRANSCRIPTION_MODEL || process.env.FOLIO_TRANSCRIPTION_MODEL || config.transcriptionModel || 'gpt-transcribe' });
await new Promise((resolve, reject) => { server.once('error', reject); server.listen(18788, '127.0.0.1', resolve); });
const ssh = spawn('/usr/bin/ssh', [
  '-NT', '-i', path.join(configDirectory, 'deploy.pem'), '-o', 'BatchMode=yes', '-o', 'IdentitiesOnly=yes',
  '-o', 'ExitOnForwardFailure=yes', '-o', 'ServerAliveInterval=20', '-o', 'ServerAliveCountMax=3',
  '-o', 'StrictHostKeyChecking=yes', '-o', 'UserKnownHostsFile=' + path.join(configDirectory, 'known_hosts'),
  '-R', '127.0.0.1:18787:127.0.0.1:18788', sshTarget,
], { stdio: ['ignore', 'ignore', 'inherit'] });
let stopping = false;
const stop = () => { if (stopping) return; stopping = true; ssh.kill('SIGTERM'); server.close(); setTimeout(() => process.exit(0), 1000).unref(); };
process.on('SIGTERM', stop); process.on('SIGINT', stop);
ssh.once('exit', code => { if (!stopping) { console.error('DoraRead AI connection closed; launchd will reconnect.'); server.close(); process.exit(code || 1); } });
ssh.once('error', () => { console.error('DoraRead AI connection could not start'); process.exit(1); });
console.log('DoraRead AI bridge started on the local loopback interface');
