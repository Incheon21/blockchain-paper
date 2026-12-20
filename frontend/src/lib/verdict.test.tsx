import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { VERDICTS, type Verdict, type VerifyResult } from '../api/types';
import { ResultView } from '../components/ResultView';
import { VerdictBanner } from '../components/VerdictBanner';
import { I18nProvider } from '../i18n';
import { MemoryRouter } from 'react-router-dom';
import { VERDICT_UI, verdictUi } from './verdict';

const TITLES_ID: Record<Verdict, RegExp> = {
  VALID: /ASLI dan berlaku/,
  INVALID: /TIDAK VALID/,
  REVOKED: /DICABUT/,
  SUPERSEDED: /sudah DIGANTI/,
  NOT_FOUND: /TIDAK DITEMUKAN/,
  INCONCLUSIVE: /Belum dapat dipastikan/,
};

describe('verdict to UI mapping', () => {
  it('covers all six verdicts with a distinct tone and icon', () => {
    expect(Object.keys(VERDICT_UI).sort()).toEqual([...VERDICTS].sort());
    expect(new Set(VERDICTS.map((v) => VERDICT_UI[v].tone)).size).toBe(6);
    expect(new Set(VERDICTS.map((v) => VERDICT_UI[v].icon)).size).toBe(6);
  });

  it('INCONCLUSIVE does not look like INVALID', () => {
    expect(verdictUi('INCONCLUSIVE').tone).not.toBe(verdictUi('INVALID').tone);
    expect(verdictUi('INCONCLUSIVE').icon).not.toBe(verdictUi('INVALID').icon);
  });

  it('falls back to the cautious INCONCLUSIVE presentation for an unknown verdict', () => {
    expect(verdictUi('SOMETHING_NEW').tone).toBe('unsure');
  });

  it.each(VERDICTS)('renders %s in Indonesian with its own title and tone class', (v) => {
    render(
      <I18nProvider initial="id">
        <VerdictBanner verdict={v} />
      </I18nProvider>,
    );
    expect(screen.getByRole('heading', { level: 2 })).toHaveTextContent(TITLES_ID[v]);
    const box = screen.getByRole('status');
    expect(box).toHaveAttribute('data-verdict', v);
    expect(box).toHaveClass(`tone-${VERDICT_UI[v].tone}`);
  });

  it.each(VERDICTS)('renders %s in English', (v) => {
    render(
      <I18nProvider initial="en">
        <VerdictBanner verdict={v} />
      </I18nProvider>,
    );
    expect(screen.getByRole('heading', { level: 2 }).textContent).not.toMatch(TITLES_ID[v]);
  });

  it('uses no blockchain jargon in any Indonesian verdict text', () => {
    for (const v of VERDICTS) {
      const { unmount, container } = render(
        <I18nProvider initial="id">
          <VerdictBanner verdict={v} />
        </I18nProvider>,
      );
      expect(container.textContent ?? '').not.toMatch(/blockchain|ledger|hash|chaincode|oracle|attestation/i);
      unmount();
    }
  });
});

describe('ResultView details', () => {
  const result: VerifyResult = {
    verdict: 'SUPERSEDED',
    checks: {
      found: true,
      documentMatch: true,
      registryStatus: 'SUPERSEDED',
      issuerRegistered: true,
      issuerEnabled: true,
      academicEvidence: 'VALID',
      academicStatus: 'GRADUATED',
      replacedBy: 'dpl-new-0004',
      version: 1,
    },
    verifiedAt: '2026-12-16T06:50:56Z',
    network: 'diplomas @ peer0.itb.local',
  };

  it('lists every check, the replacement link, time, network and the point-in-time note', () => {
    render(
      <I18nProvider initial="id">
        <MemoryRouter>
          <ResultView result={result} issuerMSP="ITBMSP" />
        </MemoryRouter>
      </I18nProvider>,
    );
    for (const label of [
      /Ijazah ditemukan/,
      /Berkas sama dengan/,
      /Status ijazah di catatan/,
      /Penerbit terdaftar/,
      /Penerbit aktif/,
      /Bukti data akademik/,
      /Status kelulusan/,
      /Versi ijazah/,
      /Diganti oleh/,
      /Waktu pemeriksaan/,
      /Sumber pemeriksaan/,
    ]) {
      expect(screen.getByRole('rowheader', { name: label })).toBeInTheDocument();
    }
    expect(screen.getByRole('link', { name: /Periksa versi pengganti/ })).toHaveAttribute(
      'href',
      '/v/ITBMSP/dpl-new-0004',
    );
    expect(screen.getByText(/pemeriksaan pada saat tertentu/)).toBeInTheDocument();
    expect(screen.getByText('diplomas @ peer0.itb.local')).toBeInTheDocument();
  });
});
