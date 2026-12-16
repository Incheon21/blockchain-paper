// Native-demo login (VITE_DEV_AUTH=1, npm run dev:native). The page shows a persona picker like the mock
// login, but the token is a REAL signed JWT from the backend's POST /dev/token (backend started with
// DEV_AUTH=1 and FABRIC_MOCK=1), and every API call carries it. There are no passwords: this demonstrates
// nothing about real sign-in. In a normal build VITE_DEV_AUTH is unset, DEV_AUTH is the constant false and
// everything in this file is removed by tree shaking (checked by scripts/check-bundle-no-dev.mjs).
import { API_URL } from '../api/client';

export const DEV_AUTH = import.meta.env.VITE_DEV_AUTH === '1';
export const DEV_SESSION_KEY = 'ijazah.devToken';

export interface DevPersona {
  id: string;
  label: string;
}

/** Same users as infra/keycloak/realm-ijazah.demo.json and backend/internal/devauth (a test compares them). */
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

/** The backend origin: API_URL without its /api/v1 suffix (the dev endpoints live outside /api/v1). */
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

/** Ask the backend for a signed token for a persona. */
export async function fetchDevToken(personaId: string, fetchImpl: typeof fetch = (...a) => fetch(...a)): Promise<string> {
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

/** True when the JWT's exp claim is in the past (or missing). */
export function tokenExpired(payload: Record<string, unknown>, nowMs = Date.now()): boolean {
  const exp = payload.exp;
  return typeof exp !== 'number' || exp * 1000 <= nowMs;
}

function tokenKid(token: string): string | undefined {
  try {
    const part = token.split('.')[0];
    const b64 = part.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(part.length / 4) * 4, '=');
    const kid = (JSON.parse(atob(b64)) as { kid?: unknown }).kid;
    return typeof kid === 'string' ? kid : undefined;
  } catch {
    return undefined;
  }
}

/**
 * The backend signs with an in-memory key that changes on every restart, so a token kept in sessionStorage
 * is useless after `make demo-native` restarts the backend. Ask the backend's key set whether it still knows
 * the token's key id; if not (or the backend is unreachable) the stored session is dropped.
 */
export async function sessionKeyKnown(token: string, fetchImpl: typeof fetch = (...a) => fetch(...a)): Promise<boolean> {
  const kid = tokenKid(token);
  if (!kid) return false;
  try {
    const res = await fetchImpl(devTokenUrl().replace(/\/token$/, '/jwks'), { headers: { Accept: 'application/json' } });
    if (!res.ok) return false;
    const set = (await res.json()) as { keys?: { kid?: string }[] };
    return Array.isArray(set.keys) && set.keys.some((k) => k.kid === kid);
  } catch {
    return false;
  }
}
