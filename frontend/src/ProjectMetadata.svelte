<script lang="ts">
  export interface RepositoryMetadata {
    tags?: string[];
    description?: string;
  }

  let { tags, description, activeTag = '', onselecttag }: RepositoryMetadata & {
    activeTag?: string;
    onselecttag?: (tag: string) => void;
  } = $props();
</script>

{#if description}
  <span class="project-description">{description}</span>
{/if}
{#if tags?.length}
  <span class="project-tags">
    {#each tags as tag (tag)}
      {#if onselecttag}
        <button type="button" class="project-tag project-tag-button" class:active={activeTag === tag}
          aria-pressed={activeTag === tag} onclick={() => onselecttag(activeTag === tag ? '' : tag)}>{tag}</button>
      {:else}
        <span class="project-tag">{tag}</span>
      {/if}
    {/each}
  </span>
{/if}

<style>
  .project-description {
    display: block;
    margin-block-start: 0.25rem;
    color: var(--text-muted);
    font-size: var(--text-secondary);
    font-weight: 400;
    overflow-wrap: anywhere;
  }
  .project-tags { display: flex; flex-wrap: wrap; gap: 0.25rem; margin-block-start: 0.375rem; }
  .project-tag {
    min-inline-size: 0;
    padding: 0.0625rem 0.4375rem;
    border: 1px solid var(--line);
    border-radius: 0.375rem;
    color: var(--text-muted);
    font-size: var(--text-small);
    font-weight: 500;
    overflow-wrap: anywhere;
  }
  .project-tag-button {
    min-height: 0;
    background: transparent;
    cursor: pointer;
    line-height: 1.4;
  }
  .project-tag-button:hover {
    border-color: var(--control-line);
    color: var(--text);
  }
  .project-tag-button.active {
    background: var(--accent-soft);
    border-color: var(--accent-edge);
    color: var(--accent-ink);
  }
</style>
