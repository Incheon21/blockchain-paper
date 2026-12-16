import { Link } from 'react-router-dom';
import { useI18n } from '../i18n';

export function NotFoundPage() {
  const { t } = useI18n();
  return (
    <section className="page narrow">
      <h1>{t('notfound.title')}</h1>
      <p>
        <Link to="/verify">{t('notfound.back')}</Link>
      </p>
    </section>
  );
}
