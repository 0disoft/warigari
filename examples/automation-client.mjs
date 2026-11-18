import { spawnSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';

// This client transports explicit requests only. Go owns validation and all effects.
export class WarigariClient {
  constructor({ executable = 'warigari', env = process.env, timeoutMs = 0 } = {}) {
    this.executable = executable;
    this.env = env;
    this.timeoutMs = timeoutMs;
    const { result } = this.invoke(['schema', '--json', '--non-interactive']);
    if (!result.ok) throw new Error('Warigari capabilities could not be read.');
    this.capabilities = result.data;
    this.errorCodes = new Map(result.data.errors.errors.map((e) => [e.code, e.exitCode]));
  }

  invoke(args, input, requestId) {
    const response = spawnSync(this.executable, args, {
      input,
      env: this.env,
      encoding: 'utf8',
      shell: false,
      timeout: this.timeoutMs,
      maxBuffer: 32 * 1024 * 1024
    });
    const uncertain = () => {
      const error = new Error(
        'The CLI response is unavailable. Inspect durable operations before retrying an execution.'
      );
      error.code = 'TRANSPORT_UNCERTAIN';
      error.requestId = requestId;
      return error;
    };
    if (response.error || response.signal) throw uncertain();
    let result;
    try {
      result = JSON.parse(response.stdout);
    } catch {
      throw uncertain();
    }
    if (
      result.apiVersion !== 1 ||
      !Array.isArray(result.errors) ||
      (requestId && result.requestId !== requestId)
    )
      throw uncertain();
    if (this.errorCodes) {
      const expected =
        result.status === 'partially-succeeded'
          ? 6
          : ['cancelled', 'interrupted'].includes(result.status)
            ? 130
            : result.ok
              ? 0
              : (this.errorCodes.get(result.errors[0]?.code) ?? 1);
      if (response.status !== expected) throw uncertain();
    }
    return { result, exitCode: response.status };
  }

  request(
    command,
    {
      arguments: args = {},
      workspaceId,
      mode = 'execute',
      requestId = `req_${randomUUID()}`,
      confirm = false
    } = {}
  ) {
    const document = {
      apiVersion: 1,
      requestId,
      command,
      mode,
      arguments: args,
      ...(workspaceId ? { workspaceId } : {})
    };
    // Confirmation is always the caller's decision; no command is automatically retried.
    return this.invoke(
      ['request', '--file', '-', '--json', '--non-interactive', ...(confirm ? ['--yes'] : [])],
      JSON.stringify(document),
      requestId
    );
  }
}
