import { NavLink, Outlet } from 'react-router-dom';
import { useAuth } from '../auth/AuthProvider';
import { hasAnyRole } from '../auth/roles';
import { useI18n } from '../i18n';
import { ErrorBoundary } from './ErrorBoundary';

export function Layout() {
  const { t, lang, setLang } = useI18n();
  const { user, status, logout, mock, devAuth } = useAuth();
  return (
    <>
      <a className="skip" href="#main">
        {t('nav.skip')}
      </a>
      {(mock || devAuth) && (
        <div className="devbar" role="note">
          {devAuth
            ? t(import.meta.env.VITE_REAL_LEDGER === '1' ? 'dev.bannerReal' : 'dev.bannerNative')
            : t('dev.banner')}
        </div>
      )}
      <header className="site-header">
        <NavLink to="/verify" className="brand">
          <span aria-hidden="true">🎓</span> {t('app.name')}
        </NavLink>
        <nav aria-label={t('nav.main')}>
          <NavLink to="/verify">{t('nav.verify')}</NavLink>
          {hasAnyRole(user, ['institution-registrar', 'institution-admin']) && (
            <NavLink to="/institution">{t('nav.institution')}</NavLink>
          )}
          {hasAnyRole(user, ['student']) && <NavLink to="/student">{t('nav.student')}</NavLink>}
          {hasAnyRole(user, ['regulator-admin']) && <NavLink to="/regulator">{t('nav.regulator')}</NavLink>}
        </nav>
        <div className="header-tools">
          <div role="group" aria-label={t('nav.language')} className="seg">
            <button type="button" aria-pressed={lang === 'id'} onClick={() => setLang('id')} lang="id">
              ID
            </button>
            <button type="button" aria-pressed={lang === 'en'} onClick={() => setLang('en')} lang="en">
              EN
            </button>
          </div>
          {status === 'authenticated' && user ? (
            <>
              <span className="who" title={user.roles.join(', ')}>
                {user.name || user.sub}
              </span>
              <button type="button" className="btn small" onClick={() => void logout()}>
                {t('nav.logout')}
              </button>
            </>
          ) : (
            status === 'anonymous' && (
              <NavLink to="/login" className="btn small">
                {t('nav.login')}
              </NavLink>
            )
          )}
        </div>
      </header>
      <main id="main" tabIndex={-1}>
        <ErrorBoundary>
          <Outlet />
        </ErrorBoundary>
      </main>
      <footer className="site-footer">{t('footer.note')}</footer>
    </>
  );
}
