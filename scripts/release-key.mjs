#!/usr/bin/env node
// Creates the release signing key once, outside the repository, and prints its
// public half (embedded in internal/update/key.go). GodCLI installs an update
// only if this key signed it.
// Key: ~/.godcli-signing/release-ed25519.pem (or GODCLI_RELEASE_KEY).
import { generateKeyPairSync, createPrivateKey, createPublicKey } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

export const KEY = process.env.GODCLI_RELEASE_KEY || path.join(os.homedir(), '.godcli-signing', 'release-ed25519.pem');

export function loadKey() {
  if (!fs.existsSync(KEY)) {
    fs.mkdirSync(path.dirname(KEY), { recursive: true, mode: 0o700 });
    const { privateKey } = generateKeyPairSync('ed25519');
    fs.writeFileSync(KEY, privateKey.export({ type: 'pkcs8', format: 'pem' }), { mode: 0o600 });
  }
  return createPrivateKey(fs.readFileSync(KEY));
}

export function publicKeyBase64(key = loadKey()) {
  const der = createPublicKey(key).export({ type: 'spki', format: 'der' });
  return der.subarray(der.length - 32).toString('base64');
}

if (process.argv[1]?.endsWith('release-key.mjs')) {
  console.log(publicKeyBase64());
}
