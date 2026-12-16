import { useEffect, useRef } from 'react';
import type { Verdict } from '../api/types';
import { verdictUi } from '../lib/verdict';
import { useI18n } from '../i18n';

/** Big, plain-language status. Colour is never the only signal: icon, text and border style differ per verdict. */
export function VerdictBanner({ verdict, focus = false }: { verdict: Verdict; focus?: boolean }) {
  const { t } = useI18n();
  const ui = verdictUi(verdict);
  const ref = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (focus) ref.current?.focus();
  }, [focus, verdict]);
  return (
    <div className={`verdict tone-${ui.tone}`} data-verdict={verdict} role="status" aria-live="polite">
      <div className="verdict-icon" aria-hidden="true">
        {ui.icon}
      </div>
      <div className="verdict-body">
        <h2 tabIndex={-1} ref={ref} className="verdict-title">
          {t(ui.title as never)}
        </h2>
        <p className="verdict-summary">{t(ui.summary as never)}</p>
        <p className="verdict-next">{t(ui.next as never)}</p>
      </div>
    </div>
  );
}
