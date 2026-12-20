/** A failed API call, with the server's message. */
export class ApiError extends Error {
  /** The server's error code ("CLOUDFLARE_NAME_TAKEN"…), empty when it sent none. */
  constructor(readonly status: number, message: string, readonly code = '') {
    super(message);
  }
}

/** Calls the GodCLI API; the session cookie goes along by itself. */
export async function api<T>(path: string, init: RequestInit & { json?: unknown } = {}): Promise<T> {
  const { json, ...rest } = init;
  const res = await fetch(`/api${path}`, {
    ...rest,
    credentials: 'same-origin',
    headers: json === undefined ? rest.headers : { 'Content-Type': 'application/json', ...rest.headers },
    body: json === undefined ? rest.body : JSON.stringify(json),
  });
  const body = res.headers.get('Content-Type')?.includes('application/json') ? await res.json() : null;
  if (res.status === 401 && !path.startsWith('/auth/')) signedOut();
  if (!res.ok) throw new ApiError(res.status, body?.error ?? res.statusText, typeof body?.code === 'string' ? body.code : '');
  return body as T;
}

let onSignedOut: (() => void) | undefined;
let signedOutTimer: ReturnType<typeof setTimeout> | undefined;
/** Who learns that the sign-in ran out or was replaced (the app root, to show the sign-in screen). */
export function whenSignedOut(fn: () => void) {
  onSignedOut = fn;
}
function signedOut() {
  clearTimeout(signedOutTimer);
  signedOutTimer = setTimeout(() => onSignedOut?.(), 200);
}

export type AuthStatus = { needsSetup: boolean; signedIn: boolean };

/** Uploads one file as multipart/form-data field "file". */
export function upload<T>(path: string, file: File): Promise<T> {
  const form = new FormData();
  form.append('file', file);
  return api<T>(path, { method: 'POST', body: form });
}
