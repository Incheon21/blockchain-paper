// file-nya ga pernah keluar dari browser, yang dikirim cuma hash

function toHex(buf: ArrayBuffer): string {
  return Array.from(new Uint8Array(buf), (b) => b.toString(16).padStart(2, '0')).join('');
}

function readBlob(blob: Blob): Promise<ArrayBuffer> {
  if (typeof blob.arrayBuffer === 'function') return blob.arrayBuffer();
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(r.result as ArrayBuffer);
    r.onerror = () => reject(r.error ?? new Error('read failed'));
    r.readAsArrayBuffer(blob);
  });
}

export async function sha256Hex(data: Blob | ArrayBuffer | Uint8Array): Promise<string> {
  let bytes: ArrayBuffer;
  if (data instanceof ArrayBuffer) bytes = data;
  else if (ArrayBuffer.isView(data)) {
    bytes = data.buffer.slice(data.byteOffset, data.byteOffset + data.byteLength) as ArrayBuffer;
  } else bytes = await readBlob(data);
  return toHex(await globalThis.crypto.subtle.digest('SHA-256', bytes));
}

export const MAX_PDF_BYTES = 25 * 1024 * 1024;

// cek byte awal biar ketauan kalo salah pilih file
export async function looksLikePdf(file: Blob): Promise<boolean> {
  const head = new Uint8Array(await readBlob(file.slice(0, 5)));
  return head.length >= 5 && String.fromCharCode(...head) === '%PDF-';
}
