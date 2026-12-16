<script lang="ts">
  import { untrack } from 'svelte';
  import { i18n } from './i18n';
  let { limit = $bindable(2), disabled = false }: { limit?: number; disabled?: boolean } = $props();
  const initial = untrack(() => limit);
  const preset = [1, 2, 4].includes(initial);
  let mode = $state(preset ? initial : 0);
  let custom = $state(preset ? 3 : initial);
</script>
<label>{$i18n.t('ui:batch.network')}
  <select bind:value={mode} {disabled} onchange={event => limit = Number(event.currentTarget.value) || custom}>
    <option value={1}>{$i18n.t('ui:batch.economy')} · 1</option>
    <option value={2}>{$i18n.t('ui:batch.standard')} · 2</option>
    <option value={4}>{$i18n.t('ui:batch.fast')} · 4</option>
    <option value={0}>{$i18n.t('ui:batch.custom')}</option>
  </select>
</label>
{#if mode === 0}
  <label>{$i18n.t('ui:batch.custom')}
    <select bind:value={custom} {disabled} onchange={event => limit = Number(event.currentTarget.value)}>
      {#each [1,2,3,4,5,6,7,8] as n}<option value={n}>{n}</option>{/each}
    </select>
  </label>
{/if}
