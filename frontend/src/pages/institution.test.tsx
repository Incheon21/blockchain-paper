import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import type { DiplomaView } from '../api/types';
import { renderApp } from '../test/utils';
import { InstitutionDashboard } from './InstitutionDashboard';

const d: DiplomaView = {
  diplomaId: 'dpl-1',
  issuerMSP: 'ITBMSP',
  version: 1,
  status: 'ACTIVE',
  documentHash: 'cd'.repeat(32),
  issuedAt: '2024-07-20T08:00:00Z',
  holderName: 'Budi Santoso',
  certificateNumber: 'ITB/2024/0001',
};

async function fillIssue(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: 'Terbitkan ijazah' }));
  await user.type(screen.getByLabelText('Nama lengkap'), 'Budi Santoso');
  await user.type(screen.getByLabelText('NIM'), '00000000');
  await user.type(screen.getByLabelText('Program studi'), 'Teknik Informatika');
  await user.type(screen.getByLabelText('Tanggal lulus'), '2024-07-20');
  await user.type(screen.getByLabelText('Nomor ijazah'), 'ITB/2024/0099');
}

describe('institution dashboard', () => {
  it('registrar sees the issue button but no revoke/replace; admin the reverse', async () => {
    const api = { listDiplomas: vi.fn().mockResolvedValue([d]) };
    const { unmount } = renderApp(<InstitutionDashboard />, { roles: ['institution-registrar'], api });
    await screen.findByText('ITB/2024/0001');
    expect(screen.getByRole('button', { name: 'Terbitkan ijazah' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Cabut' })).not.toBeInTheDocument();
    unmount();

    renderApp(<InstitutionDashboard />, { roles: ['institution-admin'], api });
    await screen.findByText('ITB/2024/0001');
    expect(screen.queryByRole('button', { name: 'Terbitkan ijazah' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Cabut' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Koreksi' })).toBeInTheDocument();
  });

  it('validates required fields before calling the API', async () => {
    const user = userEvent.setup();
    const api = { listDiplomas: vi.fn().mockResolvedValue([]), issueDiploma: vi.fn() };
    renderApp(<InstitutionDashboard />, { roles: ['institution-registrar'], api });
    await user.click(await screen.findByRole('button', { name: 'Terbitkan ijazah' }));
    await user.click(screen.getByRole('button', { name: 'Terbitkan' }));
    expect((await screen.findAllByText('Wajib diisi.')).length).toBe(5);
    expect(api.issueDiploma).not.toHaveBeenCalled();
  });

  it('shows pending then committed for a successful issue', async () => {
    const user = userEvent.setup();
    let resolve!: (v: DiplomaView) => void;
    const api = {
      listDiplomas: vi.fn().mockResolvedValue([]),
      issueDiploma: vi.fn().mockReturnValue(new Promise<DiplomaView>((r) => (resolve = r))),
    };
    renderApp(<InstitutionDashboard />, { roles: ['institution-registrar'], api });
    await screen.findByText(/Belum ada ijazah yang diterbitkan/);
    await fillIssue(user);
    await user.click(screen.getByRole('button', { name: 'Terbitkan' }));
    const item = await screen.findByText(/Penerbitan: ITB\/2024\/0099/);
    expect(item.closest('li')).toHaveAttribute('data-state', 'pending');
    resolve(d);
    await waitFor(() => expect(item.closest('li')).toHaveAttribute('data-state', 'committed'));
    expect(api.listDiplomas).toHaveBeenCalledTimes(2); // di-refresh abis commit
  });

  it('shows the chaincode code and oracle reason when issuance is rejected (422)', async () => {
    const user = userEvent.setup();
    const api = {
      listDiplomas: vi.fn().mockResolvedValue([]),
      issueDiploma: vi
        .fn()
        .mockRejectedValue(new ApiError(422, { code: 'E_ATTESTATION_NO_RECORD', reason: 'UNKNOWN_STUDENT' })),
    };
    renderApp(<InstitutionDashboard />, { roles: ['institution-registrar'], api });
    await screen.findByText(/Belum ada ijazah/);
    await fillIssue(user);
    await user.click(screen.getByRole('button', { name: 'Terbitkan' }));
    const item = (await screen.findByText(/Layanan akademik tidak menemukan mahasiswa/)).closest('li')!;
    expect(item).toHaveAttribute('data-state', 'failed');
    expect(item).toHaveTextContent('NIM tidak dikenal di data akademik');
    expect(item).toHaveTextContent('E_ATTESTATION_NO_RECORD / UNKNOWN_STUDENT');
  });

  it('keeps an outage (502) as pending with the retry explanation, not as failed', async () => {
    const user = userEvent.setup();
    const api = {
      listDiplomas: vi.fn().mockResolvedValue([]),
      issueDiploma: vi.fn().mockRejectedValue(new ApiError(502)),
    };
    renderApp(<InstitutionDashboard />, { roles: ['institution-registrar'], api });
    await screen.findByText(/Belum ada ijazah/);
    await fillIssue(user);
    await user.click(screen.getByRole('button', { name: 'Terbitkan' }));
    const item = (await screen.findByText(/dicoba lagi otomatis/)).closest('li')!;
    expect(item).toHaveAttribute('data-state', 'pending');
  });

  it('revoke requires a reason and an explicit confirmation', async () => {
    const user = userEvent.setup();
    const api = { listDiplomas: vi.fn().mockResolvedValue([d]), revokeDiploma: vi.fn().mockResolvedValue({}) };
    renderApp(<InstitutionDashboard />, { roles: ['institution-admin'], api });
    await user.click(await screen.findByRole('button', { name: 'Cabut' }));
    const confirm = screen.getByRole('button', { name: 'Cabut ijazah' });
    expect(confirm).toBeDisabled();
    await user.selectOptions(screen.getByLabelText('Alasan'), 'FRAUD_CONFIRMED');
    await user.click(screen.getByLabelText(/Saya mengerti/));
    await user.click(confirm);
    await waitFor(() => expect(api.revokeDiploma).toHaveBeenCalledWith('dpl-1', 'FRAUD_CONFIRMED'));
  });
});
