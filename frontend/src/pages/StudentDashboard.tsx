import { useState } from 'react';
import { ApiError } from '../api/client';
import type { DiplomaView } from '../api/types';
import { useAuth } from '../auth/AuthProvider';
import { useApi } from '../components/api-context';
import { explainError } from '../components/errors';
import { StatusBadge } from '../components/StatusBadge';
import { Empty, ErrorNote, Loading } from '../components/States';
import { useI18n } from '../i18n';
import { formatDate, formatDateTime, isExpired } from '../lib/format';
import { copyText, loadShares, saveShares, shareUrl, type StoredShare } from '../lib/shareStore';
import { useAsync } from '../lib/useAsync';

const EXPIRY_OPTIONS = [24, 72, 168, 720];

export function StudentDashboard() {
  const { t, lang } = useI18n();
  const api = useApi();
  const { user } = useAuth();
  const owner = user?.sub ?? 'anon';
  const { data, error, loading, reload } = useAsync(() => api.myDiplomas(), [api]);
  const [shares, setShares] = useState<StoredShare[]>(() => loadShares(owner));
  const [msg, setMsg] = useState<{ type: 'ok' | 'err'; text: string } | null>(null);

  function persist(next: StoredShare[]) {
    setShares(next);
    saveShares(owner, next);
  }

  async function create(d: DiplomaView, hours: number) {
    setMsg(null);
    try {
      const r = await api.createShare(d.diplomaId, hours);
      persist([
        { token: r.token, diplomaId: d.diplomaId, expiresAt: r.expiresAt, createdAt: new Date().toISOString() },
        ...shares,
      ]);
      setMsg({ type: 'ok', text: t('student.share.created') });
    } catch (e) {
      setMsg({ type: 'err', text: explainError(e, t).message });
    }
  }

  async function revoke(s: StoredShare) {
    setMsg(null);
    try {
      await api.revokeShare(s.token);
    } catch (e) {
      const ex = explainError(e, t);
      // 404 berarti token-nya udah kedaluwarsa atau dicabut
      if (!(e instanceof ApiError && e.status === 404)) {
        setMsg({ type: 'err', text: ex.message });
        return;
      }
    }
    persist(shares.map((x) => (x.token === s.token ? { ...x, revoked: true } : x)));
    setMsg({ type: 'ok', text: t('student.share.revoked') });
  }

  return (
    <section className="page" aria-labelledby="stu-h">
      <h1 id="stu-h">{t('student.title')}</h1>
      <p className="lead">{t('student.lead')}</p>
      <div aria-live="polite">
        {msg && (
          <p className={msg.type === 'ok' ? 'banner ok' : 'banner err'} role={msg.type === 'ok' ? 'status' : 'alert'}>
            {msg.text}
          </p>
        )}
      </div>

      {loading && <Loading label={t('common.loading')} />}
      {!loading && Boolean(error) && (
        <ErrorNote onRetry={reload} retryLabel={t('common.retry')}>
          {explainError(error, t).message}
        </ErrorNote>
      )}
      {!loading && !error && data && data.length === 0 && <Empty>{t('student.empty')}</Empty>}

      <div className="stack">
        {data?.map((d) => (
          <DiplomaCard
            key={d.diplomaId}
            d={d}
            shares={shares.filter((s) => s.diplomaId === d.diplomaId)}
            onCreate={(h) => create(d, h)}
            onRevoke={revoke}
            lang={lang}
          />
        ))}
      </div>
    </section>
  );
}

function DiplomaCard({
  d,
  shares,
  onCreate,
  onRevoke,
  lang,
}: {
  d: DiplomaView;
  shares: StoredShare[];
  onCreate: (hours: number) => Promise<void>;
  onRevoke: (s: StoredShare) => Promise<void>;
  lang: string;
}) {
  const { t } = useI18n();
  const [hours, setHours] = useState(72);
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<string | null>(null);
  const idp = `exp-${d.diplomaId}`;
  const active = d.status === 'ACTIVE';

  return (
    <article className="card" aria-labelledby={`dip-${d.diplomaId}`}>
      <header className="card-head">
        <h2 id={`dip-${d.diplomaId}`}>
          {t('student.diploma')} {d.certificateNumber ?? d.diplomaId}
        </h2>
        <StatusBadge status={d.status} />
      </header>
      <dl className="meta">
        <dt>{t('col.issuedAt')}</dt>
        <dd>{formatDate(d.issuedAt, lang)}</dd>
        <dt>{t('col.version')}</dt>
        <dd>{d.version}</dd>
        {d.holderName && (
          <>
            <dt>{t('col.name')}</dt>
            <dd>{d.holderName}</dd>
          </>
        )}
      </dl>

      {active ? (
        <form
          className="inline-form"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            await onCreate(hours);
            setBusy(false);
          }}
        >
          <div className="field">
            <label htmlFor={idp}>{t('student.share.expiry')}</label>
            <select id={idp} value={hours} onChange={(e) => setHours(Number(e.target.value))}>
              {EXPIRY_OPTIONS.map((h) => (
                <option key={h} value={h}>
                  {h < 48 ? `${h} ${t('unit.hours')}` : `${h / 24} ${t('unit.days')}`}
                </option>
              ))}
            </select>
          </div>
          <button type="submit" className="btn primary" disabled={busy}>
            {t('student.share.create')}
          </button>
        </form>
      ) : (
        <p className="muted">{t('student.share.inactive')}</p>
      )}

      <h3>{t('student.share.list')}</h3>
      {shares.length === 0 ? (
        <p className="muted">{t('student.share.none')}</p>
      ) : (
        <ul className="share-list">
          {shares.map((s) => {
            const state = s.revoked ? 'revoked' : isExpired(s.expiresAt) ? 'expired' : 'active';
            const url = shareUrl(s.token);
            return (
              <li key={s.token} data-state={state}>
                <div>
                  <span className={`badge badge-share-${state}`}>{t(`student.share.state.${state}` as never)}</span>{' '}
                  <span className="muted">
                    {t('student.share.until')} {formatDateTime(s.expiresAt, lang)}
                  </span>
                </div>
                <input
                  readOnly
                  value={url}
                  aria-label={t('student.share.link')}
                  onFocus={(e) => e.currentTarget.select()}
                />
                <div className="row">
                  <button
                    type="button"
                    className="btn small"
                    onClick={async () => {
                      const ok = await copyText(url);
                      setCopied(ok ? s.token : null);
                    }}
                  >
                    {copied === s.token ? t('student.share.copied') : t('student.share.copy')}
                  </button>
                  {state === 'active' &&
                    (confirm === s.token ? (
                      <>
                        <button
                          type="button"
                          className="btn small danger"
                          onClick={async () => {
                            setConfirm(null);
                            await onRevoke(s);
                          }}
                        >
                          {t('student.share.revoke.confirm')}
                        </button>
                        <button type="button" className="btn small ghost" onClick={() => setConfirm(null)}>
                          {t('common.cancel')}
                        </button>
                      </>
                    ) : (
                      <button type="button" className="btn small" onClick={() => setConfirm(s.token)}>
                        {t('student.share.revoke')}
                      </button>
                    ))}
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </article>
  );
}
