import { useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useAuth } from '../auth/AuthProvider';
import { Loading } from '../components/States';
import { useI18n } from '../i18n';

export function CallbackPage() {
  const { completeLogin } = useAuth();
  const { t } = useI18n();
  const navigate = useNavigate();
  const [failed, setFailed] = useState(false);
  const started = useRef(false);

  useEffect(() => {
    if (started.current) return; // the code can be exchanged only once (StrictMode runs effects twice in dev)
    started.current = true;
    completeLogin()
      .then((to) => navigate(to, { replace: true }))
      .catch(() => setFailed(true));
  }, [completeLogin, navigate]);

  if (failed) {
    return (
      <section className="page narrow" role="alert">
        <h1>{t('login.title')}</h1>
        <p>{t('login.error')}</p>
        <a className="btn" href="/login">
          {t('login.retry')}
        </a>
      </section>
    );
  }
  return <Loading label={t('login.redirecting')} />;
}
