<script>
  import { onMount, onDestroy } from 'svelte'
  import * as api from '../api.js'

  let { loadPreferences = () => api.getWorkspacePreferences(), savePreferences = value => api.saveWorkspacePreferences(value), onBusyChange = () => {}, onPreferencesChange = () => {} } = $props()
  let loading = $state(true)
  let loaded = $state(false)
  let busy = $state(false)
  let enabled = $state(true)
  let threshold = $state(20)
  let savedThreshold = 20
  let error = $state('')
  let saved = $state(false)
  let active = true

  onMount(load)
  onDestroy(() => { active = false; onBusyChange(false) })

  async function load() {
    loading = true
    error = ''
    try {
      const preferences = await loadPreferences()
      if (!active) return
      enabled = preferences.warning_enabled ?? true
      threshold = preferences.warning_threshold ?? 20
      savedThreshold = threshold
      loaded = true
    } catch (failure) {
      if (active) error = failure.message || 'Не удалось загрузить настройку'
    } finally { if (active) loading = false }
  }
  async function save() {
    if (busy) return
    error = ''
    saved = false
    const number = Number(threshold)
    if (enabled && (!Number.isSafeInteger(number) || number < 1 || number > 1000000)) {
      error = 'Введите положительное целое количество заметок от 1 до 1000000'
      return
    }
    busy = true
    onBusyChange(true)
    try {
      const preferences = { warning_enabled: enabled, warning_threshold: Number.isSafeInteger(number) && number > 0 && number <= 1000000 ? number : savedThreshold }
      const result = await savePreferences(preferences)
      if (!active) return
      savedThreshold = result?.warning_threshold ?? preferences.warning_threshold
      threshold = savedThreshold
      await onPreferencesChange(result ?? preferences)
      if (active) saved = true
    } catch (failure) {
      if (active) error = failure.message || 'Не удалось сохранить настройку'
    } finally {
      if (active) { busy = false; onBusyChange(false) }
    }
  }
</script>

<section class="max-w-2xl">
  <h1 class="text-3xl font-bold tracking-tight text-slate-950">Вкладки</h1>
  <p class="mt-2 text-slate-600">Предупреждение о большом количестве открытых заметок действует для всех баз и браузеров приложения.</p>
  {#if loading}
    <p role="status" class="mt-6 text-slate-600">Загрузка настройки вкладок…</p>
  {:else if loaded}
    <form class="mt-8 space-y-6" onsubmit={event => { event.preventDefault(); save() }} novalidate>
      <label class="flex items-center gap-3 text-slate-800">
        <input type="checkbox" bind:checked={enabled} disabled={busy} class="h-4 w-4" />
        Предупреждать о большом количестве открытых заметок
      </label>
      <div>
        <label for="workspace-warning-threshold" class="block text-sm font-semibold text-slate-800">Количество открытых заметок</label>
        <input id="workspace-warning-threshold" type="number" min="1" max="1000000" step="1" bind:value={threshold} disabled={busy || !enabled} aria-describedby="workspace-warning-help" class="mt-2 w-32 rounded-lg border border-slate-300 px-3 py-2 disabled:bg-slate-100" />
        <p id="workspace-warning-help" class="mt-2 text-sm text-slate-600">Предупреждение появляется при превышении этого числа. Закреплённые заметки учитываются, поиск — нет. Жёсткого лимита нет; множество больших заметок и история отмены могут потреблять больше памяти.</p>
      </div>
      {#if error}<p role="alert" class="text-sm text-red-700">{error}</p>{/if}
      {#if saved}<p role="status" class="text-sm text-green-700">Настройка сохранена</p>{/if}
      <button type="submit" disabled={busy} class="rounded-lg bg-blue-600 px-4 py-2 text-sm font-semibold text-white hover:bg-blue-700 disabled:opacity-50">{busy ? 'Сохранение…' : 'Сохранить'}</button>
    </form>
  {:else}
    <p role="alert" class="mt-6 text-sm text-red-700">{error}</p>
    <button type="button" onclick={load} class="mt-3 rounded-lg border border-slate-300 px-4 py-2 text-sm font-semibold">Повторить загрузку</button>
  {/if}
</section>
