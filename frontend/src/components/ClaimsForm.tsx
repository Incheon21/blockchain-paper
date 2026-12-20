import type { ReactNode } from 'react';
import { useEffect, useState, type FormEvent } from 'react';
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
  else if (!/^\d{4}-\d{2}-\d{2}$/.test(c.graduationDate) || Number.isNaN(Date.parse(c.graduationDate)))
    e.graduationDate = 'form.date.invalid';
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
  // demo doang: pilihan mahasiswa lulus dari panel siakad
  siakadMsp?: string;
}

interface SiakadStudent {
  institution: string;
  nim: string;
  name: string;
  program: string;
  status: string;
  graduationDate: string | null;
  certificateNumber: string | null;
}

const SIAKAD_URL = import.meta.env.VITE_SIAKAD_DEMO_URL as string | undefined;
const SIAKAD_KEY = (import.meta.env.VITE_SIAKAD_DEMO_KEY as string | undefined) ?? '';

function SiakadPicker({ msp, onPick }: { msp: string; onPick: (s: SiakadStudent) => void }) {
  const { t } = useI18n();
  const [list, setList] = useState<SiakadStudent[] | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    fetch(`${SIAKAD_URL}/demo/students`, { headers: { 'X-API-Key': SIAKAD_KEY } })
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(String(r.status)))))
      .then(
        (j: { students: SiakadStudent[] }) =>
          live && setList(j.students.filter((s) => s.institution === msp && s.status === 'GRADUATED')),
      )
      .catch(() => live && setFailed(true));
    return () => {
      live = false;
    };
  }, [msp]);
  if (failed) return <p className="muted">{t('claims.pick.failed')}</p>;
  if (!list) return null;
  return (
    <div className="field">
      <label htmlFor="siakad-pick">{t('claims.pick')}</label>
      <select
        id="siakad-pick"
        defaultValue=""
        onChange={(e) => {
          const s = list.find((x) => x.nim === e.target.value);
          if (s) onPick(s);
        }}
      >
        <option value="">{t('claims.pick.placeholder')}</option>
        {list.map((s) => (
          <option key={s.nim} value={s.nim}>
            {s.name} · {s.nim} · {s.program}
          </option>
        ))}
      </select>
      <small>{t('claims.pick.help')}</small>
    </div>
  );
}

export function ClaimsForm({ initial, idPrefix, submitLabel, busy, allowBackfill, onSubmit, extra, siakadMsp }: Props) {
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
        {
          name: c.name.trim(),
          nim: c.nim.trim(),
          program: c.program.trim(),
          graduationDate: c.graduationDate,
          certificateNumber: c.certificateNumber.trim(),
        },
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
      {SIAKAD_URL && siakadMsp && (
        <SiakadPicker
          msp={siakadMsp}
          onPick={(s) => {
            setErrors({});
            setC({
              name: s.name,
              nim: s.nim,
              program: s.program,
              graduationDate: s.graduationDate ?? '',
              certificateNumber: s.certificateNumber ?? '',
            });
          }}
        />
      )}
      <div className="grid2">
        {field('name', 'claims.name')}
        {field('nim', 'claims.nim')}
        {field('program', 'claims.program')}
        {field('graduationDate', 'claims.graduationDate', 'date')}
        {field('certificateNumber', 'claims.certificateNumber')}
      </div>
      {allowBackfill && (
        <label className="check">
          <input type="checkbox" checked={backfill} onChange={(e) => setBackfill(e.target.checked)} />{' '}
          {t('claims.backfill')}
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
