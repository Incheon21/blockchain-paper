import { readFileSync, existsSync } from 'node:fs';
import { resolve } from 'node:path';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApi } from '../api/client';
import { renderApp, fakeAuth } from '../test/utils';
import { Layout } from '../components/Layout';
import { DEV_AUTH, DEV_PERSONAS, DevLoginError, devTokenUrl, fetchDevToken, tokenExpired } from './devAuth';

const b64url = (o: unknown) => btoa(JSON.stringify(o)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
// token tanpa tanda tangan, frontend cuma baca payload-nya
function fakeJwt(payload: Record<string, unknown>): string {
  return `${b64url({ alg: 'RS256', kid: 'dev-x' })}.${b64url(payload)}.sig`;
}
const regulatorToken = () =>
  fakeJwt({
    sub: 'dev-regulator1',
    name: 'Regulator Admin Uji',
    realm_access: { roles: ['regulator-admin'] },
    msp: 'RegulatorMSP',
    exp: Math.floor(Date.now() / 1000) + 3600,
  });

describe('devAuth helpers', () => {
  it('is off unless VITE_DEV_AUTH=1', () => {
    expect(DEV_AUTH).toBe(false);
  });

  it('derives the dev token URL from the API URL', () => {
    expect(devTokenUrl('http://localhost:8080/api/v1')).toBe('http://localhost:8080/dev/token');
    expect(devTokenUrl('http://localhost:8080/api/v1/')).toBe('http://localhost:8080/dev/token');
    expect(devTokenUrl('http://x:9/api/v1')).toBe('http://x:9/dev/token');
  });

  it('POSTs {"user": id} and returns the access token', async () => {
    const f = vi
      .fn()
      .mockResolvedValue(
        new Response(JSON.stringify({ access_token: 'TOKEN123', token_type: 'Bearer' }), { status: 200 }),
      );
    await expect(fetchDevToken('itb-registrar1', f as unknown as typeof fetch)).resolves.toBe('TOKEN123');
    const [url, init] = f.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('http://localhost:8080/dev/token');
    expect(init.method).toBe('POST');
    expect(JSON.parse(init.body as string)).toEqual({ user: 'itb-registrar1' });
  });

  it('reports an unreachable backend and non-2xx answers as DevLoginError', async () => {
    await expect(
      fetchDevToken('x', vi.fn().mockRejectedValue(new TypeError('fail')) as unknown as typeof fetch),
    ).rejects.toMatchObject({ status: 0 });
    await expect(
      fetchDevToken('x', vi.fn().mockResolvedValue(new Response('{}', { status: 404 })) as unknown as typeof fetch),
    ).rejects.toBeInstanceOf(DevLoginError);
    await expect(
      fetchDevToken('x', vi.fn().mockResolvedValue(new Response('{}', { status: 200 })) as unknown as typeof fetch),
    ).rejects.toMatchObject({ status: 502 });
  });

  it('treats a missing or past exp as expired', () => {
    expect(tokenExpired({})).toBe(true);
    expect(tokenExpired({ exp: 1 })).toBe(true);
    expect(tokenExpired({ exp: Math.floor(Date.now() / 1000) + 60 })).toBe(false);
  });

  it('offers the same personas as the Docker demo realm', () => {
    const file = resolve(__dirname, '../../../infra/keycloak/realm-ijazah.demo.json');
    if (!existsSync(file)) return; // frontend bisa aja di-checkout sendirian
    const realm = JSON.parse(readFileSync(file, 'utf8')) as { users: { username: string }[] };
    expect(DEV_PERSONAS.map((p) => p.id).sort()).toEqual(realm.users.map((u) => u.username).sort());
  });
});

describe('dev banner', () => {
  const layout = (extra: Parameters<typeof fakeAuth>[1]) =>
    renderApp(<Layout />, { path: '/', route: '/', auth: fakeAuth(null, extra), extraRoutes: undefined });

  it('is shown in native dev mode, with its own wording', () => {
    layout({ mock: false, devAuth: true });
    expect(screen.getByRole('note')).toHaveTextContent(/MODE DEMO NATIF/);
  });

  it('is still shown in mock mode (unchanged text)', () => {
    layout({ mock: true, devAuth: false });
    expect(screen.getByRole('note')).toHaveTextContent(/MODE PENGEMBANGAN/);
  });

  it('is absent in a normal (Keycloak) build', () => {
    layout({ mock: false, devAuth: false });
    expect(screen.queryByRole('note')).not.toBeInTheDocument();
  });
});

describe('persona login with VITE_DEV_AUTH=1 (fetch mocked)', () => {
  beforeEach(() => {
    vi.stubEnv('VITE_DEV_AUTH', '1');
    vi.resetModules();
  });
  afterEach(() => {
    vi.unstubAllEnvs();
    vi.unstubAllGlobals();
    vi.resetModules();
  });

  async function mount() {
    const { AuthProvider, useAuth } = await import('./AuthProvider');
    const { LoginPage } = await import('../pages/LoginPage');
    const { createApi: freshCreateApi } = await import('../api/client');
    const { I18nProvider } = await import('../i18n');
    let authRef: ReturnType<typeof useAuth> | null = null;
    function Probe() {
      authRef = useAuth();
      return null;
    }
    render(
      <I18nProvider initial="id">
        <AuthProvider>
          <Probe />
          <MemoryRouter initialEntries={['/login']}>
            <Routes>
              <Route path="/login" element={<LoginPage />} />
              <Route path="/regulator" element={<div>REGULATOR HOME</div>} />
              <Route path="/institution" element={<div>INSTITUTION HOME</div>} />
            </Routes>
          </MemoryRouter>
        </AuthProvider>
      </I18nProvider>,
    );
    return { auth: () => authRef!, freshCreateApi };
  }

  it('shows all eight personas, fetches a real token from /dev/token and uses it for API calls', async () => {
    const calls: { url: string; init?: RequestInit }[] = [];
    const token = regulatorToken();
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string, init?: RequestInit) => {
        calls.push({ url, init });
        if (url.endsWith('/dev/token')) return new Response(JSON.stringify({ access_token: token }), { status: 200 });
        return new Response(JSON.stringify({ entries: [] }), { status: 200 });
      }),
    );
    const { auth, freshCreateApi } = await mount();
    const select = await screen.findByLabelText('Masuk sebagai');
    expect(select.querySelectorAll('option')).toHaveLength(8);
    expect(screen.getByText(/BUKAN Keycloak/)).toBeInTheDocument();

    await userEvent.selectOptions(select, 'regulator1');
    await userEvent.click(screen.getByRole('button', { name: 'Masuk' }));

    expect(await screen.findByText('REGULATOR HOME')).toBeInTheDocument();
    expect(calls[0].url).toBe('http://localhost:8080/dev/token');
    expect(JSON.parse(calls[0].init!.body as string)).toEqual({ user: 'regulator1' });
    expect(auth().status).toBe('authenticated');
    expect(auth().user?.roles).toEqual(['regulator-admin']);
    expect(auth().getToken()).toBe(token);
    expect(sessionStorage.getItem('ijazah.devToken')).toBe(token);

    // abis itu token-nya dipake manggil backend
    const api = freshCreateApi(auth().getToken);
    await api.audit();
    const call = calls.find((c) => c.url.endsWith('/admin/audit'))!;
    expect((call.init!.headers as Record<string, string>).Authorization).toBe(`Bearer ${token}`);

    // logout bersihin semuanya
    await act(async () => auth().logout());
    expect(auth().status).toBe('anonymous');
    expect(sessionStorage.getItem('ijazah.devToken')).toBeNull();
  });

  it('shows an error and stays on the login page when the backend is not reachable', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')));
    const { auth } = await mount();
    await userEvent.click(await screen.findByRole('button', { name: 'Masuk' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(/make demo-native/);
    expect(auth().status).toBe('anonymous');
  });

  const jwks = (kid: string) =>
    vi.fn(async () => new Response(JSON.stringify({ keys: [{ kid, kty: 'RSA' }] }), { status: 200 }));

  it('restores a still valid session after a reload when the backend still knows its key', async () => {
    sessionStorage.setItem('ijazah.devToken', regulatorToken());
    vi.stubGlobal('fetch', jwks('dev-x'));
    const first = await mount();
    await waitFor(() => expect(first.auth().status).toBe('authenticated'));
    expect(await screen.findByText('REGULATOR HOME')).toBeInTheDocument();
  });

  it('drops a stored token signed by a key the (restarted) backend no longer has', async () => {
    sessionStorage.setItem('ijazah.devToken', regulatorToken());
    vi.stubGlobal('fetch', jwks('dev-other-key'));
    const { auth } = await mount();
    await waitFor(() => expect(auth().status).toBe('anonymous'));
    expect(sessionStorage.getItem('ijazah.devToken')).toBeNull();
  });

  it('drops a stored token when the backend is unreachable', async () => {
    sessionStorage.setItem('ijazah.devToken', regulatorToken());
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('down')));
    const { auth } = await mount();
    await waitFor(() => expect(auth().status).toBe('anonymous'));
  });

  it('drops an expired stored token', async () => {
    sessionStorage.setItem('ijazah.devToken', fakeJwt({ sub: 'x', realm_access: { roles: ['student'] }, exp: 1 }));
    vi.stubGlobal('fetch', vi.fn());
    const { auth } = await mount();
    await waitFor(() => expect(auth().status).toBe('anonymous'));
    expect(sessionStorage.getItem('ijazah.devToken')).toBeNull();
  });
});

describe('createApi unchanged', () => {
  it('sends no Authorization header on public calls', async () => {
    const f = vi.fn().mockResolvedValue(new Response('{}', { status: 200 }));
    await createApi(() => 'T', f as unknown as typeof fetch).verify({
      issuerMSP: 'ITBMSP',
      diplomaId: 'a',
      documentDigest: 'b',
    });
    expect((f.mock.calls[0][1] as RequestInit).headers).not.toHaveProperty('Authorization');
  });
});
