// How each side of a connection with GodCLI proves it knows the secret in config.json, for the
// worker and the side panel.

const hex = (buf) => [...new Uint8Array(buf)].map((b) => b.toString(16).padStart(2, '0')).join('');

async function proof(token, side, nonce) {
  const enc = new TextEncoder();
  const key = await crypto.subtle.importKey('raw', enc.encode(token), { name: 'HMAC', hash: 'SHA-256' }, false, ['sign']);
  return hex(await crypto.subtle.sign('HMAC', key, enc.encode(side + ':' + nonce)));
}

/** GodCLI's port and the secret, as it wrote them beside these files. */
const config = async () => (await fetch(chrome.runtime.getURL('config.json'), { cache: 'no-store' })).json();
