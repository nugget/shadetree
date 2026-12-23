// A no-referrer page can otherwise send Origin: null on WebKit writes.
export const options = {mode: 'same-origin', referrerPolicy: 'strict-origin', redirect: 'error', cache: 'no-store'};

export async function discover() {
  const response = await fetch('/api/v1/auth/session', {
    ...options, headers: {'X-Shadetree-Session': 'current'}
  });
  if (response.status === 401) return null;
  if (!response.ok) throw new Error('Session lookup failed');
  return response.json();
}
