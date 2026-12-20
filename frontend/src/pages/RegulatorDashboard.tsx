import { useState, type FormEvent, type KeyboardEvent } from 'react';
import { useApi } from '../components/api-context';
import { explainError } from '../components/errors';
import { Empty, ErrorNote, Loading } from '../components/States';
import { useI18n, type Key } from '../i18n';
import { formatDateTime, shortHash } from '../lib/format';
import { useAsync } from '../lib/useAsync';
import type { ChainVerifyResult } from '../api/types';

type Tab = 'issuers' | 'keys' | 'audit';
const TABS: { id: Tab; label: Key }[] = [
  { id: 'issuers', label: 'reg.tab.issuers' },
  { id: 'keys', label: 'reg.tab.keys' },
  { id: 'audit', label: 'reg.tab.audit' },
];

export function RegulatorDashboard() {
  const { t } = useI18n();
  const [tab, setTab] = useState<Tab>('issuers');

  function onKey(e: KeyboardEvent) {
    const i = TABS.findIndex((x) => x.id === tab);
    if (e.key === 'ArrowRight') setTab(TABS[(i + 1) % TABS.length].id);
    else if (e.key === 'ArrowLeft') setTab(TABS[(i + TABS.length - 1) % TABS.length].id);
    else return;
    e.preventDefault();
    requestAnimationFrame(() =>
      document
        .getElementById(`tab-${TABS[(i + (e.key === 'ArrowRight' ? 1 : TABS.length - 1)) % TABS.length].id}`)
        ?.focus(),
    );
  }

  return (
    <section className="page" aria-labelledby="reg-h">
      <h1 id="reg-h">{t('reg.title')}</h1>
      <p className="lead">{t('reg.lead')}</p>
      <div role="tablist" aria-label={t('reg.title')} className="tabs" onKeyDown={onKey}>
        {TABS.map((x) => (
          <button
            key={x.id}
            id={`tab-${x.id}`}
            role="tab"
            type="button"
            aria-selected={tab === x.id}
            aria-controls={`panel-${x.id}`}
            tabIndex={tab === x.id ? 0 : -1}
            className={tab === x.id ? 'tab active' : 'tab'}
            onClick={() => setTab(x.id)}
          >
            {t(x.label)}
          </button>
        ))}
      </div>
      <div role="tabpanel" id={`panel-${tab}`} aria-labelledby={`tab-${tab}`}>
        {tab === 'issuers' && <Issuers />}
        {tab === 'keys' && <OracleKeys />}
        {tab === 'audit' && <Audit />}
      </div>
    </section>
  );
}

function useAction() {
  const { t } = useI18n();
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  async function act(fn: () => Promise<unknown>, okText: string, after?: () => void) {
    setBusy(true);
    setMsg(null);
    try {
      await fn();
      setMsg({ ok: true, text: okText });
      after?.();
    } catch (e) {
      const ex = explainError(e, t);
      setMsg({ ok: false, text: ex.technical ? `${ex.message} (${ex.technical})` : ex.message });
    } finally {
      setBusy(false);
    }
  }
  const banner = (
    <div aria-live="polite">
      {msg && (
        <p className={msg.ok ? 'banner ok' : 'banner err'} role={msg.ok ? 'status' : 'alert'}>
          {msg.text}
        </p>
      )}
    </div>
  );
  return { act, busy, banner };
}

