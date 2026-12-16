import type { Role } from '../api/types';
import { ROLES } from '../api/types';

export interface SessionUser {
  sub: string;
  name: string;
  roles: Role[];
  msp?: string;
  nim?: string;
  accessToken: string;
}

export function hasAnyRole(user: Pick<SessionUser, 'roles'> | null | undefined, allowed: readonly Role[]): boolean {
  if (!user) return false;
  return allowed.some((r) => user.roles.includes(r));
}

export function decodeJwtPayload(token: string): Record<string, unknown> {
  const part = token.split('.')[1];
  if (!part) return {};
  try {
    const b64 = part.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(part.length / 4) * 4, '=');
    const json = new TextDecoder().decode(Uint8Array.from(atob(b64), (c) => c.charCodeAt(0)));
    return JSON.parse(json) as Record<string, unknown>;
  } catch {
    return {};
  }
}

/** Build a SessionUser from a Keycloak access token (roles in realm_access.roles, custom `msp` and `nim` claims). */
export function userFromToken(accessToken: string): SessionUser {
  const p = decodeJwtPayload(accessToken);
  const realm = (p.realm_access as { roles?: unknown } | undefined)?.roles;
  const roles = (Array.isArray(realm) ? realm : []).filter((r): r is Role => ROLES.includes(r as Role));
  const str = (v: unknown) => (typeof v === 'string' && v ? v : undefined);
  return {
    sub: str(p.sub) ?? '',
    name: str(p.name) ?? str(p.preferred_username) ?? '',
    roles,
    msp: str(p.msp),
    nim: str(p.nim),
    accessToken,
  };
}

/** Landing page for a user, by highest-privilege role. */
export function homeFor(user: Pick<SessionUser, 'roles'> | null | undefined): string {
  if (!user) return '/verify';
  if (user.roles.includes('regulator-admin')) return '/regulator';
  if (user.roles.includes('institution-registrar') || user.roles.includes('institution-admin')) return '/institution';
  if (user.roles.includes('student')) return '/student';
  return '/verify';
}
