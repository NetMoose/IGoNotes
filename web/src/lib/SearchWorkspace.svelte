<script>
  import { tick, untrack } from 'svelte'
  import { getSearchStatus, searchNotes } from './api.js'
  import { snippetParts } from './search.js'

  let { embedded = false, initialState = null, onStateChange = () => {}, active = false, baseName = '', onBack, onSelect, busy = false, error: navigationError = '' } = $props()
  let query = $state(untrack(() => initialState?.query ?? ''))
  let restorePage = untrack(() => initialState?.page ?? 0)
  let pageIndex = 0
  let restoreScroll = untrack(() => initialState?.scroll ?? 0)
  let list
  function reportState() { onStateChange({query, page:pageIndex, scroll:list?.scrollTop ?? restoreScroll}) }
  let items = $state([])
  let status = $state(null)
  let error = $state('')
  let loading = $state(false)
  let cursor = $state('')
  let hasMore = $state(false)
  let previousCursors = $state([])
  let pageCursor = ''
  let hasSnapshot = false
  let refresh = $state(0)
  let input
  let generation = 0
  let controller
  let retryTimer
  let shownQuery = ''
  let shownRevision = ''
  let shownScope = ''

  function clearResults() {
    items = []
    cursor = ''
    hasMore = false
    previousCursors = []
    pageIndex = 0
    pageCursor = ''
    hasSnapshot = false
  }

  async function run(value, token, signal, direction = '') {
    let queryAttempted = false
    try {
      const current = await getSearchStatus(signal)
      if (token !== generation) return
      status = current
      if (current.state !== 'ready') {
        clearResults()
        error = ''
        return
      }
      if (!value.trim()) { clearResults(); error = ''; return }
      if (!direction && hasSnapshot && shownQuery === value && shownRevision === current.index_revision && shownScope === current.scope) return
      if (direction && (shownRevision !== current.index_revision || shownScope !== current.scope)) {
        throw new Error('Выдача изменилась. Обновите результаты.')
      }
      loading = true
      error = ''
      const requestedCursor = direction === 'next' ? cursor : direction === 'previous' ? previousCursors.at(-1) : ''
      if (!direction) clearResults()
      shownQuery = value
      shownScope = current.scope
      shownRevision = current.index_revision
      queryAttempted = true
      const result = await searchNotes({ q: value, scope: current.scope, cursor: requestedCursor, signal })
      if (token !== generation) return
      if (result.scope !== current.scope || (direction && result.index_revision !== shownRevision)) {
        throw new Error('Выдача изменилась. Обновите результаты.')
      }
      if (direction === 'next') { previousCursors = [...previousCursors, pageCursor].slice(-32); pageIndex += 1 }
      if (direction === 'previous') { previousCursors = previousCursors.slice(0, -1); pageIndex = Math.max(0, pageIndex - 1) }
      pageCursor = requestedCursor
      // Retain a single bounded page. History stores only up to 32 opaque cursors.
      items = result.items
      hasSnapshot = true
      shownRevision = result.index_revision
      cursor = result.next_cursor
      hasMore = result.has_more
      if (!direction && restorePage > 0) {
        let remaining = restorePage
        restorePage = 0
        while (remaining-- > 0 && hasMore && token === generation) {
          const nextCursor = cursor
          const next = await searchNotes({q:value,scope:current.scope,cursor:nextCursor,signal})
          if (token !== generation) return
          if (next.scope !== current.scope || next.index_revision !== shownRevision) throw new Error('Выдача изменилась. Обновите результаты.')
          previousCursors = [...previousCursors, pageCursor].slice(-32)
          pageIndex += 1
          pageCursor = nextCursor; items = next.items; cursor = next.next_cursor; hasMore = next.has_more
        }
      }
      await tick()
      if (token !== generation) return
      if (list && restoreScroll) { list.scrollTop = restoreScroll; restoreScroll = 0 }
      reportState()
    } catch (failure) {
      if (token !== generation) return
      clearResults()
      hasSnapshot = queryAttempted
      error = failure.message || 'Не удалось выполнить поиск'
    } finally {
      if (token === generation) {
        loading = false
        clearTimeout(retryTimer)
        retryTimer = setTimeout(() => void run(value, token, signal), 1500)
      }
    }
  }

  function changePage(direction) {
    clearTimeout(retryTimer)
    controller?.abort()
    controller = new AbortController()
    void run(query, ++generation, controller.signal, direction)
  }

  function editQuery(event) {
    query = event.currentTarget.value
    restorePage = 0; restoreScroll = 0
    clearResults()
    reportState()
    error = ''
  }

  $effect(() => {
    const value = query
    const visible = active
    refresh
    const token = ++generation
    controller?.abort()
    clearTimeout(retryTimer)
    if (!visible) return
    controller = new AbortController()
    const signal = controller.signal
    const timer = setTimeout(() => void run(value, token, signal), value.trim() ? 200 : 0)
    return () => { clearTimeout(timer); clearTimeout(retryTimer); controller?.abort(); generation += 1 }
  })

  $effect(() => {
    if (active) void tick().then(() => input?.focus())
  })
