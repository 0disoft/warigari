import { mount, unmount } from 'svelte';
import App from './App.svelte';
import { translationStore } from './i18n';
import '@fontsource-variable/geist';
import '@fontsource-variable/noto-sans-kr';
import './style.css';

const app = mount(App, { target: document.getElementById('app')! });

if (import.meta.hot) {
  import.meta.hot.dispose(() => {
    void unmount(app).finally(() => translationStore.dispose());
  });
}
