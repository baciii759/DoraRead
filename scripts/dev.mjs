import { spawn } from 'node:child_process';
import { createServer } from 'vite';
const server = await createServer();
await server.listen();
const electron = spawn('node_modules/.bin/electron', ['.'], {
  stdio: 'inherit', env: { ...process.env, DORAREAD_DEV_URL: 'http://127.0.0.1:5187' },
});
electron.on('exit', async code => { await server.close(); process.exit(code ?? 0); });
for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => electron.kill());
