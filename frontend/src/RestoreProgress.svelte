<script lang="ts">
  import type { RestoreProgress } from './api';
  import { i18n } from './i18n';

  let { progress, disabled, onreview }: { progress: RestoreProgress; disabled: boolean; onreview: () => void } = $props();
  const groups = $derived([...progress.groups].reverse());
</script>

<details class="preview" open>
  <summary>{$i18n.t('ui:restoreProgress.title')}</summary>
  <button type="button" {disabled} onclick={onreview}>{$i18n.t('ui:restoreProgress.review')}</button>
  <ul class="preview-list">
    {#each groups as group (group.planId)}
      <li>
        <strong>{$i18n.t(`ui:restoreProgress.group.${group.state}`)}</strong>
        {#if group.operationId}
          <a href={'#/history?operation=' + encodeURIComponent(group.operationId)}>{$i18n.t('ui:git.viewOperation')}</a>
        {/if}
        <ul>
          {#each group.items as item (item.repositoryId)}
            <li><code>{item.path || item.repositoryId}</code> · {$i18n.t(`ui:restoreProgress.item.${item.state}`)}</li>
          {/each}
        </ul>
      </li>
    {/each}
  </ul>
</details>
