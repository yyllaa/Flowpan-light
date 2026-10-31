(function () {
  const prefix = "flowpan.audiobook.progress.v1:";

  // One durable latest value per account/book; acknowledgements only remove the
  // value they sent. The server orders replays using the original updated_at.
  function create({ account, send, storage = () => window.localStorage, online = () => navigator.onLine !== false }) {
    let owner = "", pending = new Map(), running = false, disposed = false;
    let timer = null, retryTimer = false, failures = 0, lastStamp = 0;
    const accountPrefix = (name) => prefix + encodeURIComponent(name) + ":";
    const key = (name, book) => accountPrefix(name) + encodeURIComponent(book);
    const withStorage = (action) => { try { return action(storage()); } catch (_) { /* storage may be unavailable */ } };
    const stopTimer = () => { if (timer !== null) window.clearTimeout(timer); timer = null; retryTimer = false; };
    const valid = (value) => value && typeof value.book_id === "string" && value.book_id &&
      Number.isFinite(value.position_ms) && value.position_ms >= 0 && Number.isFinite(Date.parse(value.updated_at));

    function syncAccount() {
      const current = String(account() || "");
      if (current === owner) return;
      stopTimer();
      owner = current;
      pending = new Map();
      failures = 0;
      lastStamp = 0;
      if (!owner) return;
      withStorage((store) => {
        const start = accountPrefix(owner);
        for (let i = 0; i < store.length; i += 1) {
          const name = store.key(i);
          if (!name || !name.startsWith(start)) continue;
          try {
            const payload = JSON.parse(store.getItem(name));
            if (!valid(payload) || name !== key(owner, payload.book_id)) continue;
            pending.set(payload.book_id, payload);
            lastStamp = Math.max(lastStamp, Date.parse(payload.updated_at));
          } catch (_) { /* ignore malformed entries without blocking other books */ }
        }
      });
    }

    function schedule(delay, retry) {
      retryTimer = retry;
      timer = window.setTimeout(() => { timer = null; retryTimer = false; void drain(); }, delay);
    }

    function acknowledge(name, payload) {
      if (pending.get(payload.book_id) !== payload) return;
      pending.delete(payload.book_id);
      withStorage((store) => {
        const nameKey = key(name, payload.book_id);
        // Another tab may have persisted a newer update while this request ran.
        if (store.getItem(nameKey) === JSON.stringify(payload)) store.removeItem(nameKey);
      });
    }

    async function drain() {
      syncAccount();
      if (disposed || running || timer !== null || !owner || !online()) return;
      running = true;
      try {
        while (!disposed && owner && online() && pending.size) {
          const name = owner;
          const payload = pending.values().next().value;
          try {
            await send(payload);
            syncAccount();
            if (owner === name) { acknowledge(name, payload); failures = 0; }
          } catch (error) {
            syncAccount();
            if (owner !== name) continue;
            // Invalid/deleted books should not hold up the rest of the queue.
            if ([400, 404, 422].includes(Number(error && error.status))) {
              acknowledge(name, payload);
              continue;
            }
            // Authentication resumes only after a successful login. Network and
            // server failures keep their durable entry and use bounded backoff.
            if (!disposed && owner && online() && Number(error && error.status) !== 401) {
              failures += 1;
              schedule(Math.min(30000, 2000 * 2 ** Math.min(failures - 1, 4)), true);
            }
            break;
          }
          syncAccount();
        }
      } finally { running = false; }
    }

    return {
      enqueue(payload, delay = 0) {
        syncAccount();
        if (disposed || !owner || !payload || !payload.book_id) return;
        lastStamp = Math.max(Date.now(), lastStamp + 1);
        const latest = { ...payload, updated_at: new Date(lastStamp).toISOString() };
        pending.set(latest.book_id, latest);
        withStorage((store) => store.setItem(key(owner, latest.book_id), JSON.stringify(latest)));
        if (timer !== null && (retryTimer || delay > 0)) return;
        stopTimer();
        if (delay > 0 && !running) schedule(delay, false);
        else void drain();
      },
      resume() { syncAccount(); if (disposed) return; stopTimer(); void drain(); },
      dispose() { disposed = true; stopTimer(); },
    };
  }

  window.FlowpanAudiobookProgress = { create };
})();
