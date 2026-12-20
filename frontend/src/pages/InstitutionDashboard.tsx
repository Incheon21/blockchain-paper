import { useState } from 'react';
import type { Claims, DiplomaView, RevokeReason } from '../api/types';
import { REVOKE_REASONS } from '../api/types';
import { useAuth } from '../auth/AuthProvider';
import { hasAnyRole } from '../auth/roles';
import { useApi } from '../components/api-context';
import { ClaimsForm } from '../components/ClaimsForm';
import { explainError } from '../components/errors';
import { Modal } from '../components/Modal';
import { StatusBadge } from '../components/StatusBadge';
import { Empty, ErrorNote, Loading } from '../components/States';
import { useI18n } from '../i18n';
import { formatDate, shortHash } from '../lib/format';
import { useAsync } from '../lib/useAsync';

type OpState = 'pending' | 'committed' | 'failed';
interface Op {
  id: number;
  kind: 'issue' | 'revoke' | 'replace' | 'erase';
  target: string;
  state: OpState;
  message?: string;
  technical?: string;
}

let opSeq = 0;

export function InstitutionDashboard() {
  const { t, lang } = useI18n();
  const api = useApi();
  const { user } = useAuth();
  const canIssue = hasAnyRole(user, ['institution-registrar']);
  const canAdmin = hasAnyRole(user, ['institution-admin']);
  const { data, error, loading, reload } = useAsync(() => api.listDiplomas(), [api]);
  const [ops, setOps] = useState<Op[]>([]);
  const [issueOpen, setIssueOpen] = useState(false);
  const [revokeTarget, setRevokeTarget] = useState<DiplomaView | null>(null);
  const [replaceTarget, setReplaceTarget] = useState<DiplomaView | null>(null);
  const [eraseTarget, setEraseTarget] = useState<DiplomaView | null>(null);

  const patchOp = (id: number, p: Partial<Op>) => setOps((o) => o.map((x) => (x.id === id ? { ...x, ...p } : x)));

  // jalanin aksi sambil nyatet statusnya: pending -> committed | failed
  async function run(kind: Op['kind'], target: string, fn: () => Promise<unknown>) {
    const id = ++opSeq;
    setOps((o) => [{ id, kind, target, state: 'pending' as OpState }, ...o]);
    try {
      await fn();
      patchOp(id, { state: 'committed' });
      reload();
    } catch (e) {
      const ex = explainError(e, t);
      // 502 berarti masih ada di outbox backend, jadi tetep pending
      patchOp(
        id,
        ex.kind === 'queued'
          ? { state: 'pending', message: ex.message, technical: ex.technical }
          : { state: 'failed', message: ex.message, technical: ex.technical },
      );
      if (ex.kind === 'queued') reload();
    }
  }

  async function download(d: DiplomaView) {
    try {
      const blob = await api.downloadDiplomaPdf(d.diplomaId);
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `ijazah-${d.certificateNumber ?? d.diplomaId}.pdf`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (e) {
      const id = ++opSeq;
      const ex = explainError(e, t);
      setOps((o) => [
        {
          id,
          kind: 'issue',
          target: d.diplomaId,
          state: 'failed',
          message: `${t('inst.download.failed')} ${ex.message}`,
        },
        ...o,
      ]);
    }
  }

  const opTitle = (o: Op) => `${t(`op.${o.kind}` as never)}: ${o.target}`;

  return (
    <section className="page" aria-labelledby="inst-h">
      <div className="page-head">
        <h1 id="inst-h">{t('inst.title')}</h1>
        {canIssue && (
          <button type="button" className="btn primary" onClick={() => setIssueOpen(true)}>
            {t('inst.issue.open')}
          </button>
        )}
      </div>
      <p className="lead">{t('inst.lead')}</p>

      <div className="card" aria-labelledby="ops-h">
        <h2 id="ops-h">{t('inst.ops')}</h2>
        {ops.length === 0 ? (
          <p className="muted">{t('inst.ops.empty')}</p>
        ) : (
          <ul className="ops" aria-live="polite">
            {ops.map((o) => (
              <li key={o.id} data-state={o.state} className={`op op-${o.state}`}>
                <span className="op-state">{t(`opstate.${o.state}` as never)}</span>
                <span className="op-title">{opTitle(o)}</span>
                {o.state === 'pending' && !o.message && <span className="spinner" aria-hidden="true" />}
                {o.message && <span className="op-msg">{o.message}</span>}
                {o.technical && <code className="op-code">{o.technical}</code>}
              </li>
            ))}
          </ul>
        )}
      </div>

      <h2>{t('inst.list')}</h2>
      {loading && <Loading label={t('common.loading')} />}
      {!loading && Boolean(error) && (
        <ErrorNote onRetry={reload} retryLabel={t('common.retry')}>
          {explainError(error, t).message}
        </ErrorNote>
      )}
      {!loading && !error && data && data.length === 0 && <Empty>{t('inst.empty')}</Empty>}
      {data && data.length > 0 && (
        <div className="table-wrap">
          <table className="table">
            <caption className="sr-only">{t('inst.list')}</caption>
            <thead>
              <tr>
                <th scope="col">{t('col.diplomaId')}</th>
                <th scope="col">{t('col.certificate')}</th>
                <th scope="col">{t('col.name')}</th>
                <th scope="col">{t('col.version')}</th>
                <th scope="col">{t('col.status')}</th>
                <th scope="col">{t('col.issuedAt')}</th>
                <th scope="col">{t('col.hash')}</th>
                <th scope="col">{t('col.actions')}</th>
              </tr>
            </thead>
            <tbody>
              {data.map((d) => (
                <tr key={d.diplomaId}>
                  <td>
                    <code>{d.diplomaId}</code>
                  </td>
                  <td>{d.certificateNumber ?? '-'}</td>
                  <td>{d.holderName ?? '-'}</td>
                  <td>{d.version}</td>
                  <td>
                    <StatusBadge status={d.status} />
                  </td>
                  <td>{formatDate(d.issuedAt, lang)}</td>
                  <td>
                    <code title={d.documentHash}>{shortHash(d.documentHash, 8)}</code>
                  </td>
                  <td>
                    <div className="row">
                      <button type="button" className="btn small" onClick={() => download(d)}>
                        {t('inst.download')}
                      </button>
                      {canAdmin && d.status === 'ACTIVE' && (
                        <>
                          <button type="button" className="btn small" onClick={() => setReplaceTarget(d)}>
                            {t('inst.replace')}
                          </button>
                          <button type="button" className="btn small danger" onClick={() => setRevokeTarget(d)}>
                            {t('inst.revoke')}
                          </button>
                        </>
                      )}
                      {canAdmin && (
                        <button type="button" className="btn small ghost" onClick={() => setEraseTarget(d)}>
                          {t('inst.erase')}
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {issueOpen && (
        <Modal title={t('inst.issue.title')} closeLabel={t('common.close')} onClose={() => setIssueOpen(false)}>
          <ClaimsForm
            idPrefix="issue"
            submitLabel={t('inst.issue.submit')}
            siakadMsp={user?.msp}
            allowBackfill
            onSubmit={(claims: Claims, backfill) => {
              setIssueOpen(false);
              void run('issue', claims.certificateNumber, () => api.issueDiploma({ claims, backfill }));
            }}
          />
        </Modal>
      )}

      {revokeTarget && (
        <RevokeModal
          d={revokeTarget}
          onClose={() => setRevokeTarget(null)}
          onConfirm={(reason) => {
            const d = revokeTarget;
            setRevokeTarget(null);
            void run('revoke', d.certificateNumber ?? d.diplomaId, () => api.revokeDiploma(d.diplomaId, reason));
          }}
        />
      )}

      {replaceTarget && (
        <Modal title={t('inst.replace.title')} closeLabel={t('common.close')} onClose={() => setReplaceTarget(null)}>
          <p className="muted">{t('inst.replace.help')}</p>
          <ReplaceForm
            d={replaceTarget}
            onSubmit={(claims, backfill, reasonCode) => {
              const d = replaceTarget;
              setReplaceTarget(null);
              void run('replace', d.certificateNumber ?? d.diplomaId, () =>
                api.replaceDiploma(d.diplomaId, { claims, backfill, reasonCode }),
              );
            }}
          />
        </Modal>
      )}

      {eraseTarget && (
        <Modal title={t('inst.erase.title')} closeLabel={t('common.close')} onClose={() => setEraseTarget(null)}>
          <p>{t('inst.erase.body')}</p>
          <div className="row">
            <button
              type="button"
              className="btn danger"
              onClick={() => {
                const d = eraseTarget;
                setEraseTarget(null);
                void run('erase', d.certificateNumber ?? d.diplomaId, () => api.eraseHolder(d.diplomaId));
              }}
            >
              {t('inst.erase.confirm')}
            </button>
            <button type="button" className="btn ghost" onClick={() => setEraseTarget(null)}>
              {t('common.cancel')}
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}

function RevokeModal({
  d,
  onClose,
  onConfirm,
}: {
  d: DiplomaView;
  onClose: () => void;
  onConfirm: (r: RevokeReason) => void;
}) {
  const { t } = useI18n();
  const [reason, setReason] = useState<RevokeReason>('ADMIN_ERROR');
  const [sure, setSure] = useState(false);
  return (
    <Modal title={t('inst.revoke.title')} closeLabel={t('common.close')} onClose={onClose}>
      <p>
        {t('inst.revoke.body')} <strong>{d.certificateNumber ?? d.diplomaId}</strong>
      </p>
      <div className="field">
        <label htmlFor="revoke-reason">{t('inst.revoke.reason')}</label>
        <select id="revoke-reason" value={reason} onChange={(e) => setReason(e.target.value as RevokeReason)}>
          {REVOKE_REASONS.map((r) => (
            <option key={r} value={r}>
              {t(`reason.code.${r}` as never)}
            </option>
          ))}
        </select>
      </div>
      <label className="check">
        <input type="checkbox" checked={sure} onChange={(e) => setSure(e.target.checked)} /> {t('inst.revoke.sure')}
      </label>
      <div className="row">
        <button type="button" className="btn danger" disabled={!sure} onClick={() => onConfirm(reason)}>
          {t('inst.revoke.confirm')}
        </button>
        <button type="button" className="btn ghost" onClick={onClose}>
          {t('common.cancel')}
        </button>
      </div>
    </Modal>
  );
}

function ReplaceForm({
  d,
  onSubmit,
}: {
  d: DiplomaView;
  onSubmit: (c: Claims, backfill: boolean, reason: string) => void;
}) {
  const { t } = useI18n();
  const [reason, setReason] = useState<string>('ADMIN_ERROR');
  return (
    <ClaimsForm
      idPrefix="replace"
      initial={{ name: d.holderName ?? '', certificateNumber: d.certificateNumber ?? '' }}
      submitLabel={t('inst.replace.submit')}
      onSubmit={(c, b) => onSubmit(c, b, reason)}
      extra={
        <div className="field">
          <label htmlFor="replace-reason">{t('inst.revoke.reason')}</label>
          <select id="replace-reason" value={reason} onChange={(e) => setReason(e.target.value)}>
            {REVOKE_REASONS.map((r) => (
              <option key={r} value={r}>
                {t(`reason.code.${r}` as never)}
              </option>
            ))}
          </select>
        </div>
      }
    />
  );
}
