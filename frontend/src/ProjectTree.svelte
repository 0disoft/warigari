<script lang="ts">
  export interface Category { id: string; name: string; parentId: string | null; desiredPath: string; actualPath: string | null; identityVerified: boolean; unapplied: boolean }
  export interface Repository { id: string; directoryName: string; categoryId: string | null; desiredPath: string; actualPath: string | null; identityVerified: boolean; unapplied: boolean }
  let { categories, repositories, busy, onedit, onremove, onbind }: { categories: Category[]; repositories: Repository[]; busy: boolean; onedit: (kind: string, item: Category | Repository) => void; onremove: (kind: string, item: Category | Repository) => void; onbind: (item: Repository) => void } = $props();
  let query = $state('');
  let attention = $state(false);
  let collapsed = $state<string[]>([]);
  const matches = (item: Category | Repository) => item.desiredPath.toLocaleLowerCase().includes(query.toLocaleLowerCase()) && (!attention || item.unapplied);
  const visible = (category: Category) => matches(category) || [...categories, ...repositories].some(item => item.desiredPath.startsWith(category.desiredPath + '/') && matches(item));
  function toggle(id: string) { collapsed = collapsed.includes(id) ? collapsed.filter(value => value !== id) : [...collapsed, id]; }
</script>
<div class="tree-tools">
  <label for="project-search">Find in project tree</label><input id="project-search" type="search" bind:value={query} placeholder="Filter by project or category path" />
  <label class="risk-option"><input type="checkbox" bind:checked={attention} />Show only items needing placement or identity review</label>
  <p class="directory-note">{categories.length} categories · {repositories.length} repositories. Desired and actual paths come from the local service.</p>
</div>
{#snippet branch(parentId: string | null)}
  <ul class="project-tree" aria-label={parentId ? 'Category contents' : 'Project hierarchy'}>
    {#each categories.filter(item => item.parentId === parentId && visible(item)) as item (item.id)}
      <li data-entity={item.id}>
        <div class="scan-candidate project-entry">
          <button class="tree-toggle" onclick={() => toggle(item.id)} aria-label={`${collapsed.includes(item.id) ? 'Expand' : 'Collapse'} ${item.name}`} aria-expanded={!collapsed.includes(item.id)}>{collapsed.includes(item.id) ? '▸' : '▾'}</button>
          <strong class="root-path">{item.desiredPath}</strong>{#if item.unapplied}<span class="attention-badge">Needs review</span>{/if}
          <small class="placement-note">Category · Actual: {item.actualPath ?? 'Not bound'}{item.unapplied ? ' · Placement or identity needs attention' : ''}</small>
          <div class="workspace-actions"><button onclick={() => onedit('category', item)} disabled={busy}>Edit category</button><button onclick={() => onremove('category', item)} disabled={busy}>Remove category</button></div>
        </div>
        {#if !collapsed.includes(item.id) || query || attention}{@render branch(item.id)}{/if}
      </li>
    {/each}
    {#each repositories.filter(item => item.categoryId === parentId && matches(item)) as item (item.id)}
      <li data-entity={item.id}><div class="scan-candidate project-entry"><strong class="root-path">{item.desiredPath}</strong>{#if item.unapplied}<span class="attention-badge">Needs review</span>{/if}<small class="placement-note">Repository · Actual: {item.actualPath ?? 'Not bound'}{item.unapplied ? ' · Placement or identity needs attention' : ''}</small><div class="workspace-actions"><button onclick={() => onedit('repo', item)} disabled={busy}>Edit repository</button><button onclick={() => onbind(item)} disabled={busy}>Verify binding</button><button onclick={() => onremove('repo', item)} disabled={busy}>Remove repository</button></div></div></li>
    {/each}
  </ul>
{/snippet}
{@render branch(null)}
{#if ![...categories, ...repositories].some(matches)}<p class="directory-note">{categories.length || repositories.length ? 'No items match this filter.' : 'No projects registered yet. Scan existing folders above or add a category below.'}</p>{/if}
<p class="directory-note"><a href="#catalog-sync">Review pending placements and missing clones</a>. Receiving a catalog does not move folders.</p>
