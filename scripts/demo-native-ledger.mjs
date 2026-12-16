// Prints the ledger "log" of the native demo: the history of one diploma on the simulated ledger,
// the audit anchors and the result of the audit hash-chain verification. Node 20+, no dependencies.
//   node scripts/demo-native-ledger.mjs [diplomaId]      (via: make demo-native-ledger ID=...)
// Without an ID it lists the diplomas of the ITB registrar so you can pick one.
// It mints a regulator token through the backend's POST /dev/token (DEV_AUTH=1): no passwords.

const BACKEND = (process.env.BACKEND_URL ?? 'http://127.0.0.1:8080').replace(/\/+$/, '');
const API = `${BACKEND}/api/v1`;

function die(msg) {
  console.error(`\nGAGAL: ${msg}\n`);
  process.exit(1);
}

async function call(method, url, token, body) {
  let res;
  try {
    res = await fetch(url, {
      method,
      headers: { Accept: 'application/json', ...(body ? { 'Content-Type': 'application/json' } : {}), ...(token ? { Authorization: `Bearer ${token}` } : {}) },
      body: body ? JSON.stringify(body) : undefined,
    });
  } catch {
    die(`backend tidak dapat dihubungi di ${BACKEND}. Jalankan dulu: make demo-native`);
  }
  const text = await res.text();
  let json;
  try {
    json = text ? JSON.parse(text) : undefined;
  } catch {
    json = undefined;
  }
  return { status: res.status, json, text };
}

async function devToken(user) {
  const r = await call('POST', `${BACKEND}/dev/token`, null, { user });
  if (r.status === 404) die('endpoint /dev/token tidak ada: backend tidak dijalankan dengan DEV_AUTH=1 (gunakan make demo-native).');
  if (r.status !== 200 || !r.json?.access_token) die(`gagal meminta token ${user}: HTTP ${r.status} ${r.text}`);
  return r.json.access_token;
}

const pad = (s, n) => String(s ?? '-').padEnd(n);
const short = (s, n = 16) => (s && s.length > n + 4 ? `${s.slice(0, n)}...${s.slice(-4)}` : (s ?? '-'));
const line = (c = '-') => c.repeat(78);

function intro() {
  console.log(line('='));
  console.log(' LOG LEDGER (MODE DEMO NATIF)');
  console.log(line('='));
  console.log(' Ini BUKAN jaringan Hyperledger Fabric. Ledger di demo ini adalah simulasi di memori');
  console.log(' proses backend (FABRIC_MOCK=1): ID transaksi ("mocktx...") hanya penomoran simulasi,');
  console.log(' tidak ada blok, peer, orderer, atau konsensus, dan semuanya hilang saat backend berhenti.');
  console.log(' Yang nyata di sini: aturan status (ACTIVE/REVOKED/SUPERSEDED), versi, riwayat per ijazah,');
  console.log(' jangkar audit, dan rantai hash audit, dengan logika yang sama seperti kontrak cerdas.');
  console.log(line());
}

async function main() {
  const id = (process.argv[2] ?? '').trim();
  const h = await call('GET', `${BACKEND}/healthz`);
  if (h.status !== 200) die(`backend tidak sehat (HTTP ${h.status}). Cek: make demo-native-status`);
  intro();
  const reg = await devToken('regulator1');

  if (!id) {
    const itb = await devToken('itb-registrar1');
    const list = await call('GET', `${API}/diplomas`, itb);
    console.log('\nBelum ada ID ijazah. Ijazah milik ITBMSP yang tercatat:\n');
    const rows = Array.isArray(list.json) ? list.json : (list.json?.items ?? []);
    if (rows.length === 0) console.log('  (belum ada; jalankan make demo-native agar contoh dibuat)');
    for (const d of rows) console.log(`  ${pad(d.diplomaId, 28)} ${pad(d.status, 12)} versi ${d.version}`);
    console.log('\nLihat riwayatnya dengan:  make demo-native-ledger ID=<nomor referensi>\n');
  } else {
    const a = await call('GET', `${API}/admin/audit?diplomaId=${encodeURIComponent(id)}`, reg);
    if (a.status === 400) die(`format ID tidak valid: ${id}`);
    if (a.status !== 200) die(`GET /admin/audit gagal: HTTP ${a.status} ${a.text}`);
    const { history = [], entries = [], anchors = [] } = a.json;

    console.log(`\n1. RIWAYAT TRANSAKSI DI LEDGER untuk ${id}  (GetDiplomaHistory)\n`);
    if (history.length === 0) {
      console.log('   Tidak ada riwayat: nomor referensi ini tidak dikenal oleh ledger atau database.');
    } else {
      console.log(`   ${pad('#', 3)} ${pad('ID transaksi (simulasi)', 24)} ${pad('Waktu (UTC)', 22)} ${pad('Status', 12)} Versi`);
      history.forEach((x, i) => console.log(`   ${pad(i + 1, 3)} ${pad(x.txId, 24)} ${pad(x.timestamp, 22)} ${pad(x.status + (x.isDelete ? ' (dihapus)' : ''), 12)} ${x.version}`));
    }

    console.log(`\n2. ENTRI AUDIT VERIFIKASI untuk ${id}  (tanpa data pribadi; pelaku disamarkan)\n`);
    if (entries.length === 0) {
      console.log('   Belum ada verifikasi yang dicatat untuk ijazah ini.');
    } else {
      console.log(`   ${pad('seq', 5)} ${pad('Waktu', 31)} ${pad('Hasil', 12)} ${pad('Pelaku', 18)} Hash`);
      for (const e of entries) console.log(`   ${pad(e.seq, 5)} ${pad(e.at, 31)} ${pad(e.verdict, 12)} ${pad(e.actor, 18)} ${short(e.hash, 10)}`);
    }
  }

  const all = await call('GET', `${API}/admin/audit`, reg);
  const anchors = all.json?.anchors ?? [];
  console.log(`\n${id ? '3' : '1'}. JANGKAR AUDIT DI LEDGER  (AnchorAuditLog, dibuat otomatis berkala)\n`);
  if (anchors.length === 0) {
    console.log('   Belum ada jangkar. Backend menjangkar rantai audit tiap 20 detik bila ada entri baru;');
    console.log('   lakukan satu verifikasi lalu tunggu sebentar dan jalankan perintah ini lagi.');
  } else {
    console.log(`   ${pad('#', 4)} ${pad('Hash kepala rantai', 28)} Jumlah entri yang tercakup`);
    for (const x of anchors) console.log(`   ${pad(x.seq, 4)} ${pad(short(x.headHash, 20), 28)} ${x.count}`);
  }

  const c = await call('POST', `${API}/admin/audit/verify-chain`, reg);
  console.log(`\n${id ? '4' : '2'}. PEMERIKSAAN RANTAI HASH AUDIT  (hitung ulang semua entri, bandingkan dengan jangkar)\n`);
  if (c.status !== 200) {
    console.log(`   Gagal memeriksa: HTTP ${c.status} ${c.text}`);
  } else {
    const r = c.json;
    console.log(`   Hasil           : ${r.ok ? 'UTUH (OK)' : `TIDAK COCOK, entri pertama bermasalah #${r.firstBadSeq}`}`);
    console.log(`   Entri diperiksa : ${r.entries}`);
    console.log(`   Jangkar dicek   : ${r.anchorsChecked}`);
    if (r.problem) console.log(`   Masalah         : ${r.problem}`);
  }
  console.log(`\n${line()}\n`);
}

main().catch((e) => die(String(e?.message ?? e)));
