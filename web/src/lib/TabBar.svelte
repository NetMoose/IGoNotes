<script>
  import { tick } from 'svelte'
  import { tabLabel } from './note-tabs.js'

  let { workspace, onActivate = () => {}, onClose = () => {}, onPin = () => {} } = $props()
  let menu = $state(null)
  let menuElement = $state()
  const buttons = new Map()

  function revealActive() {
    buttons.get(workspace.active_tab_id)?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
  }

  $effect(() => {
    revealActive()
  })

  function register(node, id) {
    buttons.set(id, node)
    return { destroy: () => buttons.delete(id) }
  }
  async function showMenu(event, tab) {
    event.preventDefault()
    const trigger = buttons.get(tab.id)
    const bounds = trigger.getBoundingClientRect()
    menu = { tab, trigger, x: Math.max(0, Math.min(event.clientX || bounds.left, window.innerWidth - 180)), y: Math.max(0, Math.min(event.clientY || bounds.bottom, window.innerHeight - 100)) }
    await tick()
    menuElement?.querySelector('button:not(:disabled)')?.focus()
  }
  async function hideMenu(restore = false) {
    const trigger = menu?.trigger
    menu = null
    if (restore) { await tick(); trigger?.focus() }
  }
  function tabKeys(event, tab) {
    if (event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10')) return showMenu(event, tab)
    const index = workspace.tabs.findIndex(item => item.id === tab.id)
    let next
    if (event.key === 'ArrowRight') next = (index + 1) % workspace.tabs.length
    else if (event.key === 'ArrowLeft') next = (index + workspace.tabs.length - 1) % workspace.tabs.length
    else if (event.key === 'Home') next = 0
    else if (event.key === 'End') next = workspace.tabs.length - 1
    else return
    event.preventDefault()
    const id = workspace.tabs[next].id
    onActivate(id)
    buttons.get(id)?.focus()
  }
  function menuKeys(event) {
    if (event.key === 'Escape') { event.preventDefault(); hideMenu(true); return }
    if (event.key === 'Tab') { hideMenu(); return }
    const items = [...menuElement.querySelectorAll('button:not(:disabled)')]
    const index = items.indexOf(document.activeElement)
    let next
    if (event.key === 'ArrowDown') next = (index + 1) % items.length
    else if (event.key === 'ArrowUp') next = (index + items.length - 1) % items.length
    else if (event.key === 'Home') next = 0
    else if (event.key === 'End') next = items.length - 1
    else return
    event.preventDefault()
    items[next]?.focus()
  }
  function outside(event) {
    if (menu && !menuElement?.contains(event.target)) hideMenu()
  }
</script>

<svelte:window onpointerdown={outside} onblur={() => hideMenu()} onresize={revealActive} />

<div role="tablist" aria-label="Открытые вкладки" class="flex min-w-0 shrink-0 gap-1 overflow-x-auto border-b border-slate-200 bg-slate-50 p-1">
  {#each workspace.tabs as tab (tab.id)}
    <div role="presentation" class={`flex shrink-0 items-center rounded-t border-b-2 ${tab.id === workspace.active_tab_id ? 'border-blue-600 bg-white' : 'border-transparent'} ${tab.type === 'search' ? 'bg-teal-50 text-teal-900' : 'text-slate-700'}`}>
      <button
        type="button" role="tab" id={`workspace-tab-${tab.id}`}
        use:register={tab.id}
        aria-selected={tab.id === workspace.active_tab_id}
        aria-controls="workspace-tab-panel"
        aria-label={`${tabLabel(tab)}${tab.pinned ? ' (закреплена)' : ''}`}
        tabindex={tab.id === workspace.active_tab_id ? 0 : -1}
        title={tab.type === 'note' ? tab.path : 'Поиск по заметкам'}
        class="flex items-center gap-2 whitespace-nowrap px-3 py-2 text-sm focus-visible:outline-2 focus-visible:outline-blue-600"
        onclick={() => onActivate(tab.id)} oncontextmenu={event => showMenu(event, tab)} onkeydown={event => tabKeys(event, tab)}
      >
        {#if tab.type === 'search'}
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" class="h-4 w-4"><path d="M5 6h4v11H2l3-11Zm10 0h4l3 11h-7V6ZM9 10h6M6 3h3v3m6 0V3h3"/><circle cx="5.5" cy="17" r="3.5"/><circle cx="18.5" cy="17" r="3.5"/></svg>
        {/if}
        {#if tab.pinned}<span aria-hidden="true">📌</span>{/if}
        {tabLabel(tab)}
      </button>
      {#if !tab.pinned}
        <button type="button" aria-label={`Закрыть ${tabLabel(tab)}`} title="Закрыть вкладку" class="mr-1 rounded px-2 py-1 text-slate-500 hover:bg-slate-200 focus-visible:outline-2 focus-visible:outline-blue-600" onclick={() => onClose(tab.id)}>×</button>
      {/if}
    </div>
  {/each}
</div>

{#if menu}
  <div bind:this={menuElement} role="menu" tabindex="-1" aria-label={`Действия вкладки ${tabLabel(menu.tab)}`} class="fixed z-50 min-w-44 rounded-lg border border-slate-200 bg-white p-1 text-sm text-slate-800 shadow-lg" style={`left:${menu.x}px;top:${menu.y}px`} onkeydown={menuKeys}>
    <button role="menuitem" type="button" class="block w-full rounded px-3 py-2 text-left hover:bg-slate-100 focus:bg-slate-100" onclick={() => { const id = menu.tab.id; hideMenu(true); onPin(id) }}>{menu.tab.pinned ? 'Открепить' : 'Закрепить'}</button>
    <button role="menuitem" type="button" disabled={menu.tab.pinned} class="block w-full rounded px-3 py-2 text-left hover:bg-slate-100 focus:bg-slate-100 disabled:opacity-40" onclick={() => { const id = menu.tab.id; hideMenu(true); onClose(id) }}>Закрыть</button>
  </div>
{/if}
