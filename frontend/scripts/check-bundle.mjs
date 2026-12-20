// mastiin login demo ga kebawa di build biasa.
//   1. build tanpa VITE_DEV_AUTH  -> ga boleh ada endpoint token dev
//   2. build pake VITE_DEV_AUTH=1 -> harus ada, biar ceknya ga lolos kosong
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readdirSync, readFileSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const MARKERS = ['/dev/token', 'ijazah.devToken'];

function walk(dir) {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}

function build(devAuth) {
  const out = mkdtempSync(join(tmpdir(), 'ijazah-bundle-'));
  const env = { ...process.env };
  delete env.VITE_DEV_AUTH;
  delete env.VITE_MOCK_AUTH;
  if (devAuth) env.VITE_DEV_AUTH = '1';
  try {
    execFileSync('npx', ['vite', 'build', '--outDir', out, '--emptyOutDir'], { env, stdio: 'ignore' });
    const text = walk(out)
      .filter((f) => /\.(js|html)$/.test(f))
      .map((f) => readFileSync(f, 'utf8'))
      .join('\n');
    return MARKERS.filter((m) => text.includes(m));
  } finally {
    rmSync(out, { recursive: true, force: true });
  }
}

const normal = build(false);
const dev = build(true);
if (normal.length > 0) {
  console.error(`FAIL: normal build contains dev-auth code: ${normal.join(', ')}`);
  process.exit(1);
}
if (dev.length !== MARKERS.length) {
  console.error(
    `FAIL: VITE_DEV_AUTH=1 build lacks ${MARKERS.filter((m) => !dev.includes(m)).join(', ')}; the check is not meaningful`,
  );
  process.exit(1);
}
console.log('ok: normal build has no dev-auth code; VITE_DEV_AUTH=1 build has it');
