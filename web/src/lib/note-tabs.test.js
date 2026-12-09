import { describe, expect, it } from 'vitest'
import { createWorkspace, openNote, activateTab, closeTab, togglePin, openSearch, renameTabs, removeTabs, shouldWarnAboutTabs } from './note-tabs.js'

const note = (path) => ({ path })
const active = (w) => w.tabs.find(t => t.id === w.active_tab_id)
const open = (w, path, options) => openNote(w, note(path), options)

describe('note tabs', () => {
  it('starts empty and replaces only the active ordinary note with a stable id', () => {
    const empty = createWorkspace()
    const a = open(empty, 'a.md')
    const b = open(a, 'b.md')
    expect(empty.tabs).toEqual([])
    expect(a.tabs[0].path).toBe('a.md')
    expect(b.tabs).toHaveLength(1)
    expect(active(b)).toMatchObject({ id: active(a).id, path: 'b.md' })
  })
  it('reuses open notes before considering explicit new tabs and preserves order', () => {
    const a = open(createWorkspace(), 'a.md')
    const b = open(a, 'b.md', { newTab: true })
    const reused = open(b, 'a.md', { newTab: true })
    expect(reused.tabs).toEqual(b.tabs)
    expect(active(reused).path).toBe('a.md')
  })
  it('protects pinned notes and uses the last ordinary note for search results', () => {
    let w = open(createWorkspace(), 'pin.md')
    w = togglePin(w, active(w).id)
    w = open(w, 'ordinary.md')
    const ordinaryId = active(w).id
    w = openSearch(w)
    w = open(w, 'result.md', { fromSearch: true })
    expect(active(w)).toMatchObject({ id: ordinaryId, path: 'result.md' })
    expect(w.tabs.map(t => t.type === 'search' ? 'search' : t.path)).toEqual(['pin.md', 'result.md', 'search'])
    w = activateTab(w, w.tabs[0].id)
    w = open(w, 'another.md')
    expect(w.tabs).toHaveLength(4)
  })
  it('creates from search without an ordinary tab and keeps one search with remembered state', () => {
    let w = openSearch(createWorkspace())
    w = { ...w, search: { query: 'hello', page: 2, scroll: 50 } }
    expect(openSearch(w).tabs).toHaveLength(1)
    w = open(w, 'result.md', { fromSearch: true })
    expect(w.tabs).toHaveLength(2)
    const searchId = w.tabs.find(t => t.type === 'search').id
    w = closeTab(w, searchId)
    expect(openSearch(w).search).toEqual({ query: 'hello', page: 2, scroll: 50 })
  })
  it('moves pinned tabs to the end of the left group and unpinned to the first ordinary place', () => {
    let w = open(createWorkspace(), 'a.md')
    w = open(w, 'b.md', { newTab: true })
    w = open(w, 'c.md', { newTab: true })
    const [a,b,c] = w.tabs.map(t => t.id)
    w = togglePin(w, b)
    w = togglePin(w, c)
    expect(w.tabs.map(t => t.id)).toEqual([b,c,a])
    expect(w.last_ordinary_note_tab_id).toBeNull()
    w = togglePin(w, b)
    expect(w.tabs.map(t => t.id)).toEqual([c,b,a])
    expect(closeTab(w,c)).toEqual(w)
  })
  it('closes to the right, then left, and invalidates the last ordinary pointer', () => {
    let w = open(createWorkspace(), 'a.md')
    w = open(w, 'b.md', { newTab: true })
    w = open(w, 'c.md', { newTab: true })
    w = activateTab(w,w.tabs[1].id)
    w = closeTab(w,w.active_tab_id)
    expect(active(w).path).toBe('c.md')
    w = closeTab(w,w.active_tab_id)
    expect(active(w).path).toBe('a.md')
    w = closeTab(w,w.active_tab_id)
    expect(w).toMatchObject({ tabs: [], active_tab_id: null, last_ordinary_note_tab_id: null })
  })
  it('renames folder descendants on path boundaries and removes even pinned deleted notes', () => {
    let w = open(createWorkspace(), 'dir/a.md')
    w = togglePin(w,w.active_tab_id)
    w = open(w,'directory/b.md')
    w = renameTabs(w,'dir','new')
    expect(w.tabs.map(t => t.path)).toEqual(['new/a.md','directory/b.md'])
    w = removeTabs(w,'new')
    expect(w.tabs.map(t => t.path)).toEqual(['directory/b.md'])
  })
  it('warns only when creating note tabs above the threshold, including pinned notes', () => {
    let w = createWorkspace()
    for (let n=0;n<20;n++) w = open(w,`${n}.md`,{newTab:true})
    const next = open(w,'21.md',{newTab:true})
    expect(shouldWarnAboutTabs(w,next,{warning_enabled:true,warning_threshold:20})).toBe(true)
    expect(shouldWarnAboutTabs(w,openSearch(w),{warning_enabled:true,warning_threshold:20})).toBe(false)
    expect(shouldWarnAboutTabs(w,open(w,'replacement.md'),{warning_enabled:true,warning_threshold:19})).toBe(false)
    expect(shouldWarnAboutTabs(w,next,{warning_enabled:false,warning_threshold:20})).toBe(false)
  })
})

