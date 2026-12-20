import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { renderApp, fakeAuth } from '../test/utils';
import { RequireRole } from './guards';
import { hasAnyRole, homeFor, userFromToken } from './roles';
import { mockToken, MOCK_PERSONAS } from './mock';

const guarded = (
  <RequireRole roles={['regulator-admin']}>
    <div>SECRET REGULATOR PAGE</div>
  </RequireRole>
);

describe('RequireRole', () => {
  it('redirects anonymous users to /login', () => {
    renderApp(guarded, { path: '/regulator', route: '/regulator', roles: null });
    expect(screen.getByText('LOGIN PAGE')).toBeInTheDocument();
    expect(screen.queryByText('SECRET REGULATOR PAGE')).not.toBeInTheDocument();
  });

  it('shows an access-denied alert for the wrong role', () => {
    renderApp(guarded, { path: '/regulator', route: '/regulator', roles: ['student'] });
    expect(screen.getByRole('alert')).toHaveTextContent(/Akses ditolak/);
    expect(screen.queryByText('SECRET REGULATOR PAGE')).not.toBeInTheDocument();
  });

  it('renders the page for an allowed role', () => {
    renderApp(guarded, { path: '/regulator', route: '/regulator', roles: ['regulator-admin'] });
    expect(screen.getByText('SECRET REGULATOR PAGE')).toBeInTheDocument();
  });

  it('allows any of several listed roles', () => {
    renderApp(
      <RequireRole roles={['institution-registrar', 'institution-admin']}>
        <div>INSTITUTION</div>
      </RequireRole>,
      { path: '/i', route: '/i', roles: ['institution-admin'] },
    );
    expect(screen.getByText('INSTITUTION')).toBeInTheDocument();
  });

  it('shows a loading state, not the page, while the session is being restored', () => {
    renderApp(guarded, {
      path: '/regulator',
      route: '/regulator',
      auth: fakeAuth(['regulator-admin'], { status: 'loading', user: null }),
    });
    expect(screen.getByRole('status')).toBeInTheDocument();
    expect(screen.queryByText('SECRET REGULATOR PAGE')).not.toBeInTheDocument();
  });
});

describe('roles helpers', () => {
  it('hasAnyRole', () => {
    expect(hasAnyRole({ roles: ['student'] }, ['student', 'regulator-admin'])).toBe(true);
    expect(hasAnyRole({ roles: ['student'] }, ['regulator-admin'])).toBe(false);
    expect(hasAnyRole(null, ['student'])).toBe(false);
  });

  it('parses roles, msp and nim from the access token and ignores unknown roles', () => {
    const p = MOCK_PERSONAS.find((x) => x.id === 'itb-admin1')!;
    const u = userFromToken(mockToken({ ...p, roles: [...p.roles, 'offline_access' as never] }));
    expect(u.roles).toEqual(['institution-admin']);
    expect(u.msp).toBe('ITBMSP');
    expect(userFromToken(mockToken(MOCK_PERSONAS.find((x) => x.id === 'student-2001')!)).nim).toBe('13520001');
  });

  it('returns no roles for a garbage token', () => {
    expect(userFromToken('not-a-jwt').roles).toEqual([]);
  });

  it('homeFor picks the right dashboard', () => {
    expect(homeFor({ roles: ['regulator-admin'] })).toBe('/regulator');
    expect(homeFor({ roles: ['institution-registrar'] })).toBe('/institution');
    expect(homeFor({ roles: ['student'] })).toBe('/student');
    expect(homeFor(null)).toBe('/verify');
  });
});
