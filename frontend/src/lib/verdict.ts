import type { Verdict } from '../api/types';

export type Tone = 'ok' | 'bad' | 'revoked' | 'replaced' | 'missing' | 'unsure';

export interface VerdictUi {
  tone: Tone;
  icon: string; // hiasan doang, artinya tetep ada di teks
  // key i18n
  title: string;
  summary: string;
  next: string;
}

// tampilan tiap putusan
export const VERDICT_UI: Record<Verdict, VerdictUi> = {
  VALID: {
    tone: 'ok',
    icon: '✓',
    title: 'verdict.VALID.title',
    summary: 'verdict.VALID.summary',
    next: 'verdict.VALID.next',
  },
  INVALID: {
    tone: 'bad',
    icon: '✕',
    title: 'verdict.INVALID.title',
    summary: 'verdict.INVALID.summary',
    next: 'verdict.INVALID.next',
  },
  REVOKED: {
    tone: 'revoked',
    icon: '⊘',
    title: 'verdict.REVOKED.title',
    summary: 'verdict.REVOKED.summary',
    next: 'verdict.REVOKED.next',
  },
  SUPERSEDED: {
    tone: 'replaced',
    icon: '↻',
    title: 'verdict.SUPERSEDED.title',
    summary: 'verdict.SUPERSEDED.summary',
    next: 'verdict.SUPERSEDED.next',
  },
  NOT_FOUND: {
    tone: 'missing',
    icon: '∅',
    title: 'verdict.NOT_FOUND.title',
    summary: 'verdict.NOT_FOUND.summary',
    next: 'verdict.NOT_FOUND.next',
  },
  INCONCLUSIVE: {
    tone: 'unsure',
    icon: '?',
    title: 'verdict.INCONCLUSIVE.title',
    summary: 'verdict.INCONCLUSIVE.summary',
    next: 'verdict.INCONCLUSIVE.next',
  },
};

export function verdictUi(v: Verdict | string): VerdictUi {
  return VERDICT_UI[v as Verdict] ?? VERDICT_UI.INCONCLUSIVE;
}
