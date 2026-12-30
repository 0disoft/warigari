// Refresh observers share invalidation only; domain state remains owned by Go.
const changes = new EventTarget();
const workbenchScopes = ['state', 'catalog', 'placements', 'files', 'git', 'gitStatus', 'sync', 'profile', 'selection', 'remotes'] as const;
export type WorkbenchScope = (typeof workbenchScopes)[number];
export type WorkbenchRevisions = Record<WorkbenchScope, string>;

export function changedScopes(previous: WorkbenchRevisions, next: WorkbenchRevisions) {
  return workbenchScopes.filter(scope => previous[scope] !== next[scope]);
}

export function refreshWorkbench(scopes?: readonly WorkbenchScope[]) {
  changes.dispatchEvent(new CustomEvent('change', { detail: scopes }));
}

export function latestRead<T>(load: () => Promise<T>, publish: (data: T) => void) {
  let generation = 0;
  return {
    async refresh() {
      const request = ++generation;
      try {
        const data = await load();
        if (request === generation) publish(data);
      } catch (cause) {
        if (request === generation) throw cause;
      }
    },
    invalidate() {
      generation++;
    }
  };
}

export function watchChanges(
  refresh: (scopes?: readonly WorkbenchScope[]) => void | Promise<void>,
  busy: () => boolean = () => false,
  invalidate: ((affected?: readonly WorkbenchScope[]) => void) | undefined = undefined,
  scopes?: readonly WorkbenchScope[]
) {
  let timer: ReturnType<typeof setTimeout>;
  let disposed = false;
  let refreshAll = false;
  const pending = new Set<WorkbenchScope>();
  const run = () => {
    if (disposed) return;
    if (busy()) {
      timer = setTimeout(run, 120);
      return;
    }
    const affected = refreshAll ? undefined : [...pending];
    pending.clear();
    refreshAll = false;
    void refresh(affected);
  };
  const changed = (event: Event) => {
    const affected = (event as CustomEvent<readonly WorkbenchScope[] | undefined>).detail;
    if (affected && scopes && !affected.some(scope => scopes.includes(scope))) return;
    if (affected) {
      for (const scope of affected) pending.add(scope);
    } else {
      refreshAll = true;
    }
    invalidate?.(affected);
    clearTimeout(timer);
    timer = setTimeout(run, 120);
  };
  changes.addEventListener('change', changed);
  return () => {
    disposed = true;
    clearTimeout(timer);
    changes.removeEventListener('change', changed);
  };
}
export function invalidatesWorkbench(name: string, mode: string) {
  if (mode !== 'execute') return false;
  return (
    [
      'workspace.exclude',
      'plan.apply',
      'storage.restore',
      'auth.select',
      'github.create',
      'repo.publish',
      'repo.set-gitlab',
      'profile.save',
      'session.save',
      'operation.resume',
      'operation.cancel'
    ].includes(name) ||
    /^(workspace\.(create|attach|select|set-root|remove|rename)|category\.(add|edit|rename|move|remove|place)|repo\.(add|edit|rename|move|remove|bind|clone|fetch|pull|push|place)|orphan\.remove|sync\.(connect|create|upload|download)|scan\.register)$/.test(
      name
    )
  );
}
