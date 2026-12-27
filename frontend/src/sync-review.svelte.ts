import { tick, untrack } from 'svelte';

type ScopedReview = { slot: string; preview: { plan?: { id: string } } };
type Ticket = { slot: string; scope: string };

// A ticket belongs to one preview request, even if the same inputs are reselected.
// The Go executor independently verifies the plan against the live filesystem.
export class SyncReview<T extends ScopedReview> {
  current = $state.raw<T | null>(null);
  panel = $state<HTMLElement>();
  decisions = $state<Record<string, string>>({});
  private ticket = $state.raw<Ticket | null>(null);
  private planId?: string;
  private origin: HTMLElement | null = null;
  private readonly scope: (slot: string) => string;

  constructor(scope: (slot: string) => string, invalidated: () => void) {
    this.scope = scope;
    $effect(() => {
      const ticket = this.ticket;
      if (ticket && !this.pending(ticket)) untrack(() => {
        this.clear(ticket.slot);
        this.origin = null;
        invalidated();
      });
    });
  }

  begin(slot: string) {
    const element = document.activeElement;
    if (element instanceof HTMLElement && !element.closest('.sync-preview')) this.origin = element;
    this.current = null;
    this.decisions = {};
    this.ticket = { slot, scope: this.scope(slot) };
    return this.ticket;
  }

  pending(ticket: Ticket) {
    return ticket === this.ticket && ticket.scope === this.scope(ticket.slot);
  }

  accepts(review: T) {
    return this.ticket !== null && this.pending(this.ticket) && this.current === review &&
      this.planId === review.preview.plan?.id;
  }

  present(ticket: Ticket, review: T) {
    if (!this.pending(ticket) || review.slot !== ticket.slot) return;
    this.current = review;
    this.planId = review.preview.plan?.id;
    this.decisions = {};
    void tick().then(() => {
      if (this.accepts(review)) this.panel?.focus();
    });
  }

  replace(previous: T, next: T) {
    if (this.ticket && this.accepts(previous)) this.present(this.ticket, next);
  }

  clear(slot: string) {
    if (this.ticket?.slot !== slot) return false;
    this.current = null;
    this.ticket = null;
    this.planId = undefined;
    this.decisions = {};
    return true;
  }

  forgetOrigin() { this.origin = null; }

  async restoreFocus(slot: string, restoring: boolean) {
    const origin = this.origin;
    this.forgetOrigin();
    await tick();
    if (this.ticket) return;
    if (origin?.isConnected && origin.getClientRects().length && !origin.matches(':disabled')) origin.focus();
    else document.getElementById(restoring ? 'restore-step-title'
      : slot === 'connection' || slot.startsWith('sync.') ? 'sync-title' : 'sync-local-title')?.focus();
  }
}
