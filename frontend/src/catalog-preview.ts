import type { RepositoryMetadata } from './ProjectMetadata.svelte';
import type { Workspace } from './api';

export interface CatalogCategory { id: string; parentId: string | null; name: string }
export interface CatalogRepository extends RepositoryMetadata {
  id: string;
  categoryId: string | null;
  directoryName: string;
  github: { host: string; owner: string; name: string } | null;
}
export interface CatalogWorkspace extends Pick<Workspace, 'id' | 'name'> {
  categories: CatalogCategory[];
  repositories: CatalogRepository[];
}
export interface CatalogGroup {
  id: string | null;
  path: string;
  repositories: CatalogRepository[];
}
