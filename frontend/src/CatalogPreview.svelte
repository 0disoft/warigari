<script lang="ts">
  import { i18n } from './i18n';
  import Folder from '@lucide/svelte/icons/folder';
  import ProjectMetadata, { type RepositoryMetadata } from './ProjectMetadata.svelte';
  import type { Workspace } from './api';
  interface CatalogCategory { id: string; parentId: string | null; name: string }
  interface CatalogRepository extends RepositoryMetadata {
    id: string;
    categoryId: string | null;
    directoryName: string;
    github: { host: string; owner: string; name: string } | null;
  }
  interface CatalogWorkspace extends Pick<Workspace, 'id' | 'name'> {
    categories: CatalogCategory[];
    repositories: CatalogRepository[];
  }
  interface CatalogGroup {
    id: string | null;
    path: string;
    repositories: CatalogRepository[];
  }
  let { workspaces, uploading }: { workspaces: CatalogWorkspace[]; uploading: boolean } = $props();
  function catalogGroups(workspace: CatalogWorkspace) {
    const groups = new Map<string | null, CatalogGroup>();
    const children = new Map<string | null, CatalogCategory[]>();
    const root: CatalogGroup = { id: null, path: '', repositories: [] };
    groups.set(null, root);
    for (const category of workspace.categories) {
      const siblings = children.get(category.parentId) ?? [];
      siblings.push(category);
      children.set(category.parentId, siblings);
    }
    // The core has validated the tree. Visit parents before forming child paths.
    const pending = [root];
    while (pending.length) {
      const parent = pending.pop()!;
      for (const category of children.get(parent.id) ?? []) {
        const path = parent.path ? `${parent.path}/${category.name}` : category.name;
        const group = { id: category.id, path, repositories: [] };
        groups.set(category.id, group);
        pending.push(group);
      }
    }
    for (const repository of workspace.repositories) {
      const group = groups.get(repository.categoryId)!;
      group.repositories.push(repository);
    }
    const visible = [...groups.values()].filter(group => group.path || group.repositories.length);
    for (const group of visible) {
      group.repositories.sort((a, b) => a.directoryName.localeCompare(b.directoryName));
    }
    return visible.sort((a, b) => a.path.localeCompare(b.path));
  }

</script>
  {#each workspaces as workspace (workspace.id)}
    <div class="catalog-workspace">
      <h6>{$i18n.t('ui:sync.workspaceCounts', {
        name: workspace.name,
        categories_length: workspace.categories.length,
        repositories_length: workspace.repositories.length
      })}</h6>
      {#if !workspace.repositories.length}
        {@const categoriesOnly = workspace.categories.length > 0}
        <p class="catalog-note">{$i18n.t(uploading
          ? (categoriesOnly ? 'ui:sync.uploadCategoriesOnly' : 'ui:sync.uploadWorkspaceOnly')
          : (categoriesOnly ? 'ui:sync.downloadCategoriesOnly' : 'ui:sync.downloadWorkspaceOnly'))}</p>
      {/if}
      {#each catalogGroups(workspace) as group (group.id)}
        <div class="catalog-group">
          <div class="catalog-path">
            <Folder size={16} strokeWidth={1.8} aria-hidden="true" />
            <span>{group.path || $i18n.t('ui:sync.catalogWorkspaceRoot')}</span>
          </div>
          {#if group.repositories.length}
            <ul class="sync-list catalog-repositories" role="list">
              {#each group.repositories as repository (repository.id)}
                <li>
                  <strong>{repository.directoryName}</strong>
                  <span>{repository.github
                    ? `${repository.github.host}/${repository.github.owner}/${repository.github.name}`
                    : $i18n.t('ui:sync.catalogNoGitHubRemote')}</span>
                  {#if repository.description || repository.tags?.length}
                    <div class="catalog-repository-metadata">
                      <ProjectMetadata description={repository.description} tags={repository.tags} />
                    </div>
                  {/if}
                </li>
              {/each}
            </ul>
          {/if}
        </div>
      {/each}
    </div>
  {:else}
    <p>{$i18n.t(uploading ? 'ui:sync.uploadEmptyCatalog' : 'ui:sync.emptyCatalog')}</p>
  {/each}
<style>
  .sync-list { margin: 0; padding: 0; list-style: none; }
  .catalog-workspace { margin-block: 0.625rem; overflow-wrap: anywhere; }
  .catalog-workspace h6 { margin: 0 0 0.5rem; font-size: var(--text-body); font-weight: 650; }
  .catalog-note, .catalog-repositories span { color: var(--text-muted); }
  .catalog-group { padding-block: 0.625rem; border-block-start: 1px solid var(--line); }
  .catalog-path { display: flex; align-items: baseline; gap: 0.5rem; font-weight: 600; }
  .catalog-path :global(svg) { flex: none; align-self: start; margin-block-start: 0.2rem; }
  .catalog-repositories { padding-inline-start: 1.5rem; }
  .catalog-repositories li {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 0.125rem 0.75rem;
    padding-block-start: 0.375rem;
  }
  .catalog-repository-metadata { flex-basis: 100%; min-inline-size: 0; }
</style>
