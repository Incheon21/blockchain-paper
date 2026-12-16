import { useI18n, type Key } from '../i18n';

const KNOWN: Record<string, Key> = {
  ACTIVE: 'status.ACTIVE',
  REVOKED: 'status.REVOKED',
  SUPERSEDED: 'status.SUPERSEDED',
  PENDING: 'status.PENDING',
};

export function StatusBadge({ status }: { status: string }) {
  const { t } = useI18n();
  const k = KNOWN[status];
  return <span className={`badge badge-${(KNOWN[status] ? status : 'OTHER').toLowerCase()}`}>{k ? t(k) : status}</span>;
}
