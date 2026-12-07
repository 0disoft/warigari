<script lang="ts">
  import { command, type SavedRestoreCheckout } from './api';
  import { i18n } from './i18n';
  import { feedback, renderFeedback, type Feedback } from './ui-text';

  interface Entry {
    repositoryId?: string;
    path: string;
    remote: string;
    revision: string;
  }
  interface Manifest {
    format: string;
    schemaVersion: number;
    entries: Entry[];
  }
  interface Row extends Entry {
    action: 'reuse' | 'bind' | 'clone' | 'revision-conflict' | 'identity-conflict' | 'missing-entry' | 'placement-review' | 'unverified-revision';
    actualPath?: string;
    currentHead?: string;
    canClone?: boolean;
    checkouts?: SavedRestoreCheckout[];
  }

  let { workspaceId, selected, disabled, onplan, onclear }: {
    workspaceId: string;
    selected: string[];
    disabled: boolean;
    onplan: (command: string, args: Record<string, unknown>) => void;
    onclear: () => void;
  } = $props();
  let file = $state<File>();
  let rows = $state<Row[] | null>(null);
  let alternateNames = $state<Record<string, string>>({});
  let waiting = $state(false);
  let error = $state<Feedback>('');
  const labels = {
    reuse: 'ui:pin.reuse', bind: 'ui:pin.bind', clone: 'ui:pin.clone',
    'revision-conflict': 'ui:pin.conflict', 'identity-conflict': 'ui:pin.identity',
    'missing-entry': 'ui:pin.missing', 'placement-review': 'ui:pin.pathConflict',
    'unverified-revision': 'ui:pin.unverified'
  } as const;

  async function perform(work: () => Promise<void>) {
    waiting = true;
    error = '';
    try {
      await work();
    } catch (cause) {
      error = feedback('ui:pin.error', cause);
    } finally {
      waiting = false;
    }
  }

  function capture() {
    return perform(async () => {
      const manifest = await command<Manifest>('workspace.restore-manifest', { repositoryIds: selected }, workspaceId);
      const url = URL.createObjectURL(new Blob([JSON.stringify(manifest, null, 2) + '\n'], { type: 'application/json' }));
      const link = document.createElement('a');
      link.href = url;
      link.download = 'warigari-restore.json';
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    });
  }

  function inspect(source: File) {
    onclear();
    rows = null;
    alternateNames = {};
    return perform(async () => {
      if (source.size > 512 * 1024) {
        error = feedback('ui:transfer.tooLarge');
        return;
      }
      const manifest: unknown = JSON.parse(await source.text());
      const review = await command<{ entries: Row[] }>('workspace.restore-pinned', { manifest }, workspaceId);
      rows = review.entries;
    });
  }

  function clone(row: Row, name?: string) {
    onplan('repo.clone', {
      repositoryIds: [row.repositoryId],
      ...(row.revision ? { checkoutRevision: row.revision, expectedRemote: row.remote } : {}),
      ...(name ? { alternateName: name } : {})
    });
  }
</script>

<details class="restore-pins">
  <summary>{$i18n.t('ui:pin.title')}</summary>
  <p>{$i18n.t('ui:pin.hint')}</p>
  <button disabled={disabled || waiting || selected.length === 0 || selected.length > 128} onclick={capture}>
    {$i18n.t('ui:pin.capture')}
  </button>
  <label class="form-field">
    <span>{$i18n.t('ui:pin.file')}</span>
    <input type="file" accept=".json,application/json" disabled={disabled || waiting}
      onchange={event => { file = event.currentTarget.files?.[0]; rows = null; onclear(); }} />
  </label>
  <button disabled={disabled || waiting || !file} onclick={() => file && inspect(file)}>{$i18n.t('ui:pin.preview')}</button>
  {#if error}<p role="alert" class="error">{renderFeedback($i18n, error)}</p>{/if}
  {#if rows}
    <ul class="pin-rows">
      {#each rows as row (row.path)}
        {@const alternate = row.repositoryId && (row.action === 'revision-conflict' || row.action === 'placement-review' || row.action === 'unverified-revision')}
        <li>
          <strong>{row.path}</strong>
          <code class="root-path">{row.revision}</code>
          <p>{$i18n.t(labels[row.action])}</p>
          {#if row.actualPath}<code class="root-path">{row.actualPath} {row.currentHead}</code>{/if}
          {#if row.action === 'bind'}
            {#each row.checkouts ?? [] as checkout (checkout.relativePath)}
              <button disabled={disabled || waiting} onclick={() => onplan('repo.bind', {
                repositoryId: row.repositoryId, relativePath: checkout.relativePath,
                expectedDirectoryIdentity: checkout.directoryIdentity, expectedCommit: row.revision, expectedRemote: row.remote
              })}>{$i18n.t('ui:pin.previewBind', { path: checkout.relativePath })}</button>
            {/each}
          {/if}
          {#if row.action === 'clone' || row.canClone}
            <button disabled={disabled || waiting} onclick={() => clone(row)}>{$i18n.t('ui:pin.previewClone')}</button>
          {/if}
          {#if alternate && row.revision}
            <label class="form-field">
              <span>{$i18n.t('ui:pin.alternateName')}</span>
              <input bind:value={alternateNames[row.path]} disabled={disabled || waiting} />
            </label>
            <button disabled={disabled || waiting || !alternateNames[row.path]?.trim()} onclick={() => clone(row, alternateNames[row.path].trim())}>
              {$i18n.t('ui:pin.previewAlternate')}
            </button>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
</details>

<style>
  .restore-pins { margin-block: .8rem; }
  .form-field { margin-block: .7rem; }
  .pin-rows { padding-inline-start: 1.25rem; }
  .pin-rows li { padding-block: .7rem; border-bottom: 1px solid var(--line); }
  .root-path { display: block; margin-block: .25rem; overflow-wrap: anywhere; }
</style>
