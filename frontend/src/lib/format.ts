export function formatDateTime(iso: string | undefined, lang: string): string {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return new Intl.DateTimeFormat(lang === 'en' ? 'en-GB' : 'id-ID', { dateStyle: 'long', timeStyle: 'short' }).format(d);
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

/**
 * Turns what a person copies from a diploma into the ID the ledger uses: the printed certificate number
 * "ITB/2024/IJZ/000101" becomes "ITB-2024-IJZ-000101" (the "ID:" line of a replacement diploma, e.g.
 * "ITB-2023-IJZ-000055-v2", passes through unchanged). Mirrors model.SanitizeDiplomaID in the backend.
 */
export function normalizeDiplomaId(input: string): string {
  return input
    .trim()
    .replace(/[^A-Za-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
}
