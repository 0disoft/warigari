import { getContext, setContext } from 'svelte';
import { writable } from 'svelte/store';
import type { Envelope } from './api';

export const toastActions = {
  'sync.upload': 'ui:toast.catalogUpload',
  'sync.download': 'ui:toast.catalogDownload',
  'sync.auto-download': 'ui:toast.automaticDownload',
  'category.place': 'ui:toast.folderPlacement',
  'repo.place': 'ui:toast.repositoryPlacement',
  'repo.clone': 'ui:toast.clone',
  'repo.fetch': 'ui:toast.fetch',
  'repo.pull': 'ui:toast.pull',
  'repo.push': 'ui:toast.push',
  'scan': 'ui:toast.scan',
  'scan.register': 'ui:toast.registration',
  'trash.purge': 'ui:label.trash.purge',
  'trash.restore': 'ui:toast.restore',
  'operation.retry': 'ui:toast.gitRetry',
  'tool.preferences': 'ui:toast.toolPreferences',
  'path.copy': 'ui:toast.pathCopied',
  'workspace.default': 'ui:toast.workspaceDefault',
  'workspace.remove': 'ui:toast.workspaceRemove',
  'project.details': 'ui:toast.projectDetails',
  'workbench.refresh': 'ui:toast.workbenchRefresh'
} as const;

export const toastStatuses = {
  working: 'ui:toast.working',
  completed: 'ui:toast.completed',
  partial: 'ui:toast.partial',
  cancelled: 'ui:toast.cancelled',
  failed: 'ui:toast.failed',
  unconfirmed: 'ui:toast.unconfirmed'
} as const;

export type ToastAction = keyof typeof toastActions;
type ToastStatus = keyof typeof toastStatuses;
type Finished = Exclude<ToastStatus, 'working'>;
type Outcome = Pick<Envelope<unknown>, 'ok' | 'status'>;
interface Notice { id: number; action: ToastAction; status: ToastStatus }

function statusOf(outcome: Outcome): Finished {
  if (outcome.ok) return 'completed';
  if (outcome.status === 'partially-succeeded') return 'partial';
  if (outcome.status === 'cancelled') return 'cancelled';
  if (outcome.status === 'interrupted') return 'unconfirmed';
  return 'failed';
}

function createToasts() {
  const notices = writable<Notice[]>([]);
  const timers = new Map<number, ReturnType<typeof setTimeout>>();
  let nextId = 0;

  function dismiss(id: number) {
    clearTimeout(timers.get(id));
    timers.delete(id);
    notices.update(items => items.filter(item => item.id !== id));
  }

  function publish(action: ToastAction, status: ToastStatus) {
    const id = ++nextId;
    notices.update(items => [...items, { id, action, status }]);
    return id;
  }

  function expire(id: number) {
    timers.set(id, setTimeout(() => dismiss(id), 6000));
  }

  return {
    notices,
    dismiss,
    clear() {
      for (const timer of timers.values()) clearTimeout(timer);
      timers.clear();
      notices.set([]);
    },
    start(action: ToastAction) {
      const id = publish(action, 'working');
      return (outcome: Outcome | Finished) => {
        const status = typeof outcome === 'string' ? outcome : statusOf(outcome);
        notices.update(items => {
          const current = items.find(item => item.id === id && item.status === 'working');
          if (!current) return items;
          if (status === 'completed') expire(id);
          return [...items.filter(item => item.id !== id), { ...current, status }];
        });
      };
    },
    completed(action: ToastAction) {
      expire(publish(action, 'completed'));
    }
  };
}

const context = Symbol('operation toasts');
export const provideToasts = () => setContext(context, createToasts());
export const useToasts = () => getContext<ReturnType<typeof createToasts>>(context);
