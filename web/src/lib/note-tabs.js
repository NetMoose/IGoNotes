// Workspace metadata contains no note content or editor history.
export function createWorkspace() {
  return { version: 1, tabs: [], active_tab_id: null, last_ordinary_note_tab_id: null, search: { query: '', page: 0, scroll: 0 } }
}

export function tabLabel(tab) {
  return tab.type === 'search' ? 'Поиск' : tab.path.split('/').at(-1)
}

const ordinary = tab => tab?.type === 'note' && !tab.pinned
const newId = workspace => {
  let n = 1
  while (workspace.tabs.some(tab => tab.id === `tab-${n}`)) n++
  return `tab-${n}`
}

export function activateTab(workspace, id) {
  const tab = workspace.tabs.find(tab => tab.id === id)
  if (!tab) return workspace
  return { ...workspace, active_tab_id: id, last_ordinary_note_tab_id: ordinary(tab) ? id : workspace.last_ordinary_note_tab_id }
}

export function openNote(workspace, node, { newTab = false, fromSearch = false } = {}) {
  const path = typeof node === 'string' ? node : node.path
  const existing = workspace.tabs.find(tab => tab.type === 'note' && tab.path === path)
  if (existing) return activateTab(workspace, existing.id)
  const replaceId = fromSearch ? workspace.last_ordinary_note_tab_id : workspace.active_tab_id
  const replacement = !newTab && workspace.tabs.find(tab => tab.id === replaceId && ordinary(tab))
  const tab = { id: replacement ? replacement.id : newId(workspace), type: 'note', path, pinned: false }
  const tabs = replacement ? workspace.tabs.map(item => item.id === replacement.id ? tab : item) : [...workspace.tabs, tab]
  return activateTab({ ...workspace, tabs }, tab.id)
}

export function openSearch(workspace) {
  const existing = workspace.tabs.find(tab => tab.type === 'search')
  if (existing) return activateTab(workspace, existing.id)
  const tab = { id: newId(workspace), type: 'search', pinned: false }
  return activateTab({ ...workspace, tabs: [...workspace.tabs, tab] }, tab.id)
}

function withoutTabs(workspace, predicate) {
  const oldIndex = workspace.tabs.findIndex(tab => tab.id === workspace.active_tab_id)
  const tabs = workspace.tabs.filter(tab => !predicate(tab))
  let activeId = workspace.active_tab_id
  if (!tabs.some(tab => tab.id === activeId)) {
    activeId = workspace.tabs.slice(oldIndex + 1).find(tab => !predicate(tab))?.id
      ?? workspace.tabs.slice(0, Math.max(oldIndex, 0)).reverse().find(tab => !predicate(tab))?.id ?? null
  }
  const last = tabs.find(tab => tab.id === workspace.last_ordinary_note_tab_id && ordinary(tab))?.id ?? null
  const next = { ...workspace, tabs, active_tab_id: activeId, last_ordinary_note_tab_id: last }
  return activeId !== workspace.active_tab_id && activeId ? activateTab(next, activeId) : next
}

export function closeTab(workspace, id) {
  if (!workspace.tabs.some(tab => tab.id === id && !tab.pinned)) return workspace
  return withoutTabs(workspace, tab => tab.id === id)
}

export function togglePin(workspace, id) {
  const target = workspace.tabs.find(tab => tab.id === id)
  if (!target) return workspace
  const changed = { ...target, pinned: !target.pinned }
  const remaining = workspace.tabs.filter(tab => tab.id !== id)
  const firstOrdinary = remaining.findIndex(tab => !tab.pinned)
  const index = firstOrdinary < 0 ? remaining.length : firstOrdinary
  const tabs = [...remaining.slice(0,index), changed, ...remaining.slice(index)]
  const next = { ...workspace, tabs, last_ordinary_note_tab_id: changed.pinned && workspace.last_ordinary_note_tab_id === id ? null : workspace.last_ordinary_note_tab_id }
  return id === workspace.active_tab_id && ordinary(changed) ? activateTab(next, id) : next
}

const withinPath = (path, root) => path === root || path.startsWith(`${root}/`)
export function renameTabs(workspace, oldPath, newPath) {
  return { ...workspace, tabs: workspace.tabs.map(tab => tab.type === 'note' && withinPath(tab.path, oldPath) ? { ...tab, path: newPath + tab.path.slice(oldPath.length) } : tab) }
}
export function removeTabs(workspace, path) {
  return withoutTabs(workspace, tab => tab.type === 'note' && withinPath(tab.path, path))
}
export const noteTabCount = workspace => workspace.tabs.filter(tab => tab.type === 'note').length
export function shouldWarnAboutTabs(before, after, preferences = {}) {
  return (preferences.warning_enabled ?? true) && noteTabCount(after) > (preferences.warning_threshold ?? 20) && noteTabCount(after) > noteTabCount(before)
}
