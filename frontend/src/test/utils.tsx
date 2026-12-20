import { render } from '@testing-library/react';
import type { ReactElement } from 'react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import type { Api } from '../api/client';
import type { Role } from '../api/types';
import { AuthContext, type AuthContextValue } from '../auth/AuthProvider';
import { ApiProvider } from '../components/api-context';
import { I18nProvider, type Lang } from '../i18n';

export function fakeAuth(roles: Role[] | null, extra: Partial<AuthContextValue> = {}): AuthContextValue {
  return {
    status: roles ? 'authenticated' : 'anonymous',
    user: roles ? { sub: 'u1', name: 'Test User', roles, nim: '13520001', msp: 'ITBMSP', accessToken: 't' } : null,
    mock: true,
    devAuth: false,
    login: async () => {},
    logout: async () => {},
    getToken: () => 't',
    completeLogin: async () => '/',
    ...extra,
  };
}

export function renderApp(
  ui: ReactElement,
  opts: {
    path?: string;
    route?: string;
    roles?: Role[] | null;
    api?: Partial<Api>;
    lang?: Lang;
    auth?: AuthContextValue;
    extraRoutes?: ReactElement;
  } = {},
) {
  const { path = '/', route = '/', roles = null, api = {}, lang = 'id', auth } = opts;
  return render(
    <I18nProvider initial={lang}>
      <AuthContext.Provider value={auth ?? fakeAuth(roles)}>
        <ApiProvider api={api as Api}>
          <MemoryRouter initialEntries={[route]}>
            <Routes>
              <Route path={path} element={ui} />
              <Route path="/login" element={<div>LOGIN PAGE</div>} />
              {opts.extraRoutes}
            </Routes>
          </MemoryRouter>
        </ApiProvider>
      </AuthContext.Provider>
    </I18nProvider>,
  );
}
