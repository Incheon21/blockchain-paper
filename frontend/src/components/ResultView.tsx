import type { VerifyResult } from '../api/types';
import { VerdictBanner } from './VerdictBanner';
import { CheckDetails } from './CheckDetails';

export function ResultView({
  result,
  issuerMSP,
  focus,
}: {
  result: VerifyResult;
  issuerMSP?: string;
  focus?: boolean;
}) {
  return (
    <div className="result">
      <VerdictBanner verdict={result.verdict} focus={focus} />
      <CheckDetails result={result} issuerMSP={issuerMSP} />
    </div>
  );
}
