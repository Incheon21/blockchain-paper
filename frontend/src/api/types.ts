// semua tipe api ditaro di sini, ngikutin contracts/backend.openapi.yaml

export const VERDICTS = ['VALID', 'INVALID', 'REVOKED', 'SUPERSEDED', 'NOT_FOUND', 'INCONCLUSIVE'] as const;
export type Verdict = (typeof VERDICTS)[number];

export type Role = 'regulator-admin' | 'institution-registrar' | 'institution-admin' | 'student';
export const ROLES: readonly Role[] = ['regulator-admin', 'institution-registrar', 'institution-admin', 'student'];

export interface VerifyRequest {
  issuerMSP: string;
  diplomaId: string;
  documentDigest: string; // sha-256 hex dari pdf, dihitung di browser
}

export interface VerifyChecks {
  found?: boolean;
  documentMatch?: boolean;
  registryStatus?: string | null;
  issuerRegistered?: boolean;
  issuerEnabled?: boolean;
  academicEvidence?: string; // VALID, UNAVAILABLE, EXPIRED, ...
  academicStatus?: string; // GRADUATED, NOT_GRADUATED, NO_RECORD, INCONCLUSIVE
  replacedBy?: string | null;
  version?: number | null;
}

export interface VerifyResult {
  verdict: Verdict;
  checks: VerifyChecks;
  message?: string; // teks indonesia sama inggris dari backend
  verifiedAt: string;
  network?: string;
}

export interface ShareView {
  result: VerifyResult;
  expiresAt: string;
  pdfUrl?: string;
}

export interface Claims {
  name: string;
  nim: string;
  program: string;
  graduationDate: string; // YYYY-MM-DD
  certificateNumber: string;
}

export interface IssueRequest {
  claims: Claims;
  backfill?: boolean;
}

export const REVOKE_REASONS = ['ADMIN_ERROR', 'FRAUD_CONFIRMED', 'DOCUMENT_REISSUED'] as const;
export type RevokeReason = (typeof REVOKE_REASONS)[number];

export interface ReplaceRequest extends IssueRequest {
  reasonCode: string;
}

export interface DiplomaView {
  diplomaId: string;
  issuerMSP: string;
  version: number;
  status: string; // ACTIVE, REVOKED, SUPERSEDED
  documentHash: string;
  issuedAt: string;
  holderName?: string;
  certificateNumber?: string;
}

export interface ShareToken {
  token: string;
  expiresAt: string;
}

// endpoint admin, bentuknya ga ditulis di openapi
export interface IssuerView {
  mspId: string;
  enabled: boolean;
}

export interface OracleKeyView {
  issuerMSP: string;
  keyId: string;
  publicKey?: string;
  revoked?: boolean;
}

export interface RegisterOracleKeyRequest {
  issuerMSP: string;
  keyId: string;
  publicKey?: string;
}

export interface AuditEntry {
  seq?: number;
  kind?: string; // misalnya ISSUE, REVOKE, REPLACE, VERIFY, ANCHOR
  actor?: string; // udah disamarin
  diplomaId?: string;
  verdict?: string;
  at?: string;
  prevHash?: string;
  hash?: string;
}

// satu riwayat di ledger. kalo ledgernya simulasi, txId-nya juga simulasi
export interface LedgerHistoryEntry {
  txId?: string;
  timestamp?: string;
  status?: string;
  version?: number;
  isDelete?: boolean;
}

// backend ngirim headHash sama count, sisanya bentuk lama
export interface AuditAnchor {
  seq?: number;
  headHash?: string;
  count?: number;
  hash?: string;
  txId?: string;
  at?: string;
}

export interface AuditView {
  entries: AuditEntry[];
  anchors?: AuditAnchor[];
  // cuma ada kalo request-nya nyebut ijazah, urut dari paling lama
  history?: LedgerHistoryEntry[];
}

export interface ChainVerifyResult {
  ok: boolean;
  firstBadSeq?: number;
}

// isi error 422: code dari chaincode, reason dari oracle
export interface RejectionBody {
  code?: string;
  reason?: string;
  message?: string;
}