</script>

<main class="flex {embedded ? 'h-full' : 'h-screen'} min-w-0 flex-col bg-slate-50 text-slate-800" aria-label="Поиск заметок" aria-busy={loading || busy}>
  <header class="border-b bg-white px-4 py-4 sm:px-8">
    {#if !embedded}<button type="button" class="rounded px-2 py-1 text-blue-700 focus-visible:outline-2" onclick={onBack} disabled={busy}>← Назад к заметкам</button>{/if}
    <h1 class="mt-3 break-words text-xl font-semibold">Поиск — {baseName}</h1>
    <label class="mt-4 block" for="note-search">Поиск в сохранённых заметках</label>
    <input bind:this={input} id="note-search" type="search" disabled={busy} value={query} oninput={editQuery} aria-describedby="search-help" class="mt-2 w-full rounded border border-slate-400 bg-white px-3 py-2 focus-visible:outline-2 focus-visible:outline-blue-600" />
    <p id="search-help" class="mt-2 text-sm text-slate-600">Все слова должны встретиться в заметке. Для буквальной подстроки используйте двойные кавычки.</p>
  </header>
  <div bind:this={list} onscroll={reportState} class="min-h-0 flex-1 overflow-y-auto p-4 sm:px-8">
    {#if navigationError}<p role="alert" class="mb-3 text-red-700">{navigationError}</p>{/if}
    {#if error}<p role="alert" class="text-red-700">{error}</p>{/if}
    {#if status?.state === 'preparing'}
      <p role="status">Подготовка поиска… Редактор доступен.</p>
    {:else if status?.state === 'updating'}
      <p role="status">Обновление поиска… Редактор доступен.</p>
    {:else if status?.state === 'error'}
      <p role="alert">{status.message || 'Ошибка поискового индекса. Обновите дерево заметок и повторите поиск.'}</p>
    {:else if !query.trim()}
      <p role="status">Введите слова или подстроку в кавычках.</p>
    {:else if loading}
      <p role="status">Поиск…</p>
    {:else if !error && !items.length}
      <p role="status">Ничего не найдено.</p>
    {/if}
    {#if error || status?.state === 'error'}
      <button type="button" class="my-3 rounded border px-3 py-2" onclick={() => { shownRevision = ''; refresh += 1 }}>Обновить результаты</button>
    {/if}
    <ul class="space-y-3" aria-label="Результаты поиска">
      {#each items as item (item.id)}
        <li>
          <button type="button" disabled={busy || loading} onclick={() => onSelect(item, query, shownScope)} class="block w-full min-w-0 rounded-lg border border-slate-200 bg-white p-4 text-left hover:border-blue-500 focus-visible:outline-2 focus-visible:outline-blue-600 disabled:opacity-60">
            <span class="block break-all font-semibold">{item.name}</span>
            <span class="block break-all text-sm text-slate-500">{item.path}</span>
            <span class="mt-2 block whitespace-pre-wrap break-words font-mono text-sm">{#each snippetParts(item.snippet, item.matches) as part}{#if part.marked}<mark>{part.text}</mark>{:else}{part.text}{/if}{/each}</span>
          </button>
        </li>
      {/each}
    </ul>
    <nav aria-label="Страницы результатов" class="my-4 flex flex-wrap gap-3">
      {#if previousCursors.length}<button type="button" onclick={() => changePage('previous')} disabled={loading || busy} class="rounded border bg-white px-4 py-2">Предыдущая страница</button>{/if}
      {#if hasMore}<button type="button" onclick={() => changePage('next')} disabled={loading || busy} class="rounded border bg-white px-4 py-2">Следующая страница</button>{/if}
    </nav>
  </div>
</main>
