// GAP: the API has no "list my shares" endpoint, so the tokens a student creates are remembered in this browser only.
export interface StoredShare {
  token: string;
  diplomaId: string;
  expiresAt: string;
  createdAt: string;
  revoked?: boolean;
}

const key = (owner: string) => `ijazah.shares.${owner}`;

export function loadShares(owner: string): StoredShare[] {
  try {
    const raw = localStorage.getItem(key(owner));
    const parsed = raw ? (JSON.parse(raw) as StoredShare[]) : [];
    return Array.isArray(parsed) ? parsed : [];
  } catch {
    return [];
  }
}

export function saveShares(owner: string, shares: StoredShare[]): void {
  try {
    localStorage.setItem(key(owner), JSON.stringify(shares));
  } catch {
    /* storage full or unavailable: the list is a convenience only */
  }
}

export function shareUrl(token: string, origin = window.location.origin): string {
  return `${origin}/s/${encodeURIComponent(token)}`;
}

export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    try {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', '');
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand('copy');
      ta.remove();
      return ok;
    } catch {
      return false;
    }
  }
}
