import { useParams } from 'react-router-dom';
import { ApiError } from '../api/client';
import { useApi } from '../components/api-context';
import { ResultView } from '../components/ResultView';
import { ErrorNote, Loading } from '../components/States';
import { useI18n } from '../i18n';
import { formatDateTime } from '../lib/format';
import { useAsync } from '../lib/useAsync';

export function ShareViewPage() {
  const { token = '' } = useParams<{ token: string }>();
  const { t, lang } = useI18n();
  const api = useApi();
  const { data, error, loading, reload } = useAsync(() => api.getShare(token), [api, token]);

  return (
    <section className="page" aria-labelledby="share-h">
      <h1 id="share-h">{t('share.title')}</h1>
      <p className="lead">{t('share.lead')}</p>
      {loading && <Loading label={t('common.loading')} />}
      {!loading &&
        error !== undefined &&
        error !== null &&
        (error instanceof ApiError && error.status === 404 ? (
          <div className="state error" role="alert" data-testid="share-gone">
            <strong>{t('share.gone.title')}</strong>
            <span>{t('share.gone.body')}</span>
          </div>
        ) : (
          <ErrorNote onRetry={reload} retryLabel={t('common.retry')}>
            {t('err.network')}
          </ErrorNote>
        ))}
      {data && (
        <>
          <ResultView result={data.result} focus />
          <div className="card">
            <p>
              {t('share.expires')} <strong>{formatDateTime(data.expiresAt, lang)}</strong>
            </p>
            <a
              className="btn"
              href={data.pdfUrl && /^https?:/.test(data.pdfUrl) ? data.pdfUrl : api.sharePdfUrl(token)}
              target="_blank"
              rel="noopener noreferrer"
            >
              {t('share.pdf')}
            </a>
          </div>
        </>
      )}
    </section>
  );
}
