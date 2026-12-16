import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { UserManager, WebStorageStateStore, type User } from 'oidc-client-ts';
import { decodeJwtPayload, homeFor, userFromToken, type SessionUser } from './roles';
import { MOCK_PERSONAS, mockToken } from './mock';
import { DEV_AUTH, DEV_PERSONAS, DEV_SESSION_KEY, fetchDevToken, sessionKeyKnown, tokenExpired } from './devAuth';

export const MOCK_AUTH = import.meta.env.VITE_MOCK_AUTH === '1';
const AUTHORITY = (import.meta.env.VITE_OIDC_AUTHORITY as string | undefined) ?? 'http://localhost:8180/realms/ijazah';
const CLIENT_ID = (import.meta.env.VITE_OIDC_CLIENT_ID as string | undefined) ?? 'frontend';
const MOCK_KEY = 'ijazah.mockPersona';

export type AuthStatus = 'loading' | 'anonymous' | 'authenticated';

export interface AuthContextValue {
  status: AuthStatus;
  user: SessionUser | null;
  mock: boolean;
  /** Native demo: persona picker, but the token is a real one from the backend's /dev/token. */
  devAuth: boolean;
  /** Real mode: redirect to Keycloak. Mock mode: pass a persona id. */
  login: (opts?: { returnTo?: string; personaId?: string }) => Promise<void>;
  logout: () => Promise<void>;
  getToken: () => string | null;
  /** Used by /auth/callback to finish the code flow; resolves to the path to return to. */
  completeLogin: () => Promise<string>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

function createManager(): UserManager {
  return new UserManager({
    authority: AUTHORITY,
    client_id: CLIENT_ID,
    redirect_uri: `${window.location.origin}/auth/callback`,
    post_logout_redirect_uri: window.location.origin,
    response_type: 'code', // authorization code + PKCE (S256), public client, no secret
    scope: 'openid profile',
    automaticSilentRenew: true,
    userStore: new WebStorageStateStore({ store: window.sessionStorage }),
  });
}

function devUser(): SessionUser | null {
  const raw = sessionStorage.getItem(DEV_SESSION_KEY);
  if (!raw) return null;
  if (tokenExpired(decodeJwtPayload(raw))) {
    sessionStorage.removeItem(DEV_SESSION_KEY);
    return null;
  }
  return userFromToken(raw);
}

function mockUser(personaId: string | null): SessionUser | null {
  const p = MOCK_PERSONAS.find((x) => x.id === personaId);
  return p ? userFromToken(mockToken(p)) : null;
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<AuthStatus>('loading');
  const [user, setUser] = useState<SessionUser | null>(null);
  const tokenRef = useRef<string | null>(null);
  const manager = useMemo(() => (MOCK_AUTH || DEV_AUTH ? null : createManager()), []);
  const getToken = useCallback(() => tokenRef.current, []);

  const apply = useCallback((u: SessionUser | null) => {
    tokenRef.current = u?.accessToken ?? null;
    setUser(u);
    setStatus(u ? 'authenticated' : 'anonymous');
  }, []);

  const fromOidc = (u: User | null): SessionUser | null => (u && !u.expired ? userFromToken(u.access_token) : null);

  useEffect(() => {
    if (MOCK_AUTH) {
      apply(mockUser(sessionStorage.getItem(MOCK_KEY)));
      return;
    }
    if (DEV_AUTH) {
      const restored = devUser();
      if (!restored) {
        apply(null);
        return;
      }
      // The backend's signing key is regenerated on every restart: drop a session it can no longer verify.
      let alive = true;
      void sessionKeyKnown(restored.accessToken).then((known) => {
        if (!alive) return;
        if (!known) sessionStorage.removeItem(DEV_SESSION_KEY);
        apply(known ? restored : null);
      });
      return () => {
        alive = false;
      };
    }
    if (!manager) return;
    let alive = true;
    manager
      .getUser()
      .then((u) => alive && apply(fromOidc(u)))
      .catch(() => alive && apply(null));
    const onLoaded = (u: User) => apply(fromOidc(u));
    const onGone = () => apply(null);
    manager.events.addUserLoaded(onLoaded);
    manager.events.addUserUnloaded(onGone);
    manager.events.addAccessTokenExpired(onGone);
    return () => {
      alive = false;
      manager.events.removeUserLoaded(onLoaded);
      manager.events.removeUserUnloaded(onGone);
      manager.events.removeAccessTokenExpired(onGone);
    };
  }, [manager, apply]);

  const value = useMemo<AuthContextValue>(
    () => ({
      status,
      user,
      mock: MOCK_AUTH,
      devAuth: DEV_AUTH,
      getToken,
      async login(opts) {
        if (DEV_AUTH) {
          const token = await fetchDevToken(opts?.personaId ?? DEV_PERSONAS[0].id);
          sessionStorage.setItem(DEV_SESSION_KEY, token);
          apply(userFromToken(token));
          return;
        }
        if (MOCK_AUTH) {
          const id = opts?.personaId ?? MOCK_PERSONAS[0].id;
          sessionStorage.setItem(MOCK_KEY, id);
          apply(mockUser(id));
          return;
        }
        await manager?.signinRedirect({ state: { returnTo: opts?.returnTo ?? '/' } });
      },
      async logout() {
        if (DEV_AUTH) {
          sessionStorage.removeItem(DEV_SESSION_KEY);
          apply(null);
          return;
        }
        if (MOCK_AUTH) {
          sessionStorage.removeItem(MOCK_KEY);
          apply(null);
          return;
        }
        apply(null);
        await manager?.signoutRedirect();
      },
      async completeLogin() {
        if (!manager) return homeFor(user);
        const u = await manager.signinRedirectCallback();
        const su = fromOidc(u);
        apply(su);
        const returnTo = (u.state as { returnTo?: string } | undefined)?.returnTo;
        return returnTo && returnTo !== '/' ? returnTo : homeFor(su);
      },
    }),
    [status, user, manager, apply, getToken],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used inside AuthProvider');
  return ctx;
}

export { AuthContext };
