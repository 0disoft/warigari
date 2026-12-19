import { command, type PendingPlacement, type PlacementPage, type SyncPlacements } from './api';
import { feedback, type Feedback } from './ui-text';

export function batchPlacementType(item: PendingPlacement) {
  return item.batchable && item.state === 'pending' ? item.action : null;
}

export class CatalogPlacements {
  input = $state('');
  query = $state('');
  filter = $state<PendingPlacement['action'] | ''>('');
  workspace = $state('');
  page = $state(1);
  recorded = $state(false);
  data = $state<{ page: PlacementPage; workspace: string } | null>(null);
  loading = $state(false);
  error = $state<Feedback>('');
  revision = $state(0);
  readonly limit = 128;
  items = $state<PendingPlacement[]>([]);
  ids = $derived(this.items.map(item => item.entityId));
  batchWorkspace = $derived(this.items[0]?.workspaceId);
  categories = $derived(this.items.filter(item => batchPlacementType(item) === 'category.place'));
  clones = $derived(this.items.filter(item => batchPlacementType(item) === 'repo.clone'));

  pageCount = $derived(this.data?.page.pageCount ?? 1);
  start = $derived(this.data ? (this.data.page.page - 1) * this.data.page.pageSize : 0);
  rows = $derived(this.data?.page.rows ?? []);
  total = $derived(this.data?.page.total ?? 0);
  selectable = $derived.by(() => {
    const targetWs = this.batchWorkspace ?? this.rows.find(item => batchPlacementType(item))?.workspaceId;
    if (!targetWs) return [];
    return this.rows.filter(item => item.workspaceId === targetWs && batchPlacementType(item));
  });

  private readonly invalidateReview: () => void;

  constructor(active: () => boolean, invalidateReview: () => void) {
    this.invalidateReview = invalidateReview;
    $effect(() => {
      const args = {
        search: this.query, page: this.page, recorded: this.recorded,
        ...(this.workspace ? { filterWorkspaceId: this.workspace } : {}),
        ...(this.filter ? { kind: this.filter } : {})
      };
      const workspace = this.workspace;
      if (!active() || !this.revision) return;
      const controller = new AbortController();
      this.loading = true;
      this.error = '';
      const timer = setTimeout(async () => {
        try {
          const result = await command<SyncPlacements>('sync.placements', args, undefined, 'execute', controller.signal);
          if (controller.signal.aborted || !result.page) return;
          this.data = { page: result.page, workspace };
        } catch (cause) {
          if (!controller.signal.aborted) {
            this.data = null;
            this.error = feedback('ui:sync.statusError', cause);
          }
        } finally {
          if (!controller.signal.aborted) this.loading = false;
        }
      }, 120);
      return () => { clearTimeout(timer); controller.abort(); };
    });
  }

  refresh(next: SyncPlacements, requested: Set<string>) {
    if (this.workspace && !next.summary.workspaces.some(ws => ws.id === this.workspace && (ws.pending || ws.recorded))) {
      this.workspace = '';
      this.page = 1;
    }
    if (this.recorded && !next.summary.recorded) {
      this.recorded = false;
      this.page = 1;
    }
    if (requested.size) {
      const current = new Map(next.requested.filter(batchPlacementType)
        .map(item => [item.entityId, item]));
      this.items = this.items.flatMap(item => {
        if (!requested.has(item.entityId)) return [item];
        const pending = current.get(item.entityId);
        return pending ? [pending] : [];
      });
    }
    this.revision++;
  }

  clear() {
    this.items = [];
    this.invalidateReview();
  }

  selectVisible = () => {
    if (!this.selectable.length) return;
    const next = [...this.items];
    for (const item of this.selectable) {
      if (next.length >= this.limit) break;
      if (!next.some(value => value.entityId === item.entityId)) next.push(item);
    }
    this.items = next;
    this.invalidateReview();
  };

  select = (item: PendingPlacement, checked: boolean) => {
    if (checked) this.items = [...this.items, item];
    else this.items = this.items.filter(value => value.entityId !== item.entityId);
    this.invalidateReview();
  };

  search = (event: SubmitEvent) => {
    event.preventDefault();
    this.query = this.input.trim().replaceAll('\\', '/').toLocaleLowerCase();
    this.page = 1;
  };

  clearFilters = () => {
    this.input = '';
    this.query = '';
    this.filter = '';
    this.page = 1;
  };
}
