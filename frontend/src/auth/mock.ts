// login bohongan buat dev, aktif kalo VITE_MOCK_AUTH=1
import type { Role } from '../api/types';

export interface MockPersona {
  id: string;
  label: string;
  name: string;
  roles: Role[];
  msp?: string;
  nim?: string;
}

export const MOCK_PERSONAS: MockPersona[] = [
  { id: 'regulator1', label: 'regulator1 (regulator-admin)', name: 'Regulator Satu', roles: ['regulator-admin'] },
  {
    id: 'itb-registrar1',
    label: 'itb-registrar1 (institution-registrar, ITBMSP)',
    name: 'Registrar ITB',
    roles: ['institution-registrar'],
    msp: 'ITBMSP',
  },
  {
    id: 'itb-admin1',
    label: 'itb-admin1 (institution-admin, ITBMSP)',
    name: 'Admin ITB',
    roles: ['institution-admin'],
    msp: 'ITBMSP',
  },
  {
    id: 'univb-registrar1',
    label: 'univb-registrar1 (institution-registrar, UnivBMSP)',
    name: 'Registrar UnivB',
    roles: ['institution-registrar'],
    msp: 'UnivBMSP',
  },
  {
    id: 'student-2001',
    label: 'student-2001 (student, NIM 13520001)',
    name: 'Mahasiswa 2001',
    roles: ['student'],
    nim: '13520001',
  },
  {
    id: 'student-2002',
    label: 'student-2002 (student, NIM 13520002)',
    name: 'Mahasiswa 2002',
    roles: ['student'],
    nim: '13520002',
  },
];

const b64url = (s: string) =>
  btoa(String.fromCharCode(...new TextEncoder().encode(s)))
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '');

// jwt tanpa tanda tangan yang dingertiin mock server
export function mockToken(p: MockPersona): string {
  const payload = {
    sub: p.id,
    preferred_username: p.id,
    name: p.name,
    realm_access: { roles: p.roles },
    msp: p.msp,
    nim: p.nim,
    exp: Math.floor(Date.now() / 1000) + 8 * 3600,
  };
  return `${b64url(JSON.stringify({ alg: 'none', typ: 'JWT' }))}.${b64url(JSON.stringify(payload))}.mock`;
}
