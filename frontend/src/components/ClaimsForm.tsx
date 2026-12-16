import type { ReactNode } from 'react';
import { useState, type FormEvent } from 'react';
import type { Claims } from '../api/types';
import { useI18n, type Key } from '../i18n';

export type ClaimErrors = Partial<Record<keyof Claims, Key>>;

export function validateClaims(c: Claims): ClaimErrors {
  const e: ClaimErrors = {};
  if (!c.name.trim()) e.name = 'form.required';
  if (!c.nim.trim()) e.nim = 'form.required';
  else if (!/^[0-9A-Za-z-]{4,20}$/.test(c.nim.trim())) e.nim = 'form.nim.invalid';
  if (!c.program.trim()) e.program = 'form.required';
  if (!c.graduationDate) e.graduationDate = 'form.required';
  else if (!/^\d{4}-\d{2}-\d{2}$/.test(c.graduationDate) || Number.isNaN(Date.parse(c.graduationDate))) e.graduationDate = 'form.date.invalid';
  if (!c.certificateNumber.trim()) e.certificateNumber = 'form.required';
  return e;
}

interface Props {
  initial?: Partial<Claims>;
  idPrefix: string;
  submitLabel: string;
  busy?: boolean;
  allowBackfill?: boolean;
  onSubmit: (claims: Claims, backfill: boolean) => void;
  extra?: ReactNode;
}

export function ClaimsForm({ initial, idPrefix, submitLabel, busy, allowBackfill, onSubmit, extra }: Props) {
  const { t } = useI18n();
  const [c, setC] = useState<Claims>({
    name: initial?.name ?? '',
    nim: initial?.nim ?? '',
    program: initial?.program ?? '',
    graduationDate: initial?.graduationDate ?? '',
    certificateNumber: initial?.certificateNumber ?? '',
  });
  const [backfill, setBackfill] = useState(false);
  const [errors, setErrors] = useState<ClaimErrors>({});

  function submit(e: FormEvent) {
    e.preventDefault();
    const errs = validateClaims(c);
    setErrors(errs);
    if (Object.keys(errs).length === 0) {
      onSubmit(
        { name: c.name.trim(), nim: c.nim.trim(), program: c.program.trim(), graduationDate: c.graduationDate, certificateNumber: c.certificateNumber.trim() },
        backfill,
      );
    }
  }

  const field = (k: keyof Claims, label: Key, type = 'text', autoComplete = 'off') => {
    const id = `${idPrefix}-${k}`;
    return (
      <div className="field">
        <label htmlFor={id}>{t(label)}</label>
        <input
          id={id}
          type={type}
          value={c[k]}
          autoComplete={autoComplete}
          aria-invalid={errors[k] ? true : undefined}
          aria-describedby={errors[k] ? `${id}-err` : undefined}
          onChange={(e) => setC({ ...c, [k]: e.target.value })}
        />
        {errors[k] && (
          <span id={`${id}-err`} className="field-error" role="alert">
            {t(errors[k]!)}
          </span>
        )}
      </div>
    );
  };

  return (
    <form onSubmit={submit} className="form" noValidate>
      <div className="grid2">
        {field('name', 'claims.name')}
        {field('nim', 'claims.nim')}
        {field('program', 'claims.program')}
        {field('graduationDate', 'claims.graduationDate', 'date')}
        {field('certificateNumber', 'claims.certificateNumber')}
      </div>
      {allowBackfill && (
        <label className="check">
          <input type="checkbox" checked={backfill} onChange={(e) => setBackfill(e.target.checked)} /> {t('claims.backfill')}
        </label>
      )}
      {extra}
      <p className="muted">{t('claims.siakadHint')}</p>
      <p className="muted">{t('claims.privacy')}</p>
      <button type="submit" className="btn primary" disabled={busy}>
        {submitLabel}
      </button>
    </form>
  );
}
