import fs from 'node:fs/promises';
import path from 'node:path';
import os from 'node:os';
import { fileURLToPath } from 'node:url';
import { execFileSync } from 'node:child_process';

const project = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const [keyFile, knownHosts, serviceDirectory = path.join(project, 'integrations/openai-stream-service')] = process.argv.slice(2);
const sshTarget = process.env.DORAREAD_SSH_TARGET || process.env.FOLIO_SSH_TARGET;
if (process.platform !== 'darwin' || !keyFile || !knownHosts) throw new Error('Usage on macOS: node scripts/install-ai-bridge.mjs <SSH key> <verified known_hosts> [openai-stream-service directory]');
if (!sshTarget || sshTarget.startsWith('-') || /\s/.test(sshTarget)) throw new Error('Set DORAREAD_SSH_TARGET to the SSH destination before installing.');
await fs.access(path.join(serviceDirectory, 'app.js'));
await fs.access(path.join(os.homedir(), '.config/openai-stream-service/api-key'));
const config = path.join(os.homedir(), '.config/doraread-ai-bridge');
await fs.mkdir(config, { recursive: true, mode: 0o700 }); await fs.chmod(config, 0o700);
for (const [source, destination] of [[keyFile, 'deploy.pem'], [knownHosts, 'known_hosts']]) {
  const target = path.join(config, destination);
  if (path.resolve(source) !== target) await fs.copyFile(source, target);
  await fs.chmod(target, 0o600);
}
await fs.writeFile(path.join(config, 'config.json'), JSON.stringify({ serviceDirectory: path.resolve(serviceDirectory), sshTarget }), { mode: 0o600 });
const logs = path.join(os.homedir(), 'Library/Logs/doraread-ai-bridge');
await fs.mkdir(logs, { recursive: true, mode: 0o700 });
const escape = value => value.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');
const agent = path.join(os.homedir(), 'Library/LaunchAgents/com.doraread.ai-bridge.plist');
const text = `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict>
<key>Label</key><string>com.doraread.ai-bridge</string>
<key>ProgramArguments</key><array><string>${escape(process.execPath)}</string><string>${escape(path.join(project, 'scripts/ai-bridge.mjs'))}</string></array>
<key>WorkingDirectory</key><string>${escape(project)}</string>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/><key>ThrottleInterval</key><integer>10</integer><key>ProcessType</key><string>Background</string>
<key>StandardOutPath</key><string>${escape(path.join(logs, 'service.log'))}</string><key>StandardErrorPath</key><string>${escape(path.join(logs, 'service.err'))}</string>
</dict></plist>`;
await fs.mkdir(path.dirname(agent), { recursive: true }); await fs.writeFile(agent, text, { mode: 0o600 });
execFileSync('/usr/bin/plutil', ['-lint', agent], { stdio: 'ignore' });
const domain = 'gui/' + process.getuid();
try { execFileSync('/bin/launchctl', ['bootout', domain + '/com.doraread.ai-bridge'], { stdio: 'ignore' }); } catch { /* First installation. */ }
execFileSync('/bin/launchctl', ['bootstrap', domain, agent]);
console.log('Installed DoraRead AI bridge. The existing OpenAI API key stays on this Mac.');
