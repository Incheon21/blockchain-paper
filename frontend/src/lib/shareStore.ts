// api-nya ga punya endpoint daftar link, jadi token yang dibikin diinget di browser ini aja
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
    // storage penuh atau ga bisa dipake, ga masalah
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
