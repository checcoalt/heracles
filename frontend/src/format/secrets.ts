/** Letters and digits: safe in every config file and shell a secret may pass through. */
const ALPHANUMERIC = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789';

/**
 * A random secret of `length` characters of `alphabet`, from the browser's cryptographic source.
 * Bytes past the largest multiple of the alphabet's size are drawn again, so every character is
 * equally likely.
 */
export function randomSecret(length: number, alphabet: string = ALPHANUMERIC): string {
  const limit = 256 - (256 % alphabet.length);
  let out = '';
  while (out.length < length) {
    for (const b of crypto.getRandomValues(new Uint8Array(length * 2))) {
      if (b < limit) out += alphabet[b % alphabet.length] ?? '';
      if (out.length === length) break;
    }
  }
  return out;
}

/** `bytes` random bytes in base64: the form of a WireGuard key. */
export function randomBase64(bytes: number): string {
  return btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(bytes))));
}

/** The secrets the configuration dialog can make, each in the form its protocol takes. */
export const GENERATE = {
  /** WPA2 and WPA3 take 8 to 63 characters: 24 letters and digits is plenty. */
  passphrase: () => randomSecret(24),
  /** WEP-104 takes exactly 13 characters. */
  wepKey: () => randomSecret(13),
  /** An OSPF MD5 key holds at most 16 characters. */
  ospfKey: () => randomSecret(16),
  radiusSecret: () => randomSecret(32),
  /** A WireGuard private key is 32 random bytes; wg clamps them when it reads the key. */
  wireguardKey: () => randomBase64(32),
};

/** What the backend sends in place of a secret it stores; sent back, it keeps the stored one. */
export const REDACTED_SECRET = '[REDACTED]';
