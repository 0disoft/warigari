import { createStore } from '@0disoft/saylo-core';
import { createSvelteStore } from '@0disoft/saylo-svelte';
import { baseLocale, initialCatalogs, timeZone } from 'virtual:saylo';
import type { AppSchema } from './saylo-schema';

export const languages = [
  { locale: 'en', label: 'English' },
  { locale: 'ko', label: '한국어' },
  { locale: 'es', label: 'Español' },
  { locale: 'hi', label: 'हिन्दी' },
  { locale: 'zh-Hans', label: '简体中文' },
  { locale: 'fr', label: 'Français' }
] as const;

const localePreference = 'warigari_ui_locale';

function initialLanguage() {
  const prefix = `${localePreference}=`;
  const saved = document.cookie.split(';').map(cookie => cookie.trim()).find(cookie => cookie.startsWith(prefix));
  const preferred = saved?.slice(prefix.length);
  const savedLanguage = languages.find(({ locale }) => locale === preferred);
  if (savedLanguage) return savedLanguage.locale;

  for (const preference of navigator.languages) {
    const primary = preference.toLowerCase().split('-')[0];
    const language = languages.find(({ locale }) => locale.split('-')[0] === primary);
    if (language) return language.locale;
  }
  return baseLocale;
}

export const translationStore = createStore<AppSchema>({
  baseLocale,
  catalogs: initialCatalogs,
  locale: initialLanguage(),
  timeZone
});

export const i18n = createSvelteStore(translationStore);

export function selectLanguage(locale: string) {
  if (!languages.some(language => language.locale === locale)) return;
  translationStore.setLocale(locale);
  // A locale-only cookie keeps the preference when the local server chooses a different port.
  document.cookie = `${localePreference}=${locale}; Path=/; SameSite=Strict; Max-Age=31536000`;
}
