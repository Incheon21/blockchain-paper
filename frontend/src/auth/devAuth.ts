// login demo native (VITE_DEV_AUTH=1). halamannya pilih persona tapi token-nya jwt asli dari POST
// /dev/token. di build biasa DEV_AUTH selalu false jadi semua isi file ini kebuang (dicek
// scripts/check-bundle.mjs)
import { API_URL } from '../api/client';

export const DEV_AUTH = import.meta.env.VITE_DEV_AUTH === '1';
export const DEV_SESSION_KEY = 'ijazah.devToken';

export interface DevPersona {
  id: string;
  label: string;
}

// harus sama kaya realm-ijazah.demo.json sama backend/internal/devauth, ada tesnya
export const DEV_PERSONAS: DevPersona[] = [
  { id: 'regulator1', label: 'regulator1 (regulator-admin)' },
  { id: 'itb-registrar1', label: 'itb-registrar1 (institution-registrar, ITBMSP)' },
  { id: 'itb-admin1', label: 'itb-admin1 (institution-admin, ITBMSP)' },
  { id: 'univb-registrar1', label: 'univb-registrar1 (institution-registrar, UnivBMSP)' },
  { id: 'univb-admin1', label: 'univb-admin1 (institution-admin, UnivBMSP)' },
  { id: 'student-2001', label: 'student-2001 (student, NIM 13520001, Budi Santoso)' },
  { id: 'student-2002', label: 'student-2002 (student, NIM 13520002, Siti Rahmawati)' },
  { id: 'student-2003', label: 'student-2003 (student, NIM 13518005, Rizky Pratama)' },
];

// API_URL tanpa /api/v1, soalnya endpoint dev ada di luar situ
export function devTokenUrl(apiUrl: string = API_URL): string {
  return `${apiUrl.replace(/\/+$/, '').replace(/\/api\/v1$/, '')}/dev/token`;
}

export class DevLoginError extends Error {
  readonly status: number;
  constructor(status: number) {
    super(status === 0 ? 'backend unreachable' : `dev token request failed: HTTP ${status}`);
    this.name = 'DevLoginError';
    this.status = status;
  }
}

// minta token persona ke backend
export async function fetchDevToken(
  personaId: string,
  fetchImpl: typeof fetch = (...a) => fetch(...a),
): Promise<string> {
  let res: Response;
  try {
    res = await fetchImpl(devTokenUrl(), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
      body: JSON.stringify({ user: personaId }),
    });
  } catch {
    throw new DevLoginError(0);
  }
  if (!res.ok) throw new DevLoginError(res.status);
  const body = (await res.json().catch(() => ({}))) as { access_token?: unknown };
  if (typeof body.access_token !== 'string' || !body.access_token) throw new DevLoginError(502);
  return body.access_token;
}

// true kalo exp udah lewat atau ga ada
export function tokenExpired(payload: Record<string, unknown>, nowMs = Date.now()): boolean {
  const exp = payload.exp;
  return typeof exp !== 'number' || exp * 1000 <= nowMs;
}

function tokenKid(token: string): string | undefined {
  try {
    const part = token.split('.')[0];
    const b64 = part
      .replace(/-/g, '+')
      .replace(/_/g, '/')
      .padEnd(Math.ceil(part.length / 4) * 4, '=');
    const kid = (JSON.parse(atob(b64)) as { kid?: unknown }).kid;
    return typeof kid === 'string' ? kid : undefined;
  } catch {
    return undefined;
  }
}

// kunci backend ganti tiap restart, jadi token di sessionStorage bisa basi. cek dulu key id-nya
// masih dikenal apa engga, kalo engga sesinya dibuang
export async function sessionKeyKnown(
  token: string,
  fetchImpl: typeof fetch = (...a) => fetch(...a),
): Promise<boolean> {
  const kid = tokenKid(token);
  if (!kid) return false;
  try {
    const res = await fetchImpl(devTokenUrl().replace(/\/token$/, '/jwks'), {
      headers: { Accept: 'application/json' },
    });
    if (!res.ok) return false;
    const set = (await res.json()) as { keys?: { kid?: string }[] };
    return Array.isArray(set.keys) && set.keys.some((k) => k.kid === kid);
  } catch {
    return false;
  }
}
