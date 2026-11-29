<script lang="ts">
  export interface RepositoryMetadata {
    tags?: string[];
    description?: string;
  }

  let { tags, description }: RepositoryMetadata = $props();
</script>

{#if description}
  <span class="project-description">{description}</span>
{/if}
{#if tags?.length}
  <span class="project-tags">
    {#each tags as tag (tag)}
      <span class="project-tag">{tag}</span>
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
</style>
