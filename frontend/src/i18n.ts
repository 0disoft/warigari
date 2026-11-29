import { createStore } from '@0disoft/saylo-core';
import { createSvelteStore } from '@0disoft/saylo-svelte';
import { baseLocale, initialCatalogs, timeZone } from 'virtual:saylo';
import type { AppSchema } from './saylo-schema';

export const languages = [
  { locale: 'en', label: 'English' },
  { locale: 'ko', label: '한국어' }
] as const;

const localePreference = 'warigari_ui_locale';

function initialLanguage() {
  const prefix = `${localePreference}=`;
  const saved = document.cookie.split(';').map(cookie => cookie.trim()).find(cookie => cookie.startsWith(prefix));
  const preferred = saved?.slice(prefix.length);
  if (preferred === 'en' || preferred === 'ko') return preferred;
  return navigator.language.toLowerCase().split('-')[0] === 'ko' ? 'ko' : 'en';
}

export const translationStore = createStore<AppSchema>({
  baseLocale,
  catalogs: initialCatalogs,
  locale: initialLanguage(),
  timeZone
});

export const i18n = createSvelteStore(translationStore);

export function selectLanguage(locale: string) {
  if (locale !== 'en' && locale !== 'ko') return;
  translationStore.setLocale(locale);
  // A locale-only cookie keeps the preference when the local server chooses a different port.
  document.cookie = `${localePreference}=${locale}; Path=/; SameSite=Strict; Max-Age=31536000`;
}
