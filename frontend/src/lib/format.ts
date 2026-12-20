export function formatDateTime(iso: string | undefined, lang: string): string {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return new Intl.DateTimeFormat(lang === 'en' ? 'en-GB' : 'id-ID', { dateStyle: 'long', timeStyle: 'short' }).format(
    d,
  );
}

export function formatDate(iso: string | undefined, lang: string): string {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return new Intl.DateTimeFormat(lang === 'en' ? 'en-GB' : 'id-ID', { dateStyle: 'long' }).format(d);
}

export function shortHash(h: string | undefined, n = 10): string {
  if (!h) return '-';
  return h.length <= n * 2 ? h : `${h.slice(0, n)}…${h.slice(-4)}`;
}

export function isExpired(iso: string, now = Date.now()): boolean {
  const t = new Date(iso).getTime();
  return Number.isFinite(t) && t <= now;
}

// ubah nomor ijazah jadi id ledger, "ITB/2024/IJZ/000101" jadi "ITB-2024-IJZ-000101". harus sama
// kaya model.SanitizeDiplomaID di backend
export function normalizeDiplomaId(input: string): string {
  return input
    .trim()
    .replace(/[^A-Za-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
}
