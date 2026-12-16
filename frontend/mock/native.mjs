// `npm run dev:native`: Vite only, with the native-demo login (persona picker + a REAL token from the
// backend's POST /dev/token). The backend (DEV_AUTH=1, FABRIC_MOCK=1) is started by `make demo-native`
// (scripts/demo-native.sh), which also runs this script. Use `npm run dev:mock` for the self-contained fake API.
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
