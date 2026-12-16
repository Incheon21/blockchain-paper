import type {
  AuditView,
  ChainVerifyResult,
  DiplomaView,
  IssuerView,
  IssueRequest,
  OracleKeyView,
  RegisterOracleKeyRequest,
  RejectionBody,
  ReplaceRequest,
  RevokeReason,
  ShareToken,
  ShareView,
  VerifyRequest,
  VerifyResult,
} from './types';

export const API_URL: string = (import.meta.env.VITE_API_URL as string | undefined) ?? 'http://localhost:8080/api/v1';

export class ApiError extends Error {
  readonly status: number;
  readonly code?: string;
  readonly reason?: string;
  constructor(status: number, body?: RejectionBody, fallback?: string) {
    super(body?.message ?? body?.reason ?? body?.code ?? fallback ?? `HTTP ${status}`);
    this.name = 'ApiError';
    this.status = status;
    this.code = body?.code;
    this.reason = body?.reason;
  }
}

export type TokenGetter = () => string | null | undefined;

function listOf<T>(data: unknown, key = 'items'): T[] {
  if (Array.isArray(data)) return data as T[];
  if (data && typeof data === 'object' && Array.isArray((data as Record<string, unknown>)[key])) {
    return (data as Record<string, unknown>)[key] as T[];
  }
  return [];
}

export function createApi(getToken: TokenGetter = () => null, fetchImpl: typeof fetch = (...a) => fetch(...a)) {
  async function request<T>(method: string, path: string, body?: unknown, auth = true): Promise<T> {
    const headers: Record<string, string> = { Accept: 'application/json' };
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    const token = auth ? getToken() : null;
    if (token) headers.Authorization = `Bearer ${token}`;
    let res: Response;
    try {
      res = await fetchImpl(`${API_URL}${path}`, {
        method,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
      });
    } catch {
      throw new ApiError(0, undefined, 'NETWORK');
    }
    if (!res.ok) {
      let parsed: RejectionBody | undefined;
      try {
        parsed = (await res.json()) as RejectionBody;
      } catch {
        parsed = undefined;
      }
      throw new ApiError(res.status, parsed);
    }
    if (res.status === 204) return undefined as T;
    const text = await res.text();
    return (text ? JSON.parse(text) : undefined) as T;
  }

  const enc = encodeURIComponent;

  return {
    // public
    verify: (req: VerifyRequest) => request<VerifyResult>('POST', '/verify', req, false),
    getShare: (token: string) => request<ShareView>('GET', `/share/${enc(token)}`, undefined, false),
    sharePdfUrl: (token: string) => `${API_URL}/share/${enc(token)}/pdf`,

    // institution
    listDiplomas: async () => listOf<DiplomaView>(await request<unknown>('GET', '/diplomas')),
    issueDiploma: (req: IssueRequest) => request<DiplomaView>('POST', '/diplomas', req),
    revokeDiploma: (id: string, reasonCode: RevokeReason) =>
      request<unknown>('POST', `/diplomas/${enc(id)}/revoke`, { reasonCode }),
    replaceDiploma: (id: string, req: ReplaceRequest) => request<DiplomaView>('POST', `/diplomas/${enc(id)}/replace`, req),
    /** GAP: no endpoint in the OpenAPI file for downloading an issued PDF; this path is proposed. */
    async downloadDiplomaPdf(id: string): Promise<Blob> {
      const headers: Record<string, string> = {};
      const token = getToken();
      if (token) headers.Authorization = `Bearer ${token}`;
      let res: Response;
      try {
        res = await fetchImpl(`${API_URL}/diplomas/${enc(id)}/pdf`, { headers });
      } catch {
        throw new ApiError(0, undefined, 'NETWORK');
      }
      if (!res.ok) throw new ApiError(res.status);
      return res.blob();
    },

    // student
    myDiplomas: async () => listOf<DiplomaView>(await request<unknown>('GET', '/me/diplomas')),
    createShare: (id: string, expiresInHours: number) =>
      request<ShareToken>('POST', `/me/diplomas/${enc(id)}/share`, { expiresInHours }),
    revokeShare: (token: string) => request<void>('DELETE', `/me/shares/${enc(token)}`),

    // regulator
    listIssuers: async () => listOf<IssuerView>(await request<unknown>('GET', '/admin/issuers')),
    registerIssuer: (mspId: string) => request<unknown>('POST', '/admin/issuers', { mspId }),
    setIssuerEnabled: (msp: string, enabled: boolean) => request<unknown>('PATCH', `/admin/issuers/${enc(msp)}`, { enabled }),
    listOracleKeys: async () => listOf<OracleKeyView>(await request<unknown>('GET', '/admin/oracle-keys')),
    registerOracleKey: (req: RegisterOracleKeyRequest) => request<unknown>('POST', '/admin/oracle-keys', req),
    revokeOracleKey: (issuerMSP: string, keyId: string) =>
      request<void>('DELETE', `/admin/oracle-keys/${enc(issuerMSP)}/${enc(keyId)}`),
    async audit(diplomaId?: string): Promise<AuditView> {
      const q = diplomaId ? `?diplomaId=${enc(diplomaId)}` : '';
      const data = await request<unknown>('GET', `/admin/audit${q}`);
      if (Array.isArray(data)) return { entries: data };
      const d = (data ?? {}) as Partial<AuditView>;
      return { entries: Array.isArray(d.entries) ? d.entries : [], anchors: d.anchors, history: Array.isArray(d.history) ? d.history : undefined };
    },
    verifyChain: () => request<ChainVerifyResult>('POST', '/admin/audit/verify-chain'),
    eraseHolder: (diplomaId: string) => request<unknown>('POST', `/admin/erasure/${enc(diplomaId)}`),
  };
}

export type Api = ReturnType<typeof createApi>;
