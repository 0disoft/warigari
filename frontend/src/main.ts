import { mount, unmount } from 'svelte';
import App from './App.svelte';
import { loadInitialLanguage, translationStore } from './i18n';
import '@fontsource-variable/geist';
import '@fontsource-variable/noto-sans-kr';
import '@fontsource-variable/noto-sans-devanagari';
import '@fontsource-variable/noto-sans-sc';
import './style.css';
import './workbench.css';

let app: ReturnType<typeof mount> | undefined;
let disposed = false;

void loadInitialLanguage().then(() => {
  if (!disposed) app = mount(App, { target: document.getElementById('app')! });
});

if (import.meta.hot) {
  import.meta.hot.dispose(() => {
    disposed = true;
    if (app) void unmount(app).finally(() => translationStore.dispose());
    else translationStore.dispose();
  });
}
