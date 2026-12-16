// `npm run dev:mock`: mock API + Vite dev server with the fake role-picker login.
import { spawn } from 'node:child_process';

const apiPort = process.env.MOCK_PORT ?? '8081';
const env = {
  ...process.env,
  MOCK_PORT: apiPort,
  VITE_API_URL: `http://localhost:${apiPort}/api/v1`,
  VITE_MOCK_AUTH: '1',
};
const run = (cmd, args) => spawn(cmd, args, { stdio: 'inherit', env });

const api = run('node', ['mock/server.mjs']);
const vite = run('npx', ['vite']);
const stop = () => {
  api.kill();
  vite.kill();
};
process.on('SIGINT', stop);
process.on('SIGTERM', stop);
api.on('exit', (c) => c && (vite.kill(), process.exit(c)));
vite.on('exit', (c) => (api.kill(), process.exit(c ?? 0)));
