import type { ReactNode } from 'react';

export function Loading({ label }: { label: string }) {
  return (
    <div className="state" role="status" aria-live="polite">
      <span className="spinner" aria-hidden="true" />
      <span>{label}</span>
    </div>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <div className="state empty">{children}</div>;
}

export function ErrorNote({
  children,
  onRetry,
  retryLabel,
}: {
  children: ReactNode;
  onRetry?: () => void;
  retryLabel?: string;
}) {
  return (
    <div className="state error" role="alert">
      <span>{children}</span>
      {onRetry && (
        <button type="button" className="btn small" onClick={onRetry}>
          {retryLabel ?? 'Retry'}
        </button>
      )}
    </div>
  );
}
