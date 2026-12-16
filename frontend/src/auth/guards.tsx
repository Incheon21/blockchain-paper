import type { ReactNode } from 'react';
import { Navigate, useLocation } from 'react-router-dom';
import type { Role } from '../api/types';
import { useAuth } from './AuthProvider';
import { hasAnyRole } from './roles';
import { useI18n } from '../i18n';
import { Loading } from '../components/States';

/** Route guard: anonymous -> /login, wrong role -> 403 page. The backend still enforces authorization. */
export function RequireRole({ roles, children }: { roles: readonly Role[]; children: ReactNode }) {
  const { status, user } = useAuth();
  const loc = useLocation();
  const { t } = useI18n();
  if (status === 'loading') return <Loading label={t('common.loading')} />;
  if (status === 'anonymous' || !user) {
    return <Navigate to={`/login?returnTo=${encodeURIComponent(loc.pathname + loc.search)}`} replace />;
  }
  if (!hasAnyRole(user, roles)) {
    return (
      <section className="page narrow" role="alert" aria-labelledby="forbidden-h">
        <h1 id="forbidden-h">{t('forbidden.title')}</h1>
        <p>{t('forbidden.body')}</p>
      </section>
    );
  }
  return <>{children}</>;
}
