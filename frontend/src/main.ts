import { mount, unmount } from 'svelte';
import App from './App.svelte';
import { translationStore } from './i18n';
import '@fontsource-variable/geist';
import '@fontsource-variable/noto-sans-kr';
import '@fontsource-variable/noto-sans-devanagari';
import '@fontsource-variable/noto-sans-sc';
import './style.css';

const app = mount(App, { target: document.getElementById('app')! });

if (import.meta.hot) {
  import.meta.hot.dispose(() => {
    void unmount(app).finally(() => translationStore.dispose());
  });
}