describe('restored workspace metadata', () => {
  it('uses the active newly unpinned note for the next search result', () => {
    let w = open(createWorkspace(),'a.md')
    const id = w.active_tab_id
    w = togglePin(w,id)
    w = togglePin(w,id)
    w = openSearch(w)
    w = open(w,'result.md',{fromSearch:true})
    expect(w.tabs).toHaveLength(2)
    expect(w.active_tab_id).toBe(id)
  })
  it('uses the restored ordinary pointer without changing pinned/search activation history', () => {
    const w = {
      ...createWorkspace(),
      tabs: [
        { id:'pin', type:'note', path:'pin.md', pinned:true },
        { id:'ordinary', type:'note', path:'ordinary.md', pinned:false, position:{mode:'source',scroll_top:30} },
        { id:'search', type:'search', pinned:false },
      ],
      active_tab_id:'search', last_ordinary_note_tab_id:'ordinary',
    }
    const fromPinned = activateTab(w,'pin')
    expect(fromPinned.last_ordinary_note_tab_id).toBe('ordinary')
    const opened = openNote(fromPinned,{path:'result.md'},{fromSearch:true})
    expect(opened.active_tab_id).toBe('ordinary')
    expect(opened.tabs[1]).toEqual({id:'ordinary',type:'note',path:'result.md',pinned:false})
    expect(w.tabs[1].position.scroll_top).toBe(30)
  })
  it('retains the nearest surviving right neighbor when several deleted siblings disappear', () => {
    let w = open(createWorkspace(),'left.md')
    w = open(w,'folder/a.md',{newTab:true})
    const activeId = w.active_tab_id
    w = open(w,'folder/b.md',{newTab:true})
    w = open(w,'right.md',{newTab:true})
    w = activateTab(w,activeId)
    w = removeTabs(w,'folder')
    expect(active(w).path).toBe('right.md')
  })
  it('permits search pinning and invalidates a pinned ordinary pointer without choosing a different note', () => {
    let w = open(createWorkspace(),'a.md')
    const aId = w.active_tab_id
    w = openSearch(w)
    const searchId = w.active_tab_id
    w = togglePin(w,searchId)
    expect(w.tabs[0]).toMatchObject({id:searchId,pinned:true})
    expect(w.last_ordinary_note_tab_id).toBe(aId)
    w = togglePin(w,aId)
    expect(w.last_ordinary_note_tab_id).toBeNull()
    w = open(w,'result.md',{fromSearch:true})
    expect(w.tabs).toHaveLength(3)
    expect(active(w).path).toBe('result.md')
  })
})
