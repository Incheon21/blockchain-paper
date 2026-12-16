// Hand-written from contracts/backend.openapi.yaml (FROZEN). Keep every API type in this file.
// Shapes marked "ASSUMED" are not specified in the OpenAPI file (response bodies are only "list"/"audit").

export const VERDICTS = ['VALID', 'INVALID', 'REVOKED', 'SUPERSEDED', 'NOT_FOUND', 'INCONCLUSIVE'] as const;
export type Verdict = (typeof VERDICTS)[number];

export type Role = 'regulator-admin' | 'institution-registrar' | 'institution-admin' | 'student';
export const ROLES: readonly Role[] = ['regulator-admin', 'institution-registrar', 'institution-admin', 'student'];

export interface VerifyRequest {
  issuerMSP: string;
  diplomaId: string;
  documentDigest: string; // lowercase hex SHA-256 of the final PDF, computed in the browser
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
  message?: string; // Indonesian and English text from the backend (format not specified)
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
  status: string; // ACTIVE, REVOKED, SUPERSEDED (ASSUMED values, same as chaincode status)
  documentHash: string;
  issuedAt: string;
  holderName?: string;
  certificateNumber?: string;
}

export interface ShareToken {
  token: string;
  expiresAt: string;
}

// ASSUMED shapes for admin endpoints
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
  kind?: string; // e.g. ISSUE, REVOKE, REPLACE, VERIFY, ANCHOR
  actor?: string; // pseudonymous
  diplomaId?: string;
  verdict?: string;
  at?: string;
  prevHash?: string;
  hash?: string;
}

export interface AuditView {
  entries: AuditEntry[];
  anchors?: { seq?: number; hash?: string; txId?: string; at?: string }[];
}

export interface ChainVerifyResult {
  ok: boolean;
  firstBadSeq?: number;
}

/** Error body of 422: chaincode `code` plus oracle `reason`. */
export interface RejectionBody {
  code?: string;
  reason?: string;
  message?: string;
}
