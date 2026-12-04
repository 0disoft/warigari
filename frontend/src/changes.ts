// Refresh observers share invalidation only; domain state remains owned by Go.
const changes = new EventTarget();
export function refreshWorkbench() {
  changes.dispatchEvent(new Event('change'));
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
  refresh: () => void | Promise<void>,
  busy: () => boolean = () => false,
  invalidate: () => void = () => {}
) {
  let timer: ReturnType<typeof setTimeout>;
  let disposed = false;
  const run = () => {
    if (disposed) return;
    if (busy()) {
      timer = setTimeout(run, 120);
      return;
    }
    void refresh();
  };
  const changed = () => {
    invalidate();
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
      'plan.apply',
      'storage.restore',
      'auth.select',
      'github.create',
      'repo.publish',
      'operation.resume',
      'operation.cancel'
    ].includes(name) ||
    /^(workspace\.(create|attach|select|set-root|remove|rename)|category\.(add|edit|rename|move|remove|place)|repo\.(add|edit|rename|move|remove|bind|clone|fetch|pull|push|place)|orphan\.remove|sync\.(connect|create|upload|download)|scan\.register)$/.test(
      name
    )
  );
}
