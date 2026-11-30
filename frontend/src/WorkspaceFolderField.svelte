<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import { requestWorkspaceFolder, type WorkspaceFolder } from './api';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  let { id, label, placeholder, workspaceId, value = $bindable(), element = $bindable(), disabled, onedit }: {
    id: string;
    label: string;
    placeholder: string;
    workspaceId?: string;
    value: string | undefined;
    element?: HTMLInputElement;
    disabled: boolean;
    onedit: () => void;
  } = $props();

  let creating = $state(false);
  let parent = $state('');
  let name = $state('');
  let choosing = $state(false);
  let saving = $state(false);
  let inspected = $state<WorkspaceFolder | null>(null);
  let error = $state<Feedback>('');
  let chooser: AbortController | undefined;
  let inspection: AbortController | undefined;

  function invalidate() {
    inspection?.abort();
    inspected = null;
    error = '';
    onedit();
  }

  async function inspect(path: string) {
    inspection?.abort();
    const controller = new AbortController();
    inspection = controller;
    error = '';
    try {
      const info = await requestWorkspaceFolder<WorkspaceFolder>({ action: 'inspect', path, workspaceId }, controller.signal);
      if (path === value && !controller.signal.aborted) inspected = info;
    } catch (cause) {
      if (path === value && !controller.signal.aborted) error = feedback('ui:workspaces.folderInspectError', cause);
    }
  }

  async function choose(asParent = false) {
    if (choosing || disabled || saving) return;
    const controller = new AbortController();
    chooser = controller;
    choosing = true;
    error = '';
    try {
      const initial = (asParent ? parent : value)?.trim();
      const { path } = await requestWorkspaceFolder<{ path: string }>(
        { action: 'choose', ...(initial ? { path: initial } : {}) },
        controller.signal
      );
      if (!path) return;
      if (asParent) {
        parent = path;
      } else {
        invalidate();
        value = path;
        await inspect(path);
      }
    } catch (cause) {
      if (!controller.signal.aborted) error = feedback('ui:workspaces.folderChooseError', cause);
    } finally {
      choosing = false;
      if (!controller.signal.aborted) {
        await tick();
        if (asParent && parent) document.getElementById(id + '-name')?.focus();
        else if (!asParent) element?.focus();
      }
    }
  }

  async function create() {
    if (!parent.trim() || !name.trim() || choosing || disabled || saving) return;
    saving = true;
    error = '';
    try {
      const info = await requestWorkspaceFolder<WorkspaceFolder>({ action: 'create', path: parent, name: name.trim(), workspaceId });
      invalidate();
      value = info.path;
      inspected = info;
      creating = false;
      parent = '';
      name = '';
    } catch (cause) {
      error = feedback('ui:workspaces.folderCreateError', cause);
    } finally {
      saving = false;
      if (!creating) {
        await tick();
        element?.focus();
      }
    }
  }

  async function startCreation() {
    creating = true;
    parent = value?.trim() ?? '';
    name = '';
    error = '';
    await tick();
    document.getElementById(id + (parent ? '-name' : '-parent'))?.focus();
  }

  onDestroy(() => { chooser?.abort(); inspection?.abort(); });
</script>

<div class="workspace-folder-field">
  <label class="form-field" for={id}>
    <span>{label}</span>
    <input {id} bind:this={element} bind:value oninput={invalidate}
      onblur={() => { if (value && !inspected && !choosing && !creating && !saving) void inspect(value); }}
      {placeholder} disabled={disabled || choosing || saving} autocomplete="off" spellcheck="false" required />
  </label>
  <div class="workspace-actions">
    <button type="button" onclick={() => choose()} disabled={disabled || choosing || saving || creating}>
      {$i18n.t(choosing ? 'ui:workspaces.folderChoosing' : 'ui:workspaces.chooseFolder')}
    </button>
    <button type="button" onclick={startCreation} disabled={disabled || choosing || saving || creating}>
      {$i18n.t('ui:workspaces.newFolder')}
    </button>
  </div>
  {#if creating}
    <fieldset class="folder-creation" disabled={disabled || saving || choosing}>
      <legend>{$i18n.t('ui:workspaces.newFolder')}</legend>
      <label class="form-field" for={id + '-parent'}>
        <span>{$i18n.t('ui:workspaces.folderParent')}</span>
        <input id={id + '-parent'} bind:value={parent} autocomplete="off" spellcheck="false" />
      </label>
      <button type="button" onclick={() => choose(true)}>{$i18n.t('ui:workspaces.chooseFolderParent')}</button>
      <label class="form-field" for={id + '-name'}>
        <span>{$i18n.t('ui:workspaces.folderName')}</span>
        <input id={id + '-name'} bind:value={name} maxlength="255" />
      </label>
      <div class="workspace-actions">
        <button type="button" onclick={create} disabled={!parent.trim() || !name.trim()}>{$i18n.t('ui:workspaces.createFolder')}</button>
        <button type="button" onclick={() => { creating = false; error = ''; element?.focus(); }}>
          {$i18n.t('ui:workspaces.cancel')}
        </button>
      </div>
    </fieldset>
  {/if}
  {#if inspected}
    <p class="directory-note" role="status">
      {$i18n.t(inspected.hasContents ? 'ui:workspaces.folderHasContents' : 'ui:workspaces.folderEmpty')}
      {$i18n.t(inspected.writeAccess === 'writable' ? 'ui:workspaces.folderWritable'
        : inspected.writeAccess === 'not-writable' ? 'ui:workspaces.folderReadOnly' : 'ui:workspaces.folderWriteUnknown')}
    </p>
  {/if}
  {#if error}<p class="error" role="alert">{renderFeedback($i18n, error)}</p>{/if}
</div>

<style>
  .workspace-folder-field { display: grid; gap: 0.65rem; }
  .folder-creation { min-width: 0; display: grid; justify-items: start; gap: 0.65rem; border: 1px solid var(--line); padding: 0.75rem; }
  .folder-creation .form-field { width: 100%; }
  p { margin: 0; }
</style>
