// vite doang, token-nya asli dari POST /dev/token. backend-nya dinyalain make demo-native
import { spawn } from 'node:child_process';

const env = {
  ...process.env,
  VITE_DEV_AUTH: '1',
  VITE_API_URL: process.env.VITE_API_URL ?? 'http://localhost:8080/api/v1',
};
const vite = spawn('npx', ['vite'], { stdio: 'inherit', env });
const stop = () => vite.kill();
process.on('SIGINT', stop);
process.on('SIGTERM', stop);
vite.on('exit', (c) => process.exit(c ?? 0));
