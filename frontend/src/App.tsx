import { Navigate, Route, Routes } from 'react-router-dom';
import { useAuth } from './auth/AuthProvider';
import { RequireRole } from './auth/guards';
import { homeFor } from './auth/roles';
import { Layout } from './components/Layout';
import { CallbackPage } from './pages/CallbackPage';
import { InstitutionDashboard } from './pages/InstitutionDashboard';
import { LoginPage } from './pages/LoginPage';
import { NotFoundPage } from './pages/NotFoundPage';
import { RegulatorDashboard } from './pages/RegulatorDashboard';
import { ShareViewPage } from './pages/ShareViewPage';
import { StudentDashboard } from './pages/StudentDashboard';
import { VerifyPage } from './pages/VerifyPage';

function Home() {
  const { user } = useAuth();
  // Verifiers are anonymous, so the default landing page is public verification.
  return <Navigate to={user ? homeFor(user) : '/verify'} replace />;
}

export function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<Home />} />
        <Route path="verify" element={<VerifyPage />} />
        <Route path="v/:issuerMSP/:diplomaId" element={<VerifyPage />} />
        <Route path="s/:token" element={<ShareViewPage />} />
        <Route path="login" element={<LoginPage />} />
        <Route path="auth/callback" element={<CallbackPage />} />
        <Route
          path="institution"
          element={
            <RequireRole roles={['institution-registrar', 'institution-admin']}>
              <InstitutionDashboard />
            </RequireRole>
          }
        />
        <Route
          path="student"
          element={
            <RequireRole roles={['student']}>
              <StudentDashboard />
            </RequireRole>
          }
        />
        <Route
          path="regulator"
          element={
            <RequireRole roles={['regulator-admin']}>
              <RegulatorDashboard />
            </RequireRole>
          }
        />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  );
}