function Issuers() {
  const { t } = useI18n();
  const api = useApi();
  const { data, error, loading, reload } = useAsync(() => api.listIssuers(), [api]);
  const { act, busy, banner } = useAction();
  const [msp, setMsp] = useState('');

  function register(e: FormEvent) {
    e.preventDefault();
    const v = msp.trim();
    if (!v) return;
    void act(
      () => api.registerIssuer(v),
      t('reg.issuer.registered'),
      () => {
        setMsp('');
        reload();
      },
    );
  }

  return (
    <div className="stack">
      {banner}
      <form className="card inline-form" onSubmit={register}>
        <div className="field">
          <label htmlFor="new-msp">{t('reg.issuer.new')}</label>
          <input
            id="new-msp"
            value={msp}
            onChange={(e) => setMsp(e.target.value)}
            placeholder="UnivBMSP"
            autoComplete="off"
          />
        </div>
        <button type="submit" className="btn primary" disabled={busy || !msp.trim()}>
          {t('reg.issuer.register')}
        </button>
      </form>
      {loading && <Loading label={t('common.loading')} />}
      {!loading && Boolean(error) && (
        <ErrorNote onRetry={reload} retryLabel={t('common.retry')}>
          {explainError(error, t).message}
        </ErrorNote>
      )}
      {!loading && !error && data?.length === 0 && <Empty>{t('reg.issuer.empty')}</Empty>}
      {data && data.length > 0 && (
        <div className="table-wrap">
          <table className="table">
            <caption className="sr-only">{t('reg.tab.issuers')}</caption>
            <thead>
              <tr>
                <th scope="col">MSP</th>
                <th scope="col">{t('col.status')}</th>
                <th scope="col">{t('col.actions')}</th>
              </tr>
            </thead>
            <tbody>
              {data.map((i) => (
                <tr key={i.mspId}>
                  <td>
                    <code>{i.mspId}</code>
                  </td>
                  <td>
                    <span className={`badge ${i.enabled ? 'badge-active' : 'badge-revoked'}`}>
                      {i.enabled ? t('reg.issuer.enabled') : t('reg.issuer.disabled')}
                    </span>
                  </td>
                  <td>
                    <button
                      type="button"
                      className={`btn small ${i.enabled ? 'danger' : ''}`}
                      disabled={busy}
                      onClick={() =>
                        void act(
                          () => api.setIssuerEnabled(i.mspId, !i.enabled),
                          t(i.enabled ? 'reg.issuer.nowDisabled' : 'reg.issuer.nowEnabled'),
                          reload,
                        )
                      }
                    >
                      {i.enabled ? t('reg.issuer.disable') : t('reg.issuer.enable')}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function OracleKeys() {
  const { t } = useI18n();
  const api = useApi();
  const { data, error, loading, reload } = useAsync(() => api.listOracleKeys(), [api]);
  const { act, busy, banner } = useAction();
  const [issuerMSP, setIssuerMSP] = useState('');
  const [keyId, setKeyId] = useState('');
  const [publicKey, setPublicKey] = useState('');
  const [confirm, setConfirm] = useState<string | null>(null);

  function register(e: FormEvent) {
    e.preventDefault();
    if (!issuerMSP.trim() || !keyId.trim()) return;
    void act(
      () =>
        api.registerOracleKey({
          issuerMSP: issuerMSP.trim(),
          keyId: keyId.trim(),
          publicKey: publicKey.trim() || undefined,
        }),
      t('reg.key.registered'),
      () => {
        setKeyId('');
        setPublicKey('');
        reload();
      },
    );
  }

  return (
    <div className="stack">
      {banner}
      <form className="card form" onSubmit={register}>
        <div className="grid2">
          <div className="field">
            <label htmlFor="key-msp">{t('reg.key.issuer')}</label>
            <input
              id="key-msp"
              value={issuerMSP}
              onChange={(e) => setIssuerMSP(e.target.value)}
              placeholder="ITBMSP"
              autoComplete="off"
            />
          </div>
          <div className="field">
            <label htmlFor="key-id">{t('reg.key.id')}</label>
            <input id="key-id" value={keyId} onChange={(e) => setKeyId(e.target.value)} autoComplete="off" />
          </div>
        </div>
        <div className="field">
          <label htmlFor="key-pub">{t('reg.key.public')}</label>
          <input id="key-pub" value={publicKey} onChange={(e) => setPublicKey(e.target.value)} autoComplete="off" />
          <small>{t('reg.key.public.help')}</small>
        </div>
        <button type="submit" className="btn primary" disabled={busy || !issuerMSP.trim() || !keyId.trim()}>
          {t('reg.key.register')}
        </button>
      </form>
      {loading && <Loading label={t('common.loading')} />}
      {!loading && Boolean(error) && (
        <ErrorNote onRetry={reload} retryLabel={t('common.retry')}>
          {explainError(error, t).message}
        </ErrorNote>
      )}
      {!loading && !error && data?.length === 0 && <Empty>{t('reg.key.empty')}</Empty>}
      {data && data.length > 0 && (
        <div className="table-wrap">
          <table className="table">
            <caption className="sr-only">{t('reg.tab.keys')}</caption>
            <thead>
              <tr>
                <th scope="col">{t('reg.key.issuer')}</th>
                <th scope="col">{t('reg.key.id')}</th>
                <th scope="col">{t('col.status')}</th>
                <th scope="col">{t('col.actions')}</th>
              </tr>
            </thead>
            <tbody>
              {data.map((k) => {
                const rid = `${k.issuerMSP}/${k.keyId}`;
                return (
                  <tr key={rid}>
                    <td>
                      <code>{k.issuerMSP}</code>
                    </td>
                    <td>
                      <code>{k.keyId}</code>
                    </td>
                    <td>
                      <span className={`badge ${k.revoked ? 'badge-revoked' : 'badge-active'}`}>
                        {k.revoked ? t('reg.key.revoked') : t('reg.key.active')}
                      </span>
                    </td>
                    <td>
                      {!k.revoked &&
                        (confirm === rid ? (
                          <div className="row">
                            <button
                              type="button"
                              className="btn small danger"
                              disabled={busy}
                              onClick={() => {
                                setConfirm(null);
                                void act(
                                  () => api.revokeOracleKey(k.issuerMSP, k.keyId),
                                  t('reg.key.nowRevoked'),
                                  reload,
                                );
                              }}
                            >
                              {t('reg.key.revoke.confirm')}
                            </button>
                            <button type="button" className="btn small ghost" onClick={() => setConfirm(null)}>
                              {t('common.cancel')}
                            </button>
                          </div>
                        ) : (
                          <button type="button" className="btn small" onClick={() => setConfirm(rid)}>
                            {t('reg.key.revoke')}
                          </button>
                        ))}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function Audit() {
  const { t, lang } = useI18n();
  const api = useApi();
  const [filter, setFilter] = useState('');
  const [applied, setApplied] = useState('');
  const { data, error, loading, reload } = useAsync(() => api.audit(applied || undefined), [api, applied]);
  const [chain, setChain] = useState<ChainVerifyResult | 'busy' | 'error' | null>(null);

  async function verifyChain() {
    setChain('busy');
    try {
      setChain(await api.verifyChain());
    } catch {
      setChain('error');
    }
  }

  const bad = chain && typeof chain === 'object' && !chain.ok ? chain.firstBadSeq : undefined;

  return (
    <div className="stack">
      <p className="note">{t('reg.audit.noPii')}</p>
      <div className="card">
        <div className="row">
          <button type="button" className="btn primary" onClick={verifyChain} disabled={chain === 'busy'}>
            {chain === 'busy' ? t('reg.audit.verifying') : t('reg.audit.verify')}
          </button>
          <div aria-live="polite" data-testid="chain-result">
            {chain && typeof chain === 'object' && chain.ok && (
              <span className="banner ok">{t('reg.audit.chainOk')}</span>
            )}
            {chain && typeof chain === 'object' && !chain.ok && (
              <span className="banner err" role="alert">
                {t('reg.audit.chainBad')} {chain.firstBadSeq !== undefined && `(#${chain.firstBadSeq})`}
              </span>
            )}
            {chain === 'error' && (
              <span className="banner err" role="alert">
                {t('err.network')}
              </span>
            )}
          </div>
        </div>
      </div>
      <form
        className="inline-form"
        onSubmit={(e) => {
          e.preventDefault();
          setApplied(filter.trim());
        }}
      >
        <div className="field">
          <label htmlFor="audit-filter">{t('reg.audit.filter')}</label>
          <input id="audit-filter" value={filter} onChange={(e) => setFilter(e.target.value)} autoComplete="off" />
        </div>
        <button type="submit" className="btn">
          {t('reg.audit.apply')}
        </button>
      </form>
      {loading && <Loading label={t('common.loading')} />}
      {!loading && Boolean(error) && (
        <ErrorNote onRetry={reload} retryLabel={t('common.retry')}>
          {explainError(error, t).message}
        </ErrorNote>
      )}
      {!loading && !error && applied && data && data.history === undefined && <Empty>{t('reg.audit.noHistory')}</Empty>}
      {data?.history && (
        <div className="card" data-testid="ledger-history">
          <h3>{t('reg.audit.history')}</h3>
          <p className="note">{t('reg.audit.historyNote')}</p>
          {data.history.length === 0 ? (
            <Empty>{t('reg.audit.historyEmpty')}</Empty>
          ) : (
            <div className="table-wrap">
              <table className="table">
                <caption className="sr-only">{t('reg.audit.history')}</caption>
                <thead>
                  <tr>
                    <th scope="col">#</th>
                    <th scope="col">{t('reg.audit.tx')}</th>
                    <th scope="col">{t('reg.audit.time')}</th>
                    <th scope="col">{t('col.status')}</th>
                    <th scope="col">{t('reg.audit.version')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.history.map((h, i) => (
                    <tr key={`${h.txId ?? ''}-${i}`}>
                      <td>{i + 1}</td>
                      <td>
                        <code title={h.txId}>{shortHash(h.txId, 16)}</code>
                      </td>
                      <td>{formatDateTime(h.timestamp, lang)}</td>
                      <td>
                        {h.status ?? '-'}
                        {h.isDelete ? ` (${t('reg.audit.deleted')})` : ''}
                      </td>
                      <td>{h.version ?? '-'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
      {!loading && !error && data?.entries.length === 0 && <Empty>{t('reg.audit.empty')}</Empty>}
      {data && data.entries.length > 0 && (
        <div className="table-wrap">
          <table className="table">
            <caption className="sr-only">{t('reg.tab.audit')}</caption>
            <thead>
              <tr>
                <th scope="col">#</th>
                <th scope="col">{t('reg.audit.kind')}</th>
                <th scope="col">{t('reg.audit.actor')}</th>
                <th scope="col">{t('col.diplomaId')}</th>
                <th scope="col">{t('reg.audit.verdict')}</th>
                <th scope="col">{t('reg.audit.time')}</th>
                <th scope="col">{t('reg.audit.prev')}</th>
                <th scope="col">{t('reg.audit.hash')}</th>
              </tr>
            </thead>
            <tbody>
              {data.entries.map((e, idx) => (
                <tr key={e.seq ?? idx} className={bad !== undefined && e.seq === bad ? 'row-bad' : undefined}>
                  <td>{e.seq ?? idx + 1}</td>
                  <td>{e.kind ?? '-'}</td>
                  <td>
                    <code>{e.actor ?? '-'}</code>
                  </td>
                  <td>
                    <code>{e.diplomaId ?? '-'}</code>
                  </td>
                  <td>{e.verdict ?? '-'}</td>
                  <td>{formatDateTime(e.at, lang)}</td>
                  <td>
                    <code title={e.prevHash}>{shortHash(e.prevHash, 6)}</code>
                  </td>
                  <td>
                    <code title={e.hash}>{shortHash(e.hash, 6)}</code>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {data?.anchors && data.anchors.length > 0 && (
        <div className="card">
          <h3>{t('reg.audit.anchors')}</h3>
          <ul className="plain">
            {data.anchors.map((a, i) => (
              <li key={a.seq ?? i}>
                #{a.seq ?? i + 1} <code title={a.headHash ?? a.hash}>{shortHash(a.headHash ?? a.hash, 8)}</code>
                {a.count !== undefined && ` (${t('reg.audit.anchorCount')}: ${a.count})`}{' '}
                {a.at ? formatDateTime(a.at, lang) : ''}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
