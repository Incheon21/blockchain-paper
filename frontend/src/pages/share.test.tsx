import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import type { DiplomaView, VerifyResult } from '../api/types';
import { renderApp } from '../test/utils';
import { loadShares } from '../lib/shareStore';
import { ShareViewPage } from './ShareViewPage';
import { StudentDashboard } from './StudentDashboard';
import { VerifyPage } from './VerifyPage';
import { sha256Hex } from '../lib/hash';

const diploma: DiplomaView = {
  diplomaId: 'dpl-valid-0001',
  issuerMSP: 'ITBMSP',
  version: 1,
  status: 'ACTIVE',
  documentHash: 'ab'.repeat(32),
  issuedAt: '2024-07-20T08:00:00Z',
  certificateNumber: 'ITB/2024/0001',
};

const valid: VerifyResult = {
  verdict: 'VALID',
  checks: {
    found: true,
    documentMatch: true,
    registryStatus: 'ACTIVE',
    issuerRegistered: true,
    issuerEnabled: true,
    academicEvidence: 'VALID',
    academicStatus: 'GRADUATED',
    version: 1,
  },
  verifiedAt: '2026-12-16T06:50:56Z',
};

describe('student share-link flow', () => {
  it('creates a link with the chosen expiry, shows it, copies it, and revokes it', async () => {
    const user = userEvent.setup();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    const api = {
      myDiplomas: vi.fn().mockResolvedValue([diploma]),
      createShare: vi
        .fn()
        .mockResolvedValue({ token: 'tok123', expiresAt: new Date(Date.now() + 7 * 86400_000).toISOString() }),
      revokeShare: vi.fn().mockResolvedValue(undefined),
    };
    renderApp(<StudentDashboard />, { roles: ['student'], api });

    await screen.findByText(/ITB\/2024\/0001/);
    expect(screen.getByText(/Belum ada tautan/)).toBeInTheDocument();

    await user.selectOptions(screen.getByLabelText('Berlaku selama'), '168');
    await user.click(screen.getByRole('button', { name: 'Buat tautan berbagi' }));
    await waitFor(() => expect(api.createShare).toHaveBeenCalledWith('dpl-valid-0001', 168));

    const link = (await screen.findByLabelText('Tautan berbagi', { selector: 'input' })) as HTMLInputElement;
    expect(link.value).toBe(`${window.location.origin}/s/tok123`);
    expect(loadShares('u1')).toHaveLength(1); // diinget di browser, api-nya ga punya daftar link

    await user.click(screen.getByRole('button', { name: 'Salin tautan' }));
    expect(writeText).toHaveBeenCalledWith(`${window.location.origin}/s/tok123`);
    expect(await screen.findByRole('button', { name: 'Tersalin' })).toBeInTheDocument();

    // cabut harus dikonfirmasi dulu
    await user.click(screen.getByRole('button', { name: 'Cabut tautan' }));
    expect(api.revokeShare).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Ya, cabut' }));
    await waitFor(() => expect(api.revokeShare).toHaveBeenCalledWith('tok123'));
    const item = screen.getByRole('listitem');
    expect(within(item).getByText('Dicabut')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Cabut tautan' })).not.toBeInTheDocument();
  });

  it('does not offer sharing for a revoked diploma and shows an empty state when there are none', async () => {
    const api = { myDiplomas: vi.fn().mockResolvedValueOnce([{ ...diploma, status: 'REVOKED' }]) };
    const { unmount } = renderApp(<StudentDashboard />, { roles: ['student'], api });
    await screen.findByText(/tidak berlaku, sehingga tidak dapat dibagikan/);
    expect(screen.queryByRole('button', { name: 'Buat tautan berbagi' })).not.toBeInTheDocument();
    unmount();

    renderApp(<StudentDashboard />, { roles: ['student'], api: { myDiplomas: vi.fn().mockResolvedValue([]) } });
    expect(await screen.findByText(/Belum ada ijazah atas nama Anda/)).toBeInTheDocument();
  });

  it('shows the API error when creating a link fails', async () => {
    const user = userEvent.setup();
    const api = {
      myDiplomas: vi.fn().mockResolvedValue([diploma]),
      createShare: vi.fn().mockRejectedValue(new ApiError(403)),
    };
    renderApp(<StudentDashboard />, { roles: ['student'], api });
    await user.click(await screen.findByRole('button', { name: 'Buat tautan berbagi' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(/tidak berhak/);
  });
});

describe('share view /s/:token', () => {
  it('shows the verdict, expiry and a PDF link for a live token', async () => {
    const api = {
      getShare: vi
        .fn()
        .mockResolvedValue({ result: valid, expiresAt: '2030-01-01T00:00:00Z', pdfUrl: '/api/v1/share/tok/pdf' }),
      sharePdfUrl: (t: string) => `http://api/share/${t}/pdf`,
    };
    renderApp(<ShareViewPage />, { path: '/s/:token', route: '/s/tok', api });
    expect(await screen.findByRole('heading', { name: /ASLI dan berlaku/ })).toBeInTheDocument();
    expect(api.getShare).toHaveBeenCalledWith('tok');
    expect(screen.getByRole('link', { name: /Buka berkas ijazah/ })).toHaveAttribute(
      'href',
      'http://api/share/tok/pdf',
    );
  });

  it('explains an expired or revoked link (404) without a verdict', async () => {
    const api = { getShare: vi.fn().mockRejectedValue(new ApiError(404)), sharePdfUrl: () => '' };
    renderApp(<ShareViewPage />, { path: '/s/:token', route: '/s/gone', api });
    expect(await screen.findByTestId('share-gone')).toHaveTextContent(/kedaluwarsa|dicabut/);
    expect(screen.queryByRole('heading', { name: /ASLI/ })).not.toBeInTheDocument();
  });
});

describe('public verification', () => {
  it('sends only the SHA-256 digest of the chosen PDF, never the file', async () => {
    const user = userEvent.setup();
    const api = { verify: vi.fn().mockResolvedValue(valid) };
    renderApp(<VerifyPage />, { path: '/v/:issuerMSP/:diplomaId', route: '/v/ITBMSP/dpl-valid-0001', api });

    const pdfBytes = '%PDF-1.4\nhello synthetic diploma\n%%EOF';
    const file = new File([pdfBytes], 'ijazah.pdf', { type: 'application/pdf' });
    await user.upload(screen.getByLabelText('Berkas PDF ijazah'), file);
    await screen.findByTestId('file-name');
    await user.click(screen.getByRole('button', { name: 'Periksa ijazah' }));

    const expected = await sha256Hex(new TextEncoder().encode(pdfBytes));
    await waitFor(() => expect(api.verify).toHaveBeenCalledTimes(1));
    expect(api.verify).toHaveBeenCalledWith({
      issuerMSP: 'ITBMSP',
      diplomaId: 'dpl-valid-0001',
      documentDigest: expected,
    });
    expect(await screen.findByRole('heading', { name: /ASLI dan berlaku/ })).toBeInTheDocument();
  });

  it('rejects a non-PDF file before any request is made', async () => {
    const user = userEvent.setup();
    const api = { verify: vi.fn() };
    renderApp(<VerifyPage />, { path: '/verify', route: '/verify', api });
    await user.upload(
      screen.getByLabelText('Berkas PDF ijazah'),
      new File(['<html></html>'], 'x.pdf', { type: 'application/pdf' }),
    );
    expect(await screen.findByText(/bukan PDF/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Periksa ijazah' })).toBeDisabled();
    expect(api.verify).not.toHaveBeenCalled();
  });
});
