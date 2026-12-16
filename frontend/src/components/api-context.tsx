import { createContext, useContext, useMemo, type ReactNode } from 'react';
import { createApi, type Api } from '../api/client';
import { useAuth } from '../auth/AuthProvider';

const ApiContext = createContext<Api | null>(null);

export function ApiProvider({ children, api }: { children: ReactNode; api?: Api }) {
  const { getToken } = useAuth();
  const value = useMemo(() => api ?? createApi(getToken), [api, getToken]);
  return <ApiContext.Provider value={value}>{children}</ApiContext.Provider>;
}

export function useApi(): Api {
  const a = useContext(ApiContext);
  if (!a) throw new Error('useApi must be used inside ApiProvider');
  return a;
}
