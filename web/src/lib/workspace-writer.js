// A single in-flight write per browser. Waiting positions collapse into the
// newest complete snapshot, so an older request cannot finish after a newer one.
export function createWorkspaceWriter(send, onError = () => {}) {
  let pending = null
  let running = null
  let failed = false
  async function drain() {
    while (pending) {
      const value = pending
      pending = null
      try {
        await send(value)
      } catch (error) {
        pending ??= value
        failed = true
        onError(error)
        throw error
      }
    }
  }
  function start() {
    if (!running && pending && !failed) {
      running = drain().finally(() => { running = null })
      // The UI can keep editing even when persistence is temporarily unavailable.
      void running.catch(() => {})
    }
    return running
  }
  return {
    enqueue(value) { pending = value; start() },
    async flush() { while (running || (pending && !failed)) await (running ?? start()); if (failed) throw new Error('Состояние вкладок не сохранено') },
    retry() { failed = false; start(); return this.flush() },
  }
}
