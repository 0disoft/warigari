<script module lang="ts">
  export type ProjectEnvironment = {
    state: 'inspected' | 'unavailable';
    sources: {
      path: string;
      container?: string;
      state: 'declared' | 'empty' | 'review' | 'present' | 'unavailable';
      tools: {
        name: string;
        directive?: string;
        versions: string[];
        command: 'found' | 'missing' | 'unverified';
        action?: 'install-tool' | 'use-compatible-version' | 'review-toolchain' | 'review-declaration';
        versionCheck?: { state: 'match' | 'mismatch' | 'missing' | 'review'; installed?: string };
      }[];
    }[];
  };
</script>

<script lang="ts">
  import { i18n } from './i18n';

  let { environment }: { environment: ProjectEnvironment } = $props();
</script>

{#if environment.state === 'unavailable'}
  <p>{$i18n.t('ui:readiness.projectTools.unavailable')}</p>
{:else if !environment.sources.length}
  <p>{$i18n.t('ui:readiness.projectTools.empty')}</p>
{:else}
  <ul>
    {#each environment.sources as source (source.path)}
      <li><code>{source.path}</code> · {$i18n.t(`ui:readiness.projectTools.source.${source.state}`)}
        {#if source.container} · <code>{source.container}</code>{/if}
        {#if source.tools.length}
          <ul>
            {#each source.tools as tool}
              <li>
                {#if tool.directive}<code>{tool.directive}</code> · {/if}
                <code>{[tool.name, ...tool.versions].join(' ')}</code> ·
                {#if tool.versionCheck}
                  {$i18n.t(`ui:readiness.projectTools.version.${tool.versionCheck.state}`)}
                  {#if tool.versionCheck.installed}<code>{tool.versionCheck.installed}</code>{/if}
                {:else}
                  {$i18n.t(`ui:readiness.projectTools.command.${tool.command}`)}
                {/if}
                {#if tool.action}<p>{$i18n.t(`ui:readiness.projectTools.action.${tool.action}`)}</p>{/if}
              </li>
            {/each}
          </ul>
        {/if}
      </li>
    {/each}
  </ul>
{/if}
