// tiruan contracts/backend.openapi.yaml buat ngembangin frontend, datanya sintetis dan di memori.
// ada tambahan di luar openapi:
//   GET  /api/v1/diplomas/{id}/pdf
//   GET  /mock/samples/{name}.pdf      (pdf contoh yang hash-nya cocok)
//   POST /mock/reset, POST /mock/tamper
import http from 'node:http';
import crypto from 'node:crypto';
import { pathToFileURL } from 'node:url';

const PORT = Number(process.env.MOCK_PORT ?? 8081);
const BASE = '/api/v1';
const sha256 = (buf) => crypto.createHash('sha256').update(buf).digest('hex');
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// pdf satu halaman paling sederhana
export function makePdf(lines) {
  const esc = (s) => s.replace(/[\\()]/g, '\\$&');
  const text = lines.map((l, i) => `BT /F1 14 Tf 72 ${760 - i * 22} Td (${esc(l)}) Tj ET`).join('\n');
  const objs = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [3 0 R] /Count 1 >>',
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>',
    `<< /Length ${Buffer.byteLength(text)} >>\nstream\n${text}\nendstream`,
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>',
  ];
  let out = '%PDF-1.4\n';
  const offsets = [];
  objs.forEach((o, i) => {
    offsets.push(Buffer.byteLength(out));
    out += `${i + 1} 0 obj\n${o}\nendobj\n`;
  });
  const xref = Buffer.byteLength(out);
  out += `xref\n0 ${objs.length + 1}\n0000000000 65535 f \n`;
  offsets.forEach((o) => (out += `${String(o).padStart(10, '0')} 00000 n \n`));
  out += `trailer\n<< /Size ${objs.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
  return Buffer.from(out, 'latin1');
}

function diplomaPdf(d) {
  return makePdf([
    'CONTOH IJAZAH (DATA SINTETIS)',
    `Penerbit: ${d.issuerMSP}`,
    `Nomor referensi: ${d.diplomaId}`,
    `Nomor ijazah: ${d.certificateNumber}`,
    `Nama: ${d.holderName}`,
    `Program studi: ${d.program}`,
    `Versi: ${d.version}`,
  ]);
}

let db;
function seed() {
  const mk = (o) => ({
    issuedAt: '2024-07-20T08:00:00Z',
    version: 1,
    status: 'ACTIVE',
    academic: 'GRADUATED',
    evidence: 'VALID',
    replacedBy: null,
    program: 'Teknik Informatika',
    ...o,
  });
  const list = [
    mk({
      diplomaId: 'dpl-valid-0001',
      issuerMSP: 'ITBMSP',
      holderName: 'Budi Santoso',
      nim: '13520001',
      certificateNumber: 'ITB/2024/0001',
    }),
    mk({
      diplomaId: 'dpl-revoked-0002',
      issuerMSP: 'ITBMSP',
      holderName: 'Citra Lestari',
      nim: '13520003',
      certificateNumber: 'ITB/2024/0002',
      status: 'REVOKED',
    }),
    mk({
      diplomaId: 'dpl-old-0003',
      issuerMSP: 'ITBMSP',
      holderName: 'Dewi Anggraini',
      nim: '13520004',
      certificateNumber: 'ITB/2024/0003',
      status: 'SUPERSEDED',
      replacedBy: 'dpl-new-0004',
    }),
    mk({
      diplomaId: 'dpl-new-0004',
      issuerMSP: 'ITBMSP',
      holderName: 'Dewi Anggraeni',
      nim: '13520004',
      certificateNumber: 'ITB/2024/0003',
      version: 2,
      issuedAt: '2024-09-01T08:00:00Z',
    }),
    mk({
      diplomaId: 'dpl-incon-0005',
      issuerMSP: 'ITBMSP',
      holderName: 'Eko Prasetyo',
      nim: '13520005',
      certificateNumber: 'ITB/2024/0005',
      evidence: 'UNAVAILABLE',
      academic: 'INCONCLUSIVE',
    }),
    mk({
      diplomaId: 'dpl-nograd-0006',
      issuerMSP: 'ITBMSP',
      holderName: 'Fajar Nugroho',
      nim: '13520006',
      certificateNumber: 'ITB/2024/0006',
      academic: 'NOT_GRADUATED',
    }),
    mk({
      diplomaId: 'dpl-valid-0007',
      issuerMSP: 'ITBMSP',
      holderName: 'Gita Permata',
      nim: '13520002',
      certificateNumber: 'ITB/2024/0007',
      program: 'Teknik Elektro',
    }),
    mk({
      diplomaId: 'dpl-univb-0001',
      issuerMSP: 'UnivBMSP',
      holderName: 'Hana Wijaya',
      nim: 'B2001',
      certificateNumber: 'UB/2024/0001',
      program: 'Manajemen',
    }),
  ];
  const diplomas = new Map();
  for (const d of list) {
    d.pdf = diplomaPdf(d);
    d.documentHash = sha256(d.pdf);
    diplomas.set(d.diplomaId, d);
  }
  const hour = 3600_000;
  const shares = new Map([
    [
      'demo-share-valid',
      {
        token: 'demo-share-valid',
        diplomaId: 'dpl-valid-0001',
        expiresAt: new Date(Date.now() + 72 * hour).toISOString(),
        revoked: false,
      },
    ],
    [
      'demo-share-revoked',
      {
        token: 'demo-share-revoked',
        diplomaId: 'dpl-valid-0001',
        expiresAt: new Date(Date.now() + 72 * hour).toISOString(),
        revoked: true,
      },
    ],
    [
      'demo-share-expired',
      {
        token: 'demo-share-expired',
        diplomaId: 'dpl-valid-0001',
        expiresAt: new Date(Date.now() - hour).toISOString(),
        revoked: false,
      },
    ],
    [
      'demo-share-revokedid',
      {
        token: 'demo-share-revokedid',
        diplomaId: 'dpl-revoked-0002',
        expiresAt: new Date(Date.now() + 72 * hour).toISOString(),
        revoked: false,
      },
    ],
  ]);
  db = {
    diplomas,
    shares,
    issuers: [
      { mspId: 'ITBMSP', enabled: true },
      { mspId: 'UnivBMSP', enabled: true },
    ],
    keys: [
      {
        issuerMSP: 'ITBMSP',
        keyId: 'oracle-itb-1',
        publicKey: 'dGVzdC1wdWJsaWMta2V5LWl0Yi0xLXN5bnRoZXRpYw==',
        revoked: false,
      },
      {
        issuerMSP: 'UnivBMSP',
        keyId: 'oracle-univb-1',
        publicKey: 'dGVzdC1wdWJsaWMta2V5LXVuaXZiLTEtc3ludGhldGlj',
        revoked: false,
      },
    ],
    audit: [],
    anchors: [],
  };
  appendAudit({ kind: 'ISSUE', actor: 'actor-7f3a', diplomaId: 'dpl-valid-0001' });
  appendAudit({ kind: 'ISSUE', actor: 'actor-7f3a', diplomaId: 'dpl-revoked-0002' });
  appendAudit({ kind: 'REVOKE', actor: 'actor-91c2', diplomaId: 'dpl-revoked-0002' });
  appendAudit({ kind: 'VERIFY', actor: 'anon-1b9e', diplomaId: 'dpl-valid-0001', verdict: 'VALID' });
  anchor();
}

function entryHash(e) {
  return sha256(JSON.stringify([e.seq, e.kind, e.actor, e.diplomaId, e.verdict ?? '', e.at, e.prevHash]));
}
function appendAudit({ kind, actor, diplomaId, verdict }) {
  const prev = db.audit[db.audit.length - 1];
  const e = {
    seq: db.audit.length + 1,
    kind,
    actor,
    diplomaId,
    verdict,
    at: new Date().toISOString(),
    prevHash: prev ? prev.hash : '0'.repeat(64),
  };
  e.hash = entryHash(e);
  db.audit.push(e);
}
function anchor() {
  const head = db.audit[db.audit.length - 1];
  db.anchors.push({
    seq: db.anchors.length + 1,
    hash: head.hash,
    count: db.audit.length,
    txId: sha256(`anchor${db.anchors.length}`).slice(0, 16),
    at: new Date().toISOString(),
  });
}
const pseudonym = (sub) => `actor-${sha256(sub ?? 'anon').slice(0, 4)}`;

// urutan putusan sama kaya di openapi
export function computeVerify(d, digest) {
  const verifiedAt = new Date().toISOString();
  const network = 'channel diplomas @ peer0.itb.local (mock)';
  if (!d) {
    return {
      verdict: 'NOT_FOUND',
      checks: {
        found: false,
        documentMatch: false,
        registryStatus: null,
        issuerRegistered: true,
        issuerEnabled: true,
        academicEvidence: 'UNAVAILABLE',
        academicStatus: 'INCONCLUSIVE',
        replacedBy: null,
        version: null,
      },
      message: 'Ijazah tidak ditemukan. | Diploma not found.',
      verifiedAt,
      network,
    };
  }
  const issuer = db.issuers.find((i) => i.mspId === d.issuerMSP);
  const match = digest === d.documentHash;
  let verdict;
  if (d.status === 'REVOKED') verdict = 'REVOKED';
  else if (d.status === 'SUPERSEDED') verdict = 'SUPERSEDED';
  else if (!match) verdict = 'INVALID';
  else if (d.evidence !== 'VALID') verdict = 'INCONCLUSIVE';
  else if (d.academic !== 'GRADUATED') verdict = 'INVALID';
  else verdict = 'VALID';
  const messages = {
    VALID: 'Ijazah asli dan berlaku. | The diploma is genuine and in force.',
    INVALID: 'Ijazah tidak valid. | The diploma is not valid.',
    REVOKED: 'Ijazah dicabut. | The diploma was revoked.',
    SUPERSEDED: 'Ijazah sudah diganti. | The diploma was superseded.',
    INCONCLUSIVE: 'Belum dapat dipastikan. | Cannot be confirmed.',
  };
  return {
    verdict,
    checks: {
      found: true,
      documentMatch: match,
      registryStatus: d.status,
      issuerRegistered: Boolean(issuer),
      issuerEnabled: Boolean(issuer?.enabled),
      academicEvidence: d.evidence,
      academicStatus: d.academic,
      replacedBy: d.replacedBy,
      version: d.version,
    },
    message: messages[verdict],
    verifiedAt,
    network,
  };
}

const publicView = (d) => ({
  diplomaId: d.diplomaId,
  issuerMSP: d.issuerMSP,
  version: d.version,
  status: d.status,
  documentHash: d.documentHash,
  issuedAt: d.issuedAt,
  holderName: d.holderName,
  certificateNumber: d.certificateNumber,
});

function newId() {
  return `dpl-${crypto.randomBytes(5).toString('hex')}`;
}

function parseAuth(req) {
  const h = req.headers.authorization;
  if (!h?.startsWith('Bearer ')) return null;
  try {
    const p = JSON.parse(Buffer.from(h.slice(7).split('.')[1], 'base64url').toString('utf8'));
    return { sub: p.sub, roles: p.realm_access?.roles ?? [], msp: p.msp, nim: p.nim };
  } catch {
    return null;
  }
}

class HttpError extends Error {
  constructor(status, body) {
    super(body?.message ?? String(status));
    this.status = status;
    this.body = body;
  }
}
const need = (u, ...roles) => {
  if (!u) throw new HttpError(401, { message: 'unauthenticated' });
  if (!roles.some((r) => u.roles.includes(r))) throw new HttpError(403, { message: 'forbidden' });
  return u;
};

// hasilnya tergantung input, biar semua tampilan error bisa dicoba
async function simulateIssuance(claims) {
  await sleep(900);
  if (claims.nim === '99999999')
    throw new HttpError(502, { message: 'ledger or oracle unavailable (mock: NIM 99999999)' });
  if (claims.nim === '00000000')
    throw new HttpError(422, { code: 'E_ATTESTATION_NO_RECORD', reason: 'UNKNOWN_STUDENT' });
  if (/mismatch/i.test(claims.name))
    throw new HttpError(422, { code: 'E_ATTESTATION_NOT_GRADUATED', reason: 'CLAIMS_MISMATCH' });
  if (/belum/i.test(claims.program))
    throw new HttpError(422, { code: 'E_ATTESTATION_NOT_GRADUATED', reason: 'NOT_YET_GRADUATED' });
}

function validClaims(c) {
  return (
    c &&
    ['name', 'nim', 'program', 'graduationDate', 'certificateNumber'].every(
      (k) => typeof c[k] === 'string' && c[k].trim(),
    )
  );
}

async function route(req, url, body, user) {
  const m = req.method;
  const path = url.pathname.slice(BASE.length);
  let r;

  if (m === 'POST' && path === '/verify') {
    if (!body?.issuerMSP || !body?.diplomaId || !body?.documentDigest)
      throw new HttpError(400, { message: 'bad request' });
    const d = db.diplomas.get(body.diplomaId);
    const res = computeVerify(
      d && d.issuerMSP === body.issuerMSP ? d : undefined,
      String(body.documentDigest).toLowerCase(),
    );
    appendAudit({
      kind: 'VERIFY',
      actor: `anon-${sha256(req.socket.remoteAddress ?? '').slice(0, 4)}`,
      diplomaId: body.diplomaId,
      verdict: res.verdict,
    });
    return [200, res];
  }

  if ((r = path.match(/^\/share\/([^/]+)$/)) && m === 'GET') {
    const s = db.shares.get(decodeURIComponent(r[1]));
    if (!s || s.revoked || new Date(s.expiresAt) <= new Date())
      throw new HttpError(404, { message: 'unknown, expired, or revoked' });
    const d = db.diplomas.get(s.diplomaId);
    return [
      200,
      {
        result: computeVerify(d, d.documentHash),
        expiresAt: s.expiresAt,
        pdfUrl: `${BASE}/share/${encodeURIComponent(s.token)}/pdf`,
      },
    ];
  }
  if ((r = path.match(/^\/share\/([^/]+)\/pdf$/)) && m === 'GET') {
    const s = db.shares.get(decodeURIComponent(r[1]));
    if (!s || s.revoked || new Date(s.expiresAt) <= new Date())
      throw new HttpError(404, { message: 'unknown, expired, or revoked' });
    return [200, db.diplomas.get(s.diplomaId).pdf, 'application/pdf'];
  }

  if (path === '/diplomas' && m === 'GET') {
    const u = need(user, 'institution-registrar', 'institution-admin');
    return [200, [...db.diplomas.values()].filter((d) => d.issuerMSP === u.msp).map(publicView)];
  }
  if (path === '/diplomas' && m === 'POST') {
    const u = need(user, 'institution-registrar');
    if (!validClaims(body?.claims)) throw new HttpError(400, { message: 'invalid claims' });
    await simulateIssuance(body.claims);
    const c = body.claims;
    const d = {
      diplomaId: newId(),
      issuerMSP: u.msp,
      version: 1,
      status: 'ACTIVE',
      issuedAt: new Date().toISOString(),
      holderName: c.name,
      nim: c.nim,
      certificateNumber: c.certificateNumber,
      program: c.program,
      academic: 'GRADUATED',
      evidence: 'VALID',
      replacedBy: null,
    };
    d.pdf = diplomaPdf(d);
    d.documentHash = sha256(d.pdf);
    db.diplomas.set(d.diplomaId, d);
    appendAudit({ kind: 'ISSUE', actor: pseudonym(u.sub), diplomaId: d.diplomaId });
    return [201, publicView(d)];
  }
  if ((r = path.match(/^\/diplomas\/([^/]+)\/revoke$/)) && m === 'POST') {
    const u = need(user, 'institution-admin');
    const d = db.diplomas.get(decodeURIComponent(r[1]));
    if (!d || d.issuerMSP !== u.msp) throw new HttpError(404, { message: 'not found' });
    if (!['ADMIN_ERROR', 'FRAUD_CONFIRMED', 'DOCUMENT_REISSUED'].includes(body?.reasonCode))
      throw new HttpError(400, { message: 'bad reasonCode' });
    if (d.status !== 'ACTIVE') throw new HttpError(422, { code: 'E_INVALID_STATE' });
    await sleep(600);
    d.status = 'REVOKED';
    appendAudit({ kind: 'REVOKE', actor: pseudonym(u.sub), diplomaId: d.diplomaId });
    return [200, publicView(d)];
  }
  if ((r = path.match(/^\/diplomas\/([^/]+)\/replace$/)) && m === 'POST') {
    const u = need(user, 'institution-admin');
    const old = db.diplomas.get(decodeURIComponent(r[1]));
    if (!old || old.issuerMSP !== u.msp) throw new HttpError(404, { message: 'not found' });
    if (!validClaims(body?.claims) || !body?.reasonCode) throw new HttpError(400, { message: 'invalid' });
    if (old.status !== 'ACTIVE') throw new HttpError(422, { code: 'E_INVALID_STATE' });
    await simulateIssuance(body.claims);
    const c = body.claims;
    const d = {
      ...old,
      diplomaId: newId(),
      version: old.version + 1,
      issuedAt: new Date().toISOString(),
      holderName: c.name,
      nim: c.nim,
      certificateNumber: c.certificateNumber,
      program: c.program,
      replacedBy: null,
    };
    d.pdf = diplomaPdf(d);
    d.documentHash = sha256(d.pdf);
    old.status = 'SUPERSEDED';
    old.replacedBy = d.diplomaId;
    db.diplomas.set(d.diplomaId, d);
    appendAudit({ kind: 'REPLACE', actor: pseudonym(u.sub), diplomaId: d.diplomaId });
    return [200, publicView(d)];
  }
  if ((r = path.match(/^\/diplomas\/([^/]+)\/pdf$/)) && m === 'GET') {
    const u = need(user, 'institution-registrar', 'institution-admin');
    const d = db.diplomas.get(decodeURIComponent(r[1]));
    if (!d || d.issuerMSP !== u.msp) throw new HttpError(404, { message: 'not found' });
    return [200, d.pdf, 'application/pdf'];
  }

  if (path === '/me/diplomas' && m === 'GET') {
    const u = need(user, 'student');
    return [200, [...db.diplomas.values()].filter((d) => d.nim === u.nim).map(publicView)];
  }
  if ((r = path.match(/^\/me\/diplomas\/([^/]+)\/share$/)) && m === 'POST') {
    const u = need(user, 'student');
    const d = db.diplomas.get(decodeURIComponent(r[1]));
    if (!d || d.nim !== u.nim) throw new HttpError(404, { message: 'not found' });
    const h = body?.expiresInHours;
    if (!Number.isInteger(h) || h < 1 || h > 720)
      throw new HttpError(400, { message: 'expiresInHours must be 1..720' });
    const token = crypto.randomBytes(18).toString('base64url');
    const expiresAt = new Date(Date.now() + h * 3600_000).toISOString();
    db.shares.set(token, { token, diplomaId: d.diplomaId, expiresAt, revoked: false, owner: u.nim });
    return [201, { token, expiresAt }];
  }
  if ((r = path.match(/^\/me\/shares\/([^/]+)$/)) && m === 'DELETE') {
    const u = need(user, 'student');
    const s = db.shares.get(decodeURIComponent(r[1]));
    if (!s || (s.owner && s.owner !== u.nim)) throw new HttpError(404, { message: 'not found' });
    s.revoked = true;
    return [204, null];
  }

  if (path === '/admin/issuers' && m === 'GET') return (need(user, 'regulator-admin'), [200, db.issuers]);
  if (path === '/admin/issuers' && m === 'POST') {
    need(user, 'regulator-admin');
    if (!body?.mspId) throw new HttpError(400, { message: 'mspId required' });
    if (db.issuers.some((i) => i.mspId === body.mspId)) throw new HttpError(422, { code: 'E_EXISTS' });
    db.issuers.push({ mspId: body.mspId, enabled: true });
    return [201, { mspId: body.mspId, enabled: true }];
  }
  if ((r = path.match(/^\/admin\/issuers\/([^/]+)$/)) && m === 'PATCH') {
    need(user, 'regulator-admin');
    const i = db.issuers.find((x) => x.mspId === decodeURIComponent(r[1]));
    if (!i) throw new HttpError(422, { code: 'E_ISSUER_UNKNOWN' });
    if (typeof body?.enabled !== 'boolean') throw new HttpError(400, { message: 'enabled required' });
    i.enabled = body.enabled;
    return [200, i];
  }
  if (path === '/admin/oracle-keys' && m === 'GET') return (need(user, 'regulator-admin'), [200, db.keys]);
  if (path === '/admin/oracle-keys' && m === 'POST') {
    need(user, 'regulator-admin');
    if (!body?.issuerMSP || !body?.keyId) throw new HttpError(400, { message: 'issuerMSP and keyId required' });
    if (!db.issuers.some((i) => i.mspId === body.issuerMSP)) throw new HttpError(422, { code: 'E_ISSUER_UNKNOWN' });
    if (db.keys.some((k) => k.issuerMSP === body.issuerMSP && k.keyId === body.keyId))
      throw new HttpError(422, { code: 'E_EXISTS' });
    const k = {
      issuerMSP: body.issuerMSP,
      keyId: body.keyId,
      publicKey: body.publicKey || crypto.randomBytes(32).toString('base64'),
      revoked: false,
    };
    db.keys.push(k);
    return [201, k];
  }
  if ((r = path.match(/^\/admin\/oracle-keys\/([^/]+)\/([^/]+)$/)) && m === 'DELETE') {
    need(user, 'regulator-admin');
    const k = db.keys.find((x) => x.issuerMSP === decodeURIComponent(r[1]) && x.keyId === decodeURIComponent(r[2]));
    if (!k) throw new HttpError(422, { code: 'E_NOT_FOUND' });
    k.revoked = true;
    return [204, null];
  }
  if (path === '/admin/audit' && m === 'GET') {
    need(user, 'regulator-admin');
    const id = url.searchParams.get('diplomaId');
    return [200, { entries: id ? db.audit.filter((e) => e.diplomaId === id) : db.audit, anchors: db.anchors }];
  }
  if (path === '/admin/audit/verify-chain' && m === 'POST') {
    need(user, 'regulator-admin');
    let prev = '0'.repeat(64);
    for (const e of db.audit) {
      if (e.prevHash !== prev || entryHash(e) !== e.hash) return [200, { ok: false, firstBadSeq: e.seq }];
      prev = e.hash;
    }
    const a = db.anchors[db.anchors.length - 1];
    if (a && db.audit[a.count - 1]?.hash !== a.hash) return [200, { ok: false, firstBadSeq: a.count }];
    return [200, { ok: true }];
  }
  if ((r = path.match(/^\/admin\/erasure\/([^/]+)$/)) && m === 'POST') {
    const u = need(user, 'regulator-admin', 'institution-admin');
    const d = db.diplomas.get(decodeURIComponent(r[1]));
    if (!d) throw new HttpError(404, { message: 'not found' });
    if (u.roles.includes('institution-admin') && !u.roles.includes('regulator-admin') && d.issuerMSP !== u.msp)
      throw new HttpError(404, { message: 'not found' });
    d.holderName = undefined;
    d.nim = undefined;
    appendAudit({ kind: 'ERASE', actor: pseudonym(u.sub), diplomaId: d.diplomaId });
    return [200, { erased: true }];
  }
  throw new HttpError(404, { message: 'no such endpoint' });
}

const CORS = {
  'Access-Control-Allow-Origin': '*',
  'Access-Control-Allow-Headers': 'Authorization, Content-Type',
  'Access-Control-Allow-Methods': 'GET, POST, PATCH, DELETE, OPTIONS',
};

export function createServer() {
  seed();
  return http.createServer(async (req, res) => {
    const send = (status, payload, type = 'application/json') => {
      const buf = payload === null ? null : Buffer.isBuffer(payload) ? payload : Buffer.from(JSON.stringify(payload));
      res.writeHead(status, { ...CORS, ...(buf ? { 'Content-Type': type } : {}) });
      res.end(buf);
    };
    if (req.method === 'OPTIONS') return send(204, null);
    try {
      const url = new URL(req.url ?? '/', 'http://localhost');
      if (url.pathname === '/mock/reset' && req.method === 'POST') {
        seed();
        return send(200, { ok: true });
      }
      if (url.pathname === '/mock/tamper' && req.method === 'POST') {
        if (db.audit[1]) db.audit[1].diplomaId = 'dpl-tampered';
        return send(200, { ok: true });
      }
      if (url.pathname === '/mock/anchor' && req.method === 'POST') {
        anchor();
        return send(200, { ok: true });
      }
      const sample = url.pathname.match(/^\/mock\/samples\/([\w-]+)\.pdf$/);
      if (sample && req.method === 'GET') {
        const d = db.diplomas.get(sample[1]);
        if (!d) return send(404, { message: 'no sample' });
        return send(200, d.pdf, 'application/pdf');
      }
      if (url.pathname === '/mock' || url.pathname === '/mock/') {
        res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', ...CORS });
        return res.end(
          `<h1>Mock API</h1><p>Sample PDFs (SHA-256 matches the fixtures):</p><ul>${[...db.diplomas.keys()].map((k) => `<li><a href="/mock/samples/${k}.pdf">${k}.pdf</a></li>`).join('')}</ul>`,
        );
      }
      if (!url.pathname.startsWith(BASE)) return send(404, { message: 'not found' });
      let body;
      if (req.method === 'POST' || req.method === 'PATCH' || req.method === 'PUT') {
        const chunks = [];
        for await (const c of req) chunks.push(c);
        const raw = Buffer.concat(chunks).toString('utf8');
        if (raw) {
          try {
            body = JSON.parse(raw);
          } catch {
            throw new HttpError(400, { message: 'invalid JSON' });
          }
        }
      }
      const [status, payload, type] = await route(req, url, body, parseAuth(req));
      send(status, payload, type);
    } catch (e) {
      if (e instanceof HttpError) return send(e.status, e.body ?? { message: e.message });
      console.error(e);
      send(500, { message: 'mock server error' });
    }
  });
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  createServer().listen(PORT, () => {
    console.log(`[mock-api] http://localhost:${PORT}${BASE}  (sample PDFs: http://localhost:${PORT}/mock)`);
  });
}
