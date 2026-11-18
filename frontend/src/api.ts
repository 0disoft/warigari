import { invalidatesWorkbench, refreshWorkbench } from './changes';
export interface Envelope<T> {
  apiVersion: number;
  requestId: string;
  ok: boolean;
  status: string;
  data: T;
  errors: { code: string; message: string }[];
}

export interface Version {
  version: string;
  phase: number;
  packaged?: boolean;
  platform: string;
  architecture: string;
  implementedCommands: string[];
}

export interface Doctor {
  ready: boolean;
  checks: { name: string; status: string; path?: string; message: string }[];
  directories: Record<string, string>;
}

let csrf = '';

async function read<T>(response: Response): Promise<T> {
  const result = (await response.json()) as Envelope<T>;
  if (!response.ok || !result.ok)
    throw new Error(
      result.errors?.[0]?.message ?? 'The local service could not complete this request.'
    );
  return result.data;
}

export async function connect(): Promise<void> {
  const token = new URLSearchParams(location.hash.slice(1)).get('bootstrap');
  if (token) history.replaceState(null, '', location.pathname);
  const session = token
    ? await read<{ csrfToken: string }>(
        await fetch('/api/v1/session/bootstrap', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ token }),
          credentials: 'same-origin'
        })
      )
    : await read<{ csrfToken: string }>(
        await fetch('/api/v1/session', { credentials: 'same-origin' })
      );
  csrf = session.csrfToken;
}

export async function command<T>(
  name: string,
  args: Record<string, unknown> = {},
  workspaceId?: string,
  mode = 'execute',
  signal?: AbortSignal
): Promise<T> {
  const result = await commandOutcome<T>(name, args, workspaceId, mode, signal);
  if (!result.ok)
    throw new Error(
      result.errors?.[0]?.message ?? 'The local service could not complete this request.'
    );
  return result.data;
}

export async function disconnect(): Promise<void> {
  await read(
    await fetch('/api/v1/session', {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'X-Warigari-CSRF': csrf }
    })
  );
  csrf = '';
}

// Git batches retain item outcomes even when the overall command fails.
export async function commandOutcome<T>(
  name: string,
  args: Record<string, unknown> = {},
  workspaceId?: string,
  mode = 'execute',
  signal?: AbortSignal
): Promise<Envelope<T>> {
  try {
    const response = await fetch('/api/v1/commands', {
      method: 'POST',
      credentials: 'same-origin',
      signal,
      headers: { 'Content-Type': 'application/json', 'X-Warigari-CSRF': csrf },
      body: JSON.stringify({
        apiVersion: 1,
        requestId: `req_${crypto.randomUUID()}`,
        command: name,
        mode,
        arguments: args,
        ...(workspaceId ? { workspaceId } : {})
      })
    });
    const result = (await response.json()) as Envelope<T>;
    if (result.apiVersion !== 1) throw new Error('The command response is unavailable.');
    return result;
  } finally {
    if (invalidatesWorkbench(name, mode)) refreshWorkbench();
  }
}
