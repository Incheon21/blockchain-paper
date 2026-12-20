import { describe, expect, it } from 'vitest';
import { looksLikePdf, sha256Hex } from './hash';

const enc = (s: string) => new TextEncoder().encode(s);

describe('sha256Hex', () => {
  // test vector dari nist fips 180-4
  it('matches the known vector for "abc"', async () => {
    expect(await sha256Hex(enc('abc'))).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
  });

  it('matches the known vector for the empty input', async () => {
    expect(await sha256Hex(new Uint8Array())).toBe('e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855');
  });

  it('matches the 448-bit NIST vector', async () => {
    expect(await sha256Hex(enc('abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq'))).toBe(
      '248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1',
    );
  });

  it('hashes a File/Blob the same as raw bytes', async () => {
    const file = new File([enc('abc')], 'x.pdf', { type: 'application/pdf' });
    expect(await sha256Hex(file)).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
  });

  it('respects the view window of a subarray', async () => {
    const whole = enc('xxabcxx');
    expect(await sha256Hex(whole.subarray(2, 5))).toBe(
      'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad',
    );
  });

  it('is sensitive to a one-byte change (tamper detection)', async () => {
    expect(await sha256Hex(enc('abd'))).not.toBe(await sha256Hex(enc('abc')));
  });
});

describe('looksLikePdf', () => {
  it('accepts a PDF header and rejects other content', async () => {
    expect(await looksLikePdf(new Blob(['%PDF-1.4\n...']))).toBe(true);
    expect(await looksLikePdf(new Blob(['<html>']))).toBe(false);
  });
});

import { normalizeDiplomaId } from './format';

describe('normalizeDiplomaId', () => {
  it('turns the printed certificate number into the ledger ID', () => {
    expect(normalizeDiplomaId('ITB/2024/IJZ/000101')).toBe('ITB-2024-IJZ-000101');
    expect(normalizeDiplomaId('  UNIVB/2024/0001 ')).toBe('UNIVB-2024-0001');
  });
  it('leaves an ID that is already normalised alone', () => {
    expect(normalizeDiplomaId('ITB-2023-IJZ-000055-v2')).toBe('ITB-2023-IJZ-000055-v2');
    expect(normalizeDiplomaId('44e8a02c66d250b58b4e56873c5b527b')).toBe('44e8a02c66d250b58b4e56873c5b527b');
  });
});
