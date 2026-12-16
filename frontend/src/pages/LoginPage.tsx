import { useEffect, useState } from 'react';
import { Navigate, useSearchParams } from 'react-router-dom';
import { useAuth } from '../auth/AuthProvider';
import { homeFor } from '../auth/roles';
import { MOCK_PERSONAS } from '../auth/mock';
import { DEV_AUTH, DEV_PERSONAS } from '../auth/devAuth';
import { Loading } from '../components/States';
import { useI18n } from '../i18n';

function safeReturn(p: string | null): string | null {
  return p && p.startsWith('/') && !p.startsWith('//') ? p : null;
}

export function LoginPage() {
  const { t } = useI18n();
  const { status, user, login, mock, devAuth } = useAuth();
  // DEV_AUTH is a build-time constant, so the dev persona list is dropped from normal builds.
  const personas = DEV_AUTH ? DEV_PERSONAS : MOCK_PERSONAS;
  const picker = mock || devAuth;
  const [params] = useSearchParams();
  const returnTo = safeReturn(params.get('returnTo'));
  const [persona, setPersona] = useState(personas[0].id);
  const [error, setError] = useState(false);

  useEffect(() => {
    // Real mode: go straight to Keycloak.
    if (!picker && status === 'anonymous') login({ returnTo: returnTo ?? '/' }).catch(() => setError(true));
  }, [picker, status, login, returnTo]);

  if (status === 'authenticated') return <Navigate to={returnTo ?? homeFor(user)} replace />;
  if (status === 'loading') return <Loading label={t('common.loading')} />;

  if (!picker) {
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
      <p className="banner warn">{devAuth ? t('login.dev') : t('login.mock')}</p>
      <form
        className="card form"
        onSubmit={(e) => {
          e.preventDefault();
          setError(false);
          login({ personaId: persona }).catch(() => setError(true));
        }}
      >
        <div className="field">
          <label htmlFor="persona">{t('login.persona')}</label>
          <select id="persona" value={persona} onChange={(e) => setPersona(e.target.value)}>
            {personas.map((p) => (
              <option key={p.id} value={p.id}>
                {p.label}
              </option>
            ))}
          </select>
        </div>
        {error && (
          <p className="banner err" role="alert">
            {t('login.devError')}
          </p>
        )}
        <button type="submit" className="btn primary">
          {t('login.submit')}
        </button>
      </form>
    </section>
  );
}
