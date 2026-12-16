import { useEffect, useState } from 'react';
import { Navigate, useSearchParams } from 'react-router-dom';
import { useAuth } from '../auth/AuthProvider';
import { homeFor } from '../auth/roles';
import { MOCK_PERSONAS } from '../auth/mock';
import { Loading } from '../components/States';
import { useI18n } from '../i18n';

function safeReturn(p: string | null): string | null {
  return p && p.startsWith('/') && !p.startsWith('//') ? p : null;
}

export function LoginPage() {
  const { t } = useI18n();
  const { status, user, login, mock } = useAuth();
  const [params] = useSearchParams();
  const returnTo = safeReturn(params.get('returnTo'));
  const [persona, setPersona] = useState(MOCK_PERSONAS[0].id);
  const [error, setError] = useState(false);

  useEffect(() => {
    // Real mode: go straight to Keycloak.
    if (!mock && status === 'anonymous') login({ returnTo: returnTo ?? '/' }).catch(() => setError(true));
  }, [mock, status, login, returnTo]);

  if (status === 'authenticated') return <Navigate to={returnTo ?? homeFor(user)} replace />;
  if (status === 'loading') return <Loading label={t('common.loading')} />;

  if (!mock) {
    return error ? (
      <section className="page narrow" role="alert">
        <h1>{t('login.title')}</h1>
        <p>{t('login.error')}</p>
      </section>
    ) : (
      <Loading label={t('login.redirecting')} />
    );
  }

  return (
    <section className="page narrow" aria-labelledby="login-h">
      <h1 id="login-h">{t('login.title')}</h1>
      <p className="banner warn">{t('login.mock')}</p>
      <form
        className="card form"
        onSubmit={(e) => {
          e.preventDefault();
          void login({ personaId: persona });
        }}
      >
        <div className="field">
          <label htmlFor="persona">{t('login.persona')}</label>
          <select id="persona" value={persona} onChange={(e) => setPersona(e.target.value)}>
            {MOCK_PERSONAS.map((p) => (
              <option key={p.id} value={p.id}>
                {p.label}
              </option>
            ))}
          </select>
        </div>
        <button type="submit" className="btn primary">
          {t('login.submit')}
        </button>
      </form>
    </section>
  );
}
