export class DedupTracker {
  #ttlMs: number;
  #now: () => number;
  #seenAt = new Map<number, number>();

  constructor(ttlMs: number, now: () => number = Date.now) {
    this.#ttlMs = ttlMs;
    this.#now = now;
  }

  seen(jobId: number): boolean {
    const nowMs = this.#now();
    for (const [id, expiresAt] of this.#seenAt) {
      if (expiresAt <= nowMs) this.#seenAt.delete(id);
    }
    const expiresAt = this.#seenAt.get(jobId);
    if (expiresAt !== undefined && expiresAt > nowMs) return true;
    this.#seenAt.set(jobId, nowMs + this.#ttlMs);
    return false;
  }
}
