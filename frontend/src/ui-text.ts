import type { StoreSnapshot, TypedCall } from '@0disoft/saylo-core';
import { initialCatalogs, initialLocale } from 'virtual:saylo/lazy';
import type { AppSchema } from './saylo-schema';

type Snapshot = StoreSnapshot<AppSchema>;
type PlainCall = Extract<TypedCall<AppSchema>, [string]>;
type PlainKey = PlainCall[0];

export const checkSourceLabels = {
  startup: 'ui:runtime.checkStartup',
  interval: 'ui:runtime.checkInterval',
  manual: 'ui:runtime.checkManual',
  retry: 'ui:runtime.checkRetry',
  unknown: 'ui:runtime.checkUnknown',
} as const;

export const catalogCheckLabels = {
  unconfigured: 'ui:sync.checkUnconfigured',
  'no-catalog': 'ui:sync.checkNoCatalog',
  current: 'ui:sync.checkCurrent',
  applied: 'ui:sync.checkApplied',
  conflict: 'ui:sync.checkConflict',
  waiting: 'ui:sync.checkDeferred',
  blocked: 'ui:sync.checkBlocked',
  failed: 'ui:sync.checkFailed',
} as const;

export function catalogCheckLabel(state: string) {
  return Object.hasOwn(catalogCheckLabels, state) ? catalogCheckLabels[state as keyof typeof catalogCheckLabels] : undefined;
}

const baseMessages = initialCatalogs.find(outcome =>
  outcome.status === 'present' && outcome.key.locale === initialLocale && outcome.key.namespace === 'ui'
);
const labelMessages = baseMessages?.status === 'present' ? baseMessages.catalog.messages : undefined;

function plainText(t: Snapshot['t'], key: PlainKey): string {
  return t(...([key] as PlainCall));
}

export function label(t: Snapshot['t'], value: string): string {
  const key = `label.${value}`;
  if (labelMessages && Object.hasOwn(labelMessages, key)) {
    return plainText(t, `ui:${key}` as Extract<PlainKey, `ui:label.${string}`>);
  }
  return value;
}

export function matchingLabels(t: Snapshot['t'], search: string) {
  if (!search) return [];
  return Object.keys(labelMessages ?? {}).filter(key => key.startsWith('label.'))
    .map(key => key.slice('label.'.length))
    .filter(value => label(t, value).toLocaleLowerCase().includes(search));
}

export type Feedback = '' | ((snapshot: Snapshot) => string);

export function feedback(key: PlainKey, cause?: unknown): Feedback {
  const detail = cause instanceof Error ? cause.message : typeof cause === 'string' ? cause : '';
  return ({ t, locale }) => {
    if (locale === 'en' && detail) return detail;
    const summary = plainText(t, key);
    return detail ? t('ui:status.withDetail', { summary, detail }) : summary;
  };
}

export function renderFeedback(snapshot: Snapshot, value: Feedback): string {
  return value ? value(snapshot) : '';
}

export const setupLabels = {
  running: 'ui:label.running', complete: 'ui:batch.done', review: 'ui:rehearsal.action.review',
  failed: 'ui:batch.failed', waiting: 'ui:batch.waiting'
} as const;
