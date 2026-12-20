import { useRef, useState, type DragEvent, type FormEvent } from 'react';
import { useParams } from 'react-router-dom';
import { ApiError } from '../api/client';
import type { VerifyResult } from '../api/types';
import { useApi } from '../components/api-context';
import { ResultView } from '../components/ResultView';
import { ErrorNote } from '../components/States';
import { useI18n, type Key } from '../i18n';
import { normalizeDiplomaId } from '../lib/format';
import { looksLikePdf, MAX_PDF_BYTES, sha256Hex } from '../lib/hash';

type Phase = 'idle' | 'hashing' | 'checking' | 'done' | 'error';

export function VerifyPage() {
  const { t } = useI18n();
  const api = useApi();
  const params = useParams<{ issuerMSP: string; diplomaId: string }>();
  const fixed = Boolean(params.issuerMSP && params.diplomaId);
  const [issuerMSP, setIssuerMSP] = useState(params.issuerMSP ?? '');
  const [diplomaId, setDiplomaId] = useState(params.diplomaId ?? '');
  const [file, setFile] = useState<File | null>(null);
  const [fileError, setFileError] = useState<Key | null>(null);
  const [phase, setPhase] = useState<Phase>('idle');
  const [result, setResult] = useState<VerifyResult | null>(null);
  const [errKey, setErrKey] = useState<Key | null>(null);
  const [dragging, setDragging] = useState(false);
  const input = useRef<HTMLInputElement>(null);

  const busy = phase === 'hashing' || phase === 'checking';
  const canSubmit = Boolean(file && issuerMSP.trim() && normalizeDiplomaId(diplomaId) && !busy);

  async function pick(f: File | null) {
    setResult(null);
    setPhase('idle');
    setFileError(null);
    setFile(null);
    if (!f) return;
    if (f.size > MAX_PDF_BYTES) return setFileError('verify.file.tooBig');
    if (!(await looksLikePdf(f))) return setFileError('verify.file.notPdf');
    setFile(f);
  }

  function onDrop(e: DragEvent) {
    e.preventDefault();
    setDragging(false);
    void pick(e.dataTransfer.files?.[0] ?? null);
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!file) return;
    setResult(null);
    setErrKey(null);
    try {
      setPhase('hashing');
      const documentDigest = await sha256Hex(file); // dihitung di browser, pdf-nya ga diupload
      setPhase('checking');
      const r = await api.verify({
        issuerMSP: issuerMSP.trim(),
        diplomaId: normalizeDiplomaId(diplomaId),
        documentDigest,
      });
      setResult(r);
      setPhase('done');
    } catch (err) {
      setErrKey(
        err instanceof ApiError && err.status === 429
          ? 'verify.err.rate'
          : err instanceof ApiError && err.status === 400
            ? 'verify.err.badId'
            : 'verify.err.generic',
      );
      setPhase('error');
    }
  }

  return (
    <section className="page" aria-labelledby="verify-h">
      <h1 id="verify-h">{t('verify.title')}</h1>
      <p className="lead">{fixed ? t('verify.lead.qr') : t('verify.lead')}</p>

      <form onSubmit={submit} className="card form" noValidate>
        {fixed ? (
          <p className="muted" data-testid="qr-target">
            {t('verify.target')} <code>{params.issuerMSP}</code> / <code>{params.diplomaId}</code>
          </p>
        ) : (
          <div className="grid2">
            <div className="field">
              <label htmlFor="issuer">{t('verify.issuer')}</label>
              <input
                id="issuer"
                value={issuerMSP}
                onChange={(e) => setIssuerMSP(e.target.value)}
                placeholder="ITBMSP"
                autoComplete="off"
              />
              <small>{t('verify.issuer.help')}</small>
            </div>
            <div className="field">
              <label htmlFor="dipid">{t('verify.diplomaId')}</label>
              <input
                id="dipid"
                value={diplomaId}
                onChange={(e) => setDiplomaId(e.target.value)}
                placeholder="ITB/2024/IJZ/000101"
                autoComplete="off"
              />
              <small>{t('verify.diplomaId.help')}</small>
            </div>
          </div>
        )}

        <div
          className={`drop ${dragging ? 'dragging' : ''}`}
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={onDrop}
        >
          <label htmlFor="pdf" className="drop-label">
            {t('verify.file.label')}
          </label>
          <input
            id="pdf"
            ref={input}
            type="file"
            accept="application/pdf,.pdf"
            onChange={(e) => void pick(e.target.files?.[0] ?? null)}
            aria-describedby="pdf-help pdf-err"
          />
          <small id="pdf-help">{t('verify.file.privacy')}</small>
          <div id="pdf-err" role="alert">
            {fileError && <span className="field-error">{t(fileError)}</span>}
          </div>
          {file && (
            <p className="muted" data-testid="file-name">
              {file.name} ({Math.max(1, Math.round(file.size / 1024))} KB)
            </p>
          )}
        </div>

        <button type="submit" className="btn primary big" disabled={!canSubmit} aria-busy={busy}>
          {phase === 'hashing' ? t('verify.hashing') : phase === 'checking' ? t('verify.checking') : t('verify.submit')}
        </button>
      </form>

      {phase === 'error' && errKey && <ErrorNote>{t(errKey)}</ErrorNote>}
      {result && <ResultView result={result} issuerMSP={issuerMSP.trim()} focus />}
    </section>
  );
}
