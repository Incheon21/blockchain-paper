import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import type { VerifyResult } from '../api/types';
import { formatDateTime } from '../lib/format';
import { useI18n, type Key } from '../i18n';

function yesNo(v: boolean | undefined, t: (k: Key) => string): string {
  if (v === undefined || v === null) return t('check.unknown');
  return v ? t('check.yes') : t('check.no');
}

/** Expandable "detail pemeriksaan": every check separately, plus the point-in-time note. */
export function CheckDetails({ result, issuerMSP }: { result: VerifyResult; issuerMSP?: string }) {
  const { t, lang } = useI18n();
  const c = result.checks ?? {};
  const rows: { label: Key; value: ReactNode }[] = [
    { label: 'check.found', value: yesNo(c.found, t) },
    { label: 'check.documentMatch', value: c.found === false ? t('check.na') : yesNo(c.documentMatch, t) },
    { label: 'check.registryStatus', value: c.registryStatus ? statusLabel(c.registryStatus, t) : t('check.na') },
    { label: 'check.issuerRegistered', value: yesNo(c.issuerRegistered, t) },
    { label: 'check.issuerEnabled', value: yesNo(c.issuerEnabled, t) },
    { label: 'check.academicEvidence', value: c.academicEvidence ? evidenceLabel(c.academicEvidence, t) : t('check.na') },
    { label: 'check.academicStatus', value: c.academicStatus ? academicLabel(c.academicStatus, t) : t('check.na') },
    { label: 'check.version', value: c.version ?? t('check.na') },
    {
      label: 'check.replacedBy',
      value: c.replacedBy ? (
        issuerMSP ? (
          <Link to={`/v/${encodeURIComponent(issuerMSP)}/${encodeURIComponent(c.replacedBy)}`}>
            {t('check.replacedBy.link')} <code>{c.replacedBy}</code>
          </Link>
        ) : (
          <code>{c.replacedBy}</code>
        )
      ) : (
        t('check.none')
      ),
    },
    { label: 'check.verifiedAt', value: formatDateTime(result.verifiedAt, lang) },
    { label: 'check.network', value: result.network ?? t('check.na') },
  ];
  return (
    <details className="details">
      <summary>{t('details.summary')}</summary>
      <table className="kv">
        <caption className="sr-only">{t('details.summary')}</caption>
        <tbody>
          {rows.map((r) => (
            <tr key={r.label}>
              <th scope="row">{t(r.label)}</th>
              <td>{r.value}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {result.message && (
        <p className="muted">
          <strong>{t('details.systemMessage')}</strong> {result.message}
        </p>
      )}
      <p className="note">{t('details.pointInTime')}</p>
    </details>
  );
}

function statusLabel(s: string, t: (k: Key) => string): string {
  const map: Record<string, Key> = { ACTIVE: 'status.ACTIVE', REVOKED: 'status.REVOKED', SUPERSEDED: 'status.SUPERSEDED' };
  return map[s] ? t(map[s]) : s;
}
function evidenceLabel(s: string, t: (k: Key) => string): string {
  const map: Record<string, Key> = { VALID: 'evidence.VALID', UNAVAILABLE: 'evidence.UNAVAILABLE', EXPIRED: 'evidence.EXPIRED' };
  return map[s] ? t(map[s]) : s;
}
function academicLabel(s: string, t: (k: Key) => string): string {
  const map: Record<string, Key> = {
    GRADUATED: 'academic.GRADUATED',
    NOT_GRADUATED: 'academic.NOT_GRADUATED',
    NO_RECORD: 'academic.NO_RECORD',
    INCONCLUSIVE: 'academic.INCONCLUSIVE',
  };
  return map[s] ? t(map[s]) : s;
}

export function statusText(s: string, t: (k: Key) => string): string {
  return statusLabel(s, t);
}
