import { ApiError } from '../api/client';
import type { Key, T } from '../i18n';

const CODE_KEYS: Record<string, Key> = {
  E_UNAUTHORIZED: 'err.E_UNAUTHORIZED',
  E_ISSUER_DISABLED: 'err.E_ISSUER_DISABLED',
  E_ISSUER_UNKNOWN: 'err.E_ISSUER_UNKNOWN',
  E_BAD_ARGUMENT: 'err.E_BAD_ARGUMENT',
  E_EXISTS: 'err.E_EXISTS',
  E_NOT_FOUND: 'err.E_NOT_FOUND',
  E_INVALID_STATE: 'err.E_INVALID_STATE',
  E_HOLDER_HAS_ACTIVE: 'err.E_HOLDER_HAS_ACTIVE',
  E_ATTESTATION_BAD_SIGNATURE: 'err.E_ATTESTATION_BAD_SIGNATURE',
  E_ATTESTATION_NOT_GRADUATED: 'err.E_ATTESTATION_NOT_GRADUATED',
  E_ATTESTATION_NO_RECORD: 'err.E_ATTESTATION_NO_RECORD',
  E_ATTESTATION_CHALLENGE_REUSED: 'err.E_ATTESTATION_CHALLENGE_REUSED',
};

const REASON_KEYS: Record<string, Key> = {
  CLAIMS_MISMATCH: 'reason.CLAIMS_MISMATCH',
  UNKNOWN_STUDENT: 'reason.UNKNOWN_STUDENT',
  NOT_YET_GRADUATED: 'reason.NOT_YET_GRADUATED',
};

export interface Explained {
  /** 'rejected' = definitive refusal (422), 'queued' = temporary outage (502), 'failed' = anything else */
  kind: 'rejected' | 'queued' | 'failed';
  message: string;
  /** Raw technical codes, shown small for support staff. */
  technical?: string;
}

/** Turn an API failure into text the operator can act on, including oracle/chaincode rejection reasons. */
export function explainError(e: unknown, t: T): Explained {
  if (!(e instanceof ApiError)) return { kind: 'failed', message: t('err.unknown') };
  const technical = [e.code, e.reason].filter(Boolean).join(' / ') || undefined;
  switch (e.status) {
    case 0:
      return { kind: 'failed', message: t('err.network') };
    case 400:
      // The server says exactly which field is wrong (for example "nim cannot change in a replacement"); show it.
      return { kind: 'failed', message: `${t('err.400')} ${e.message}`.trim(), technical };
    case 401:
      return { kind: 'failed', message: t('err.401') };
    case 403:
      return { kind: 'failed', message: t('err.403') };
    case 404:
      return { kind: 'failed', message: t('err.404') };
    case 409:
      return { kind: 'failed', message: `${t('err.409')} ${e.message}`.trim(), technical };
    case 422: {
      const parts: string[] = [];
      const ck = e.code ? CODE_KEYS[e.code] ?? (e.code.startsWith('E_ATTESTATION_') ? 'err.E_ATTESTATION_OTHER' : undefined) : undefined;
      parts.push(ck ? t(ck) : t('err.422'));
      const rk = e.reason ? REASON_KEYS[e.reason] : undefined;
      if (rk) parts.push(t(rk));
      return { kind: 'rejected', message: parts.join(' '), technical };
    }
    case 429:
      return { kind: 'failed', message: t('err.429') };
    case 502:
    case 503:
    case 504:
      return { kind: 'queued', message: t('err.502'), technical };
    default:
      return { kind: 'failed', message: e.status >= 500 ? t('err.5xx') : t('err.unknown'), technical };
  }
}
