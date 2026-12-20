import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { AuditView } from '../api/types';
import { renderApp } from '../test/utils';
import { RegulatorDashboard } from './RegulatorDashboard';

const base: AuditView = {
  entries: [
    {
      seq: 1,
      actor: 'u:abc',
      diplomaId: 'dpl-1',
      verdict: 'VALID',
      at: '2026-12-16T10:00:00Z',
      prevHash: '00'.repeat(32),
      hash: 'ab'.repeat(32),
    },
  ],
  anchors: [{ seq: 1, headHash: 'cd'.repeat(32), count: 7 }],
};

const withHistory: AuditView = {
  ...base,
  history: [
    { txId: 'mocktx000001', timestamp: '2026-12-16T09:00:00Z', status: 'ACTIVE', version: 1, isDelete: false },
    { txId: 'mocktx000002', timestamp: '2026-12-16T09:30:00Z', status: 'REVOKED', version: 1, isDelete: false },
  ],
};

async function openAudit(api: { audit: ReturnType<typeof vi.fn> }) {
  renderApp(<RegulatorDashboard />, {
    roles: ['regulator-admin'],
    api: { ...api, listIssuers: vi.fn().mockResolvedValue([]), verifyChain: vi.fn() } as never,
  });
  await userEvent.click(screen.getByRole('tab', { name: 'Jejak audit' }));
}

describe('regulator audit view: ledger history', () => {
  it('filters by diploma ID and shows the on-chain history table with tx id, time, status and version', async () => {
    const audit = vi.fn().mockImplementation((id?: string) => Promise.resolve(id ? withHistory : base));
    await openAudit({ audit });
    // tanpa filter ga ada tabel riwayat
    expect(await screen.findByText('u:abc')).toBeInTheDocument();
    expect(screen.queryByTestId('ledger-history')).not.toBeInTheDocument();
    expect(screen.getByText(/jumlah entri: 7/)).toBeInTheDocument();

    await userEvent.type(screen.getByLabelText(/Saring menurut nomor referensi/), '  dpl-1 ');
    await userEvent.click(screen.getByRole('button', { name: 'Terapkan' }));

    const box = await screen.findByTestId('ledger-history');
    expect(audit).toHaveBeenLastCalledWith('dpl-1');
    expect(within(box).getByRole('heading', { name: 'Riwayat transaksi di ledger' })).toBeInTheDocument();
    const rows = within(box).getAllByRole('row');
    expect(rows).toHaveLength(3); // header + 2 transaksi
    expect(rows[1]).toHaveTextContent('mocktx000001');
    expect(rows[1]).toHaveTextContent('ACTIVE');
    expect(rows[2]).toHaveTextContent('mocktx000002');
    expect(rows[2]).toHaveTextContent('REVOKED');
    expect(within(box).getByText(/simulasi di memori/)).toBeInTheDocument();
    // kolom waktu sama versi ada
    expect(within(box).getByRole('columnheader', { name: 'Versi' })).toBeInTheDocument();
    expect(within(box).getByRole('columnheader', { name: 'Waktu' })).toBeInTheDocument();
  });

  it('says so when the ledger knows nothing about the filtered reference number', async () => {
    const audit = vi.fn().mockResolvedValue({ entries: [], anchors: [] });
    await openAudit({ audit });
    await userEvent.type(await screen.findByLabelText(/Saring menurut nomor referensi/), 'tidak-ada-0000');
    await userEvent.click(screen.getByRole('button', { name: 'Terapkan' }));
    expect(await screen.findByText(/Riwayat ledger tidak tersedia/)).toBeInTheDocument();
    expect(screen.queryByTestId('ledger-history')).not.toBeInTheDocument();
  });
});
