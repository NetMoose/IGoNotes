<script>
  import { onMount, tick, untrack } from 'svelte'

  import { getWorkspace, saveWorkspace, getWorkspacePreferences, getNotes, locateSearchResult, deleteNote, getConfig, getGitStatus, getNote, renameNote, resumeGit, saveNote, switchBase, syncGit } from './lib/api.js'
  import { openSettingsSafely, switchBaseSafely } from './lib/app-transitions.js'
  import { activeBase } from './lib/base-draft.js'
  import StaleNoteDialog from './lib/StaleNoteDialog.svelte'
  import { makeStaleNote, readNoteResponse, readSaveResponse } from './lib/stale-note.js'
  import { changedPathKey, noteInChangedPaths, terminalChangedPaths } from './lib/git/changed-paths.js'
  import GitConflictWorkspace from './lib/git/GitConflictWorkspace.svelte'
  import { createGitStatusPoller } from './lib/git/git-status-poller.js'
  import NotesWorkspace from './lib/NotesWorkspace.svelte'
  import SettingsWorkspace from './lib/settings/SettingsWorkspace.svelte'
  import SearchWorkspace from './lib/SearchWorkspace.svelte'
  import { sourceRangeToEditor } from './lib/search.js'
  import { createWorkspace, openNote as openNoteTab, activateTab, closeTab as removeTab, togglePin, openSearch as searchTab, renameTabs, removeTabs, shouldWarnAboutTabs } from './lib/note-tabs.js'
  import { createWorkspaceWriter } from './lib/workspace-writer.js'
  import SetupWizard from './lib/setup/SetupWizard.svelte'

  let workspace = $state(createWorkspace())
  let workspaceError = $state('')
  let workspaceReady = $state(false)
  let workspaceLoading = $state(false)
  let warning = $state(false)
  let preferences = $state({ warning_enabled: true, warning_threshold: 20 })
  let settingsSection = $state('bases')
  let workspaceToken = ''
  let workspaceGeneration = 0
  let positionTimer, warningTimer
  let writer
  let lastQueuedSnapshot = ''
  let pageLeaving = false
  let preferencesRequest
  let editorSessions = $state.raw(new Map())
  const baseSessions = new Map()
  let selectedTab = $derived(workspace.tabs.find(tab => tab.id === workspace.active_tab_id))
  let searching = $derived(selectedTab?.type === 'search')
  let screen = $state('loading')
  let config = $state(null)
  let loadError = $state('')
  let activeNote = $state(null)
  let noteRevision = $state('')
  let markdownContent = $state('')
  let basePath = $state('')
  let saveStatus = $state('idle')
  let transitionError = $state('')
  let dirty = $state(false)
  let transitioning = $state(false)
  let notesWorkspace = $state()
  let gitStatuses = $state([])
  let gitPollError = $state('')
  let gitBusyBase = $state('')
  let gitActionErrors = $state({})
  let staleNote = $state(null)
  let stalePending = $state(false)
  let searchError = $state('')
  let acceptedGitOperation = $state(null)

  let saveTimer = null
  let statusTimer = null
  let savePromise = null
  let statusGeneration = 0
  let transitionCount = 0
  let transitionGeneration = 0
  let ignoreNextChange = false
  let mounted = false
  let loadToken = 0
  let noteRequestToken = 0
  let gitPoller = null
  let gitPolling = false
  let changedPathProcessing = Promise.resolve()
  const processedChangedPathBuckets = new Map()
  const conflictDrafts = new Map()
  const workspaceFlushFailures = new WeakSet()

  let currentBase = $derived(activeBase(config))
  let activeGitStatus = $derived(gitStatuses.find((status) => status.base === config?.current_base) ?? null)
  let conflictWorkspaceActive = $derived(
    activeGitStatus?.state === 'conflict'
    || acceptedGitOperation?.base === config?.current_base,
  )

  function errorMessage(error, fallback) {
    return typeof error?.message === 'string' && error.message ? error.message : fallback
  }

  function clearSaveTimer() {
    if (saveTimer === null) return
    clearTimeout(saveTimer)
    saveTimer = null
  }

  function clearStatusTimer() {
    statusGeneration += 1
    if (statusTimer === null) return
    clearTimeout(statusTimer)
    statusTimer = null
  }

  function beginTransition() {
    const generation = transitionGeneration
    transitionCount += 1
    transitioning = true
    return generation
  }

  function endTransition(generation) {
    if (generation !== transitionGeneration) return
    transitionCount = Math.max(0, transitionCount - 1)
    transitioning = transitionCount > 0
  }

  function resetTransitionState() {
    transitionGeneration += 1
    transitionCount = 0
    transitioning = false
  }

  function applyConfig(savedConfig) {
    const previous = activeBase(config)
    const current = activeBase(savedConfig)
    const configuredPaths = new Set((savedConfig?.bases ?? []).map(base => base.path))
    for (const path of baseSessions.keys()) if (!configuredPaths.has(path)) baseSessions.delete(path)

    if (previous?.path !== current?.path) {
      resetEditorState()
      workspaceReady = false
      workspaceGeneration += 1
      workspaceToken = ''
      workspace = createWorkspace()
      editorSessions = new Map()
    }

    config = savedConfig
    basePath = typeof current?.path === 'string' ? current.path : ''
    if (previous?.name !== current?.name) restoreConflictDraft(current?.name)
    ensureGitPolling()
  }

  async function applyGitStatuses(statuses) {
    gitStatuses = Array.isArray(statuses) ? statuses : []
    if (gitStatuses.some((status) => status.base === config?.current_base && status.state === 'conflict')) {
      clearSaveTimer()
    }
    settleAcceptedGitOperation()

    const snapshot = gitStatuses
    changedPathProcessing = changedPathProcessing
      .catch(() => {})
      .then(() => processChangedPaths(snapshot))
    return changedPathProcessing
  }

  function settleAcceptedGitOperation() {
    const accepted = acceptedGitOperation
    if (!accepted) return
    const status = gitStatuses.find((candidate) => candidate.base === accepted.base)
    if (!status || status.operation_id !== accepted.operationId) return
    if (['ready', 'error', 'paused'].includes(status.state)) acceptedGitOperation = null
  }

  function ensureGitPolling() {
    if (!mounted || !config?.setup_completed || gitPolling || !gitPoller) return
    gitPolling = true
    gitPoller.start()
  }

  async function refreshGitStatuses() {
    ensureGitPolling()
    return gitPoller?.refresh?.()
  }

  function resetEditorState() {
    noteRequestToken += 1
    resetTransitionState()
    clearSaveTimer()
    clearStatusTimer()
    activeNote = null
    noteRevision = ''
    staleNote = null
    stalePending = false
    ignoreNextChange = true
    markdownContent = ''
    dirty = false
    saveStatus = 'idle'
    transitionError = ''
  }

  async function loadApplication() {
    const token = ++loadToken
    screen = 'loading'
    loadError = ''

    try {
      const savedConfig = await getConfig()
      if (!mounted || token !== loadToken) return

      applyConfig(savedConfig)
      resetEditorState()
      screen = savedConfig?.setup_completed ? 'editor' : 'setup'
    } catch (error) {
      if (!mounted || token !== loadToken) return
      loadError = errorMessage(error, 'Не удалось загрузить настройки')
      screen = 'error'
    }
  }

  function finishSetup(savedConfig) {
    applyConfig(savedConfig)
    resetEditorState()
    screen = 'editor'
  }

  function capturePosition() {
    const position = notesWorkspace?.captureSession?.()
    if (position && selectedTab?.type === 'note') {
      workspace = { ...workspace, tabs: workspace.tabs.map(tab => tab.id === selectedTab.id ? { ...tab, position } : tab) }
    }
  }

  function queueSnapshot() {
    clearTimeout(positionTimer)
    if (!workspaceReady || !workspaceToken || !writer) return
    const snapshot = JSON.parse(JSON.stringify(workspace))
    snapshot.active_tab_id ??= ''
    snapshot.last_ordinary_note_tab_id ??= ''
    const serialized = JSON.stringify(snapshot)
    if (serialized === lastQueuedSnapshot) return
    lastQueuedSnapshot = serialized
    writer.enqueue({ base_token: workspaceToken, workspace: snapshot })
  }

  function positionChanged(position) {
    if (!selectedTab || selectedTab.type !== 'note') return
    workspace = { ...workspace, tabs: workspace.tabs.map(tab => tab.id === selectedTab.id ? { ...tab, position } : tab) }
    clearTimeout(positionTimer)
    positionTimer = setTimeout(queueSnapshot, 400)
  }

  function searchChanged(value) {
    workspace = { ...workspace, search: value }
    clearTimeout(positionTimer)
    positionTimer = setTimeout(queueSnapshot, 400)
  }

  function warnIfNeeded(before, after) {
    if (!shouldWarnAboutTabs(before, after, preferences)) return
    warning = true
    clearTimeout(warningTimer)
    warningTimer = setTimeout(() => warning = false, 5000)
  }

  async function restoreWorkspace() {
    const generation = ++workspaceGeneration
    const requestToken = noteRequestToken
    workspaceLoading = true
    const path = basePath
    workspaceReady = false
    workspaceError = ''
    try {
      const [saved] = await Promise.all([getWorkspace(), preferencesRequest])
      if (!mounted || generation !== workspaceGeneration || requestToken !== noteRequestToken || path !== basePath) return
      workspaceToken = saved.base_token
      const tree = await getNotes()
      if (!mounted || generation !== workspaceGeneration || requestToken !== noteRequestToken) return
      const paths = new Set()
      function visit(nodes) { for (const n of nodes ?? []) { if (n.type === 'dir') visit(n.children); else paths.add(n.id) } }
      visit(tree)
      const retained = baseSessions.get(path)
      workspace = retained?.dirty ? retained.workspace : saved.workspace
      editorSessions = retained?.editorSessions ?? new Map()
      for (const tab of [...workspace.tabs]) if (tab.type === 'note' && !paths.has(tab.path)) {
        if (retained?.activeNote?.id === tab.path && retained.dirty) continue
        workspace = removeTabs(workspace, tab.path)
        editorSessions.delete(tab.path)
      }
      lastQueuedSnapshot = JSON.stringify(saved.workspace)
      writer = createWorkspaceWriter(data => saveWorkspace(data, pageLeaving && JSON.stringify(data).length < 60000 ? {keepalive:true} : {}), error => { if (generation === workspaceGeneration) workspaceError = errorMessage(error, 'Не удалось сохранить состояние вкладок') })
      const tab = workspace.tabs.find(t => t.id === workspace.active_tab_id)
      if (retained?.dirty && retained.activeNote?.id === tab?.path) {
        activeNote = retained.activeNote; noteRevision = retained.noteRevision
        ignoreNextChange = true; markdownContent = retained.markdownContent
        dirty = true; staleNote = retained.staleNote
      } else if (tab?.type === 'note') {
        try { const disk = await getNote(tab.path); if (generation === workspaceGeneration && requestToken === noteRequestToken) applyLoadedNote({id:tab.path,name:tab.path.split('/').at(-1)}, disk) }
        catch (error) { if (generation === workspaceGeneration) transitionError = errorMessage(error, 'Не удалось открыть вкладку') }
      }
      if (generation === workspaceGeneration && requestToken === noteRequestToken) { workspaceReady = true; warnIfNeeded(createWorkspace(), workspace) }
    } catch (error) {
      if (generation === workspaceGeneration) workspaceError = errorMessage(error, 'Не удалось восстановить вкладки')
    } finally { if (generation === workspaceGeneration) workspaceLoading = false }
  }

  async function retryWorkspace() {
    if (!workspaceReady) {
      try { await flushWorkspace(); capturePosition(); await restoreWorkspace() }
      catch (error) { showSaveError(error) }
      return
    }
    workspaceError = ''
    queueSnapshot()
    try { await writer.retry() } catch (error) { workspaceError = error.message }
  }

  $effect(() => {
    const path = basePath
    const setup = config?.setup_completed
    if (mounted && path && setup) untrack(() => void restoreWorkspace())
  })

  async function commitWorkspace(next, loaded = null) {
    capturePosition()
    // Preserve positions captured just before switching.
    next = { ...next, tabs: next.tabs.map(tab => {
      const old = workspace.tabs.find(t => t.id === tab.id && t.path === tab.path)
      return old?.position ? { ...tab, position: old.position } : tab
    }) }
    const before = workspace
    workspace = next
    const tab = next.tabs.find(t => t.id === next.active_tab_id)
    if (tab?.type === 'note') applyLoadedNote({ id: tab.path, name: tab.path.split('/').at(-1) }, loaded)
    else resetEditorState()
    await tick()
    const paths = new Set(next.tabs.filter(t => t.type === 'note').map(t => t.path))
    for (const path of editorSessions.keys()) if (!paths.has(path)) editorSessions.delete(path)
    warnIfNeeded(before, next)
    queueSnapshot()
  }

  async function loadNote(node, options = {}) {
    const token = ++noteRequestToken
    const base = workspaceGeneration
    const transition = beginTransition()
    transitionError = ''
    try {
      await flushWorkspace()
      if (!mounted || token !== noteRequestToken || base !== workspaceGeneration) return
      if (activeNote?.id === node.id) { capturePosition(); queueSnapshot(); return }
      const next = openNoteTab(workspace, node.id, options)
      const loaded = await getNote(node.id)
      if (!mounted || token !== noteRequestToken || base !== workspaceGeneration) return
      await flushWorkspace()
      if (token !== noteRequestToken) return
      await commitWorkspace(next, loaded)
    } catch (error) {
      if (mounted && token === noteRequestToken) {
        if (workspaceFlushFailures.has(error)) showSaveError(error)
        else transitionError = errorMessage(error, 'Не удалось открыть заметку')
      }
    } finally { endTransition(transition) }
  }

  async function selectTab(id) {
    const tab = workspace.tabs.find(t => t.id === id)
    if (!tab || (id === workspace.active_tab_id && (tab.type === 'search' || activeNote?.id === tab.path))) return
    if (tab.type === 'note') return loadNote({id:tab.path}, {newTab:true})
    return openSearch()
  }

  async function closeWorkspaceTab(id) {
    if (workspace.tabs.find(t => t.id === id)?.pinned) return
    capturePosition()
    const next = removeTab(workspace, id)
    if (next === workspace) return
    if (id !== workspace.active_tab_id) {
      capturePosition(); workspace = next; queueSnapshot();
      await tick();
      const paths = new Set(workspace.tabs.filter(t => t.type === 'note').map(t => t.path));
      for (const path of editorSessions.keys()) if (!paths.has(path)) editorSessions.delete(path);
      return
    }
    const generation = workspaceGeneration
    const token = ++noteRequestToken
    const transition = beginTransition()
    try {
      if (id === workspace.active_tab_id) await flushWorkspace()
      const tab = next.tabs.find(t => t.id === next.active_tab_id)
      const loaded = tab?.type === 'note' ? await getNote(tab.path) : null
      if (!mounted || generation !== workspaceGeneration || token !== noteRequestToken) return
      await commitWorkspace(next, loaded)
    } catch (error) { transitionError = errorMessage(error, 'Не удалось закрыть вкладку') }
    finally { endTransition(transition) }
  }

  function pinWorkspaceTab(id) { capturePosition(); workspace = togglePin(workspace, id); queueSnapshot() }

  function readLoadedNote(note) {
    return readNoteResponse(note)
  }

  function applyLoadedNote(node, response) {
    const note = readLoadedNote(response)
    clearSaveTimer()
    clearStatusTimer()
    activeNote = node
    noteRevision = note.revision
    ignoreNextChange = true
    markdownContent = note.content
    dirty = false
    staleNote = null
    saveStatus = 'idle'
    transitionError = ''
  }

  function showSaveError(error) {
    if (!mounted) return
    clearStatusTimer()
    saveStatus = 'error'
    transitionError = `Не удалось сохранить заметку: ${errorMessage(error, 'Неизвестная ошибка')}`
  }

  async function persistCurrentNote() {
    if (!activeNote || staleNote || stalePending) return
    if (savePromise) {
      await savePromise
      if (!mounted || !activeNote || !dirty) return
      return persistCurrentNote()
    }

    const operationNoteId = activeNote.id
    const operation = (async () => {
      while (mounted && activeNote?.id === operationNoteId && dirty) {
        const noteId = activeNote.id
        const content = markdownContent
        const revision = noteRevision
        clearSaveTimer()
        clearStatusTimer()
        saveStatus = 'saving'
        transitionError = ''

        try {
          const saved = readSaveResponse(await saveNote(noteId, content, revision))
          if (mounted && activeNote?.id === noteId) noteRevision = saved.revision
        } catch (error) {
          if (error?.status === 409 && error?.code === 'note_changed') {
            await stageStaleNote(noteId)
            return
          }
          showSaveError(error)
          throw error
        }

        if (!mounted || activeNote?.id !== noteId) return
        if (markdownContent !== content) continue

        dirty = false
        saveStatus = 'saved'
        const generation = statusGeneration
        statusTimer = setTimeout(() => {
          statusTimer = null
          if (mounted && generation === statusGeneration && activeNote?.id === noteId) {
            saveStatus = 'idle'
          }
        }, 3000)
      }
    })()

    savePromise = operation

    try {
      await operation
    } finally {
      if (savePromise === operation) savePromise = null
    }
  }

  async function flushPendingSave() {
    clearSaveTimer()
    if (savePromise) await savePromise
    assertNoStaleRecovery()
    if (dirty) await persistCurrentNote()
    assertNoStaleRecovery()
  }

  function assertNoStaleRecovery() {
    if (staleNote || stalePending) throw new Error('Сначала разрешите конфликт изменений заметки')
  }

  async function fetchDiskNote(noteId) {
    try {
      return readLoadedNote(await getNote(noteId))
    } catch (error) {
      if (error?.status === 404) return null
      throw error
    }
  }

  async function stageStaleNote(noteId, mine = null) {
    if (stalePending) return
    stalePending = true
    clearSaveTimer()
    try {
      const disk = await fetchDiskNote(noteId)
      if (!mounted || activeNote?.id !== noteId) return
      staleNote = makeStaleNote({ noteId, mine: mine ?? markdownContent, disk })
      dirty = true
      saveStatus = 'idle'
      transitionError = ''
    } finally {
      stalePending = false
    }
  }

  async function loadStaleDisk() {
    const stale = staleNote
    if (!stale || activeNote?.id !== stale.noteId) return
    if (stale.diskMissing) {
      const next = removeTabs(workspace, stale.noteId)
      const tab = next.tabs.find(t => t.id === next.active_tab_id)
      const disk = tab?.type === 'note' ? await getNote(tab.path) : null
      await commitWorkspace(next, disk)
      return
    }
    applyLoadedNote(activeNote, { content: stale.diskContent, revision: stale.diskRevision })
  }

  async function saveStaleNote({ content, revision }) {
    const stale = staleNote
    if (!stale || activeNote?.id !== stale.noteId || stale.diskMissing) return
    saveStatus = 'saving'
    try {
      const saved = readSaveResponse(await saveNote(stale.noteId, content, revision))
      if (!mounted || activeNote?.id !== stale.noteId) return
      noteRevision = saved.revision
      if (markdownContent !== content) {
        staleNote = makeStaleNote({
          noteId: stale.noteId,
          mine: markdownContent,
          disk: { content, revision: saved.revision },
        })
        dirty = true
        saveStatus = 'idle'
        return
      }
      ignoreNextChange = true
      markdownContent = content
      dirty = false
      staleNote = null
      saveStatus = 'saved'
    } catch (error) {
      if (error?.status === 409 && error?.code === 'note_changed') {
        await stageStaleNote(stale.noteId, content)
        return
      }
      showSaveError(error)
      throw error
    }
  }

  async function processChangedPaths(statuses) {
    if (!mounted || !notesWorkspace) return
    const baseName = config?.current_base
    const batches = []

    for (const status of statuses) {
      if (status?.base !== baseName) continue
      const paths = terminalChangedPaths(status)
      if (paths.length === 0) continue
      const bucket = `${status.repository_path}\0${status.operation_id}`
      const processed = processedChangedPathBuckets.get(bucket)
      const pending = paths.filter((path) => !processed?.has(changedPathKey(status, path)))
      if (pending.length > 0) batches.push({ status, bucket, paths: pending })
    }

    if (batches.length === 0) return
    const activeSave = savePromise
    if (activeSave) {
      try {
        await activeSave
      } catch {
        return
      }
      if (!mounted || staleNote || stalePending) return
    }
    const refreshedTree = await notesWorkspace.refreshTree?.()
    if (mounted && config?.current_base === baseName) await reconcileTabs(refreshedTree)
    if (!mounted || config?.current_base !== baseName) return

    const activePaths = batches.flatMap((batch) => batch.paths)
    if (activeNote && noteInChangedPaths(activeNote.id, activePaths)) {
      if (dirty || staleNote) {
        if (!staleNote) await stageStaleNote(activeNote.id)
      } else {
        const note = activeNote
        const requestToken = noteRequestToken
        const disk = await fetchDiskNote(note.id)
        if (!mounted || noteRequestToken !== requestToken || activeNote?.id !== note.id) return
        if (disk === null) resetEditorState()
        else applyLoadedNote(note, disk)
      }
    }

    if (!mounted || config?.current_base !== baseName) return
    for (const batch of batches) {
      let processed = processedChangedPathBuckets.get(batch.bucket)
      if (!processed) {
        processed = new Set()
        processedChangedPathBuckets.set(batch.bucket, processed)
      }
      for (const path of batch.paths) processed.add(changedPathKey(batch.status, path))
    }
    while (processedChangedPathBuckets.size > 128) {
      processedChangedPathBuckets.delete(processedChangedPathBuckets.keys().next().value)
    }
  }

  async function reconcileTabs(nodes) {
    if (!Array.isArray(nodes)) return
    const generation = workspaceGeneration
    const requestToken = noteRequestToken
    const paths = new Set()
    function visit(list) { for (const n of list) { if (n.type === 'dir') visit(n.children ?? []); else paths.add(n.id) } }
    visit(nodes)
    let next = workspace
    for (const tab of workspace.tabs) if (tab.type === 'note' && !paths.has(tab.path)) {
      if (activeNote?.id === tab.path && (dirty || staleNote)) { if (!staleNote) await stageStaleNote(tab.path); continue }
      next = removeTabs(next, tab.path)
    }
    if (generation !== workspaceGeneration || requestToken !== noteRequestToken) return
    if (next !== workspace) {
      if (next.active_tab_id === workspace.active_tab_id) {
        capturePosition(); workspace = { ...next, tabs: next.tabs.map(t => workspace.tabs.find(old => old.id === t.id) ?? t) }
        for (const path of editorSessions.keys()) if (!paths.has(path)) editorSessions.delete(path)
        queueSnapshot()
      } else {
        const tab = next.tabs.find(t => t.id === next.active_tab_id)
        const disk = tab?.type === 'note' ? await getNote(tab.path) : null
        if (generation !== workspaceGeneration || requestToken !== noteRequestToken) return
        await commitWorkspace(next, disk)
      }
    }
  }

  async function flushEditorUploads() {
    if (!mounted) return
    const uploads = notesWorkspace?.flushPendingUploads?.()
    if (uploads) await uploads
  }

  async function flushWorkspace() {
    try {
      await flushEditorUploads()
      await flushPendingSave()
      await flushEditorUploads()
      await flushPendingSave()
    } catch (error) {
      if (error && typeof error === 'object') workspaceFlushFailures.add(error)
      throw error
    }
  }

  async function runGitSync(baseName) {
    if (!mounted || gitBusyBase !== '') return

    gitBusyBase = baseName
    gitActionErrors = { ...gitActionErrors, [baseName]: '' }

    try {
      await flushWorkspace()
      if (!mounted) return
      await syncGit(baseName)
      await refreshGitStatuses()
    } catch (error) {
      const flushError = Boolean(error && typeof error === 'object' && workspaceFlushFailures.has(error))
      if (flushError && saveStatus !== 'error') showSaveError(error)
      if (mounted) {
        gitActionErrors = {
          ...gitActionErrors,
          [baseName]: errorMessage(error, flushError
            ? 'Не удалось сохранить рабочую область перед Git-синхронизацией'
            : 'Не удалось запустить Git-синхронизацию'),
        }
      }
    } finally {
      if (gitBusyBase === baseName) gitBusyBase = ''
    }
  }

  async function resumeGitSync() {
    const baseName = config?.current_base
    if (!mounted || !baseName || gitBusyBase !== '') return

    gitBusyBase = baseName
    gitActionErrors = { ...gitActionErrors, [baseName]: '' }
    let flushComplete = false

    try {
      await flushWorkspace()
      flushComplete = true
      if (!mounted || config?.current_base !== baseName) return
      await resumeGit(baseName)
      if (!mounted || config?.current_base !== baseName) return
      await refreshGitStatuses()
    } catch (error) {
      if (!mounted || config?.current_base !== baseName) return
      if (!flushComplete && saveStatus !== 'error') showSaveError(error)
      gitActionErrors = {
        ...gitActionErrors,
        [baseName]: errorMessage(error, flushComplete
          ? 'Не удалось возобновить Git-синхронизацию'
          : 'Не удалось сохранить рабочую область перед возобновлением Git-синхронизации'),
      }
    } finally {
      if (gitBusyBase === baseName) gitBusyBase = ''
    }
  }

  function affectsActiveNote(id) {
    const activeId = activeNote?.id
    return activeId === id || activeId?.startsWith(`${id}/`)
  }

  async function mutateNode(id, newName = null) {
    const generation = workspaceGeneration
    const requestToken = ++noteRequestToken
    const transition = beginTransition()
    try {
      const affected = affectsActiveNote(id)
      if (affected) await flushWorkspace()
      if (!mounted || generation !== workspaceGeneration || requestToken !== noteRequestToken) return
      capturePosition()
      const result = newName === null ? await deleteNote(id) : await renameNote(id, newName)
      if (!mounted || generation !== workspaceGeneration || requestToken !== noteRequestToken) return
      const target = id.includes('/') ? id.slice(0, id.lastIndexOf('/') + 1) + newName : newName
      const previous = workspace
      const next = newName === null ? removeTabs(workspace, id) : renameTabs(workspace, id, result?.id ?? target)
      for (const tab of previous.tabs) {
        if (tab.type !== 'note' || !(tab.path === id || tab.path.startsWith(id + '/'))) continue
        const cached = editorSessions.get(tab.path)
        if (newName !== null && cached) editorSessions.set((result?.id ?? target) + tab.path.slice(id.length), cached)
      }
      if (affected) {
        const tab = next.tabs.find(t => t.id === next.active_tab_id)
        const disk = tab?.type === 'note' ? await getNote(tab.path) : null
        if (!mounted || generation !== workspaceGeneration || requestToken !== noteRequestToken) return
        await commitWorkspace(next, disk)
      } else { workspace = next; queueSnapshot(); for (const tab of previous.tabs) if (!next.tabs.some(t => t.path === tab.path)) editorSessions.delete(tab.path) }
      return result
    } finally { endTransition(transition) }
  }

  function renameNode(id, newName) { return mutateNode(id, newName) }
  function deleteNode(id) { return mutateNode(id) }

  async function saveNow() {
    if (!activeNote || staleNote || stalePending) return
    dirty = true
    transitionError = ''
    try {
      await flushPendingSave()
    } catch (error) {
      showSaveError(error)
    }
  }

  async function openSearch() {
    const generation = workspaceGeneration
    const requestToken = ++noteRequestToken
    const transition = beginTransition()
    searchError = ''
    try {
      await flushWorkspace()
      if (mounted && generation === workspaceGeneration && requestToken === noteRequestToken && !conflictWorkspaceActive) await commitWorkspace(searchTab(workspace))
    } catch (error) { if (generation === workspaceGeneration && requestToken === noteRequestToken) showSaveError(error) }
    finally { endTransition(transition) }
  }

  async function openSearchResult(item, query, scope) {
    const token = ++noteRequestToken
    const base = workspaceGeneration
    const transition = beginTransition()
    searchError = ''
    try {
      await flushWorkspace()
      const result = await locateSearchResult({ q: query, scope, id: item.id })
      if (!mounted || token !== noteRequestToken || base !== workspaceGeneration || !searching || conflictWorkspaceActive) return
      if (result.id !== item.id) throw new Error('Результат поиска изменился')
      sourceRangeToEditor(result.content, result.first_match)
      await commitWorkspace(openNoteTab(workspace, result.id, {fromSearch:true}), result)
      endTransition(transition)
      await tick()
      await notesWorkspace?.selectSearchMatch?.(result.content, result.first_match)
    } catch (error) { if (mounted) searchError = errorMessage(error, 'Не удалось открыть результат') }
    finally { endTransition(transition) }
  }

  async function openSettings(section = 'bases') {
    settingsSection = typeof section === 'string' ? section : 'bases'
    const transition = beginTransition()
    try {
      await openSettingsSafely({
        flush: async () => { await flushWorkspace(); capturePosition(); queueSnapshot(); await writer?.flush().catch(() => {}) },
        open: () => {
          if (mounted) screen = 'settings'
        },
      })
    } catch (error) {
      showSaveError(error)
    } finally {
      endTransition(transition)
    }
  }

  async function openBase(name) {
    const preserveConflictDraft = conflictWorkspaceActive
    await switchBaseSafely({
      name,
      flush: async () => { if (!conflictWorkspaceActive) await flushWorkspace(); capturePosition(); queueSnapshot(); await writer?.flush().catch(() => {}); baseSessions.set(basePath, {workspace,editorSessions,activeNote,noteRevision,markdownContent,dirty,staleNote}) },
      switchRequest: switchBase,
      commit: (savedConfig) => {
        if (!mounted) return
        if (preserveConflictDraft) retainConflictDraft(config?.current_base)
        acceptedGitOperation = null
        gitStatuses = []
        applyConfig(savedConfig)
        screen = 'editor'
      },
    })
  }

  function retainConflictDraft(baseName) {
    if (!baseName || !activeNote || !dirty) return
    conflictDrafts.set(baseName, {
      activeNote,
      noteRevision,
      markdownContent,
      staleNote,
    })
  }

  function restoreConflictDraft(baseName) {
    const draft = conflictDrafts.get(baseName)
    if (!draft) return
    conflictDrafts.delete(baseName)
    activeNote = draft.activeNote
    noteRevision = draft.noteRevision
    ignoreNextChange = true
    markdownContent = draft.markdownContent
    dirty = true
    staleNote = draft.staleNote
    saveStatus = 'idle'
    transitionError = ''
  }

  async function acceptGitOperation(_action, operation) {
    if (!operation?.operation_id || !config?.current_base) return
    acceptedGitOperation = { base: config.current_base, operationId: operation.operation_id }
    await refreshGitStatuses()
  }

  $effect(() => {
    const currentContent = markdownContent
    const currentNote = activeNote

    if (ignoreNextChange) {
      ignoreNextChange = false
      return
    }

    if (currentNote && !staleNote && !stalePending) {
      dirty = true
      clearSaveTimer()
      saveTimer = setTimeout(() => {
        saveTimer = null
        if (screen !== 'editor' || conflictWorkspaceActive) return
        void persistCurrentNote().catch(showSaveError)
      }, 2000)
    }
  })

  onMount(() => {
    mounted = true
    gitPoller = createGitStatusPoller({
      load: getGitStatus,
      onStatuses: applyGitStatuses,
      onError: (error) => {
        gitPollError = error ? errorMessage(error, 'Не удалось получить статус Git') : ''
      },
    })
    preferencesRequest = getWorkspacePreferences().then(value => { if (value) preferences = value }).catch(() => {})
    const pagehide = () => { pageLeaving = true; capturePosition(); queueSnapshot() }
    window.addEventListener('pagehide', pagehide)
    void loadApplication()

    return () => {
      window.removeEventListener('pagehide', pagehide)
      clearTimeout(positionTimer)
      clearTimeout(warningTimer)
      mounted = false
      loadToken += 1
      noteRequestToken += 1
      resetTransitionState()
      clearSaveTimer()
      clearStatusTimer()
      gitPoller?.stop()
      gitPoller = null
      gitPolling = false
    }
  })
</script>

<div class="min-h-screen w-full">
  {#if workspaceError}
    <div role="alert" class="fixed z-50 top-2 right-2 max-w-lg rounded border border-amber-400 bg-amber-50 p-3 text-sm">{workspaceError} <button type="button" class="underline" onclick={retryWorkspace}>Повторить</button></div>
  {/if}
  {#if warning}
    <div role="status" class="fixed z-50 right-4 bottom-10 max-w-md rounded-lg bg-slate-800 p-4 text-sm text-white shadow-lg">Открыто много заметок — это может увеличить расход памяти и замедлить работу. Порог предупреждения можно изменить в <button type="button" class="underline" onclick={() => openSettings('workspace')}>настройках</button>.</div>
  {/if}
  {#if screen === 'loading'}
    <main role="status" class="flex min-h-screen flex-col items-center justify-center gap-4 bg-slate-100 text-slate-700">
      <svg class="h-8 w-8 animate-spin text-blue-600" viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
        <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.37 0 0 5.37 0 12h4z"></path>
      </svg>
      <h1 class="text-lg font-semibold">Загрузка настроек...</h1>
    </main>
  {:else if screen === 'error'}
    <main class="flex min-h-screen flex-col items-center justify-center gap-5 bg-slate-100 px-6 text-center">
      <p role="alert" class="max-w-xl rounded-lg border border-red-200 bg-red-50 px-5 py-4 text-red-700">
        {loadError}
      </p>
      <button
        type="button"
        onclick={loadApplication}
        class="rounded-lg bg-blue-600 px-5 py-2.5 text-sm font-semibold text-white shadow-sm transition hover:bg-blue-700 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-2"
      >
        Повторить
      </button>
    </main>
  {:else if screen === 'setup'}
    <SetupWizard {config} onComplete={finishSetup} />
  {:else if screen === 'editor' || screen === 'search'}
    {#if conflictWorkspaceActive}
      <GitConflictWorkspace
        base={currentBase}
        status={activeGitStatus}
        bases={config?.bases ?? []}
        busy={transitioning || gitBusyBase === config?.current_base}
        onSwitchBase={openBase}
        onOperationAccepted={acceptGitOperation}
      />
    {:else}
      <NotesWorkspace
        visible={screen === 'editor'}
        {workspace}
        {editorSessions}
        onPositionChange={positionChanged}
        onActivateTab={selectTab}
        onCloseTab={closeWorkspaceTab}
        onPinTab={pinWorkspaceTab}
        onOpenNewTab={(node) => loadNote(node, {newTab:true})}
        onRefreshTree={reconcileTabs}
        {searching}
        bind:this={notesWorkspace}
        {activeNote}
        bind:content={markdownContent}
        {saveStatus}
        {basePath}
        gitBase={currentBase}
        gitStatus={activeGitStatus}
        gitSyncBusy={gitBusyBase !== ''}
        gitSyncError={gitActionErrors[config?.current_base] || ''}
        transitioning={transitioning || workspaceLoading}
        error={transitionError}
        onSelectNote={loadNote}
        onRenameNote={renameNode}
        onDeleteNote={deleteNode}
        onSave={saveNow}
        onOpenSearch={openSearch}
        onOpenSettings={openSettings}
        onGitSync={runGitSync}
        onResumeGit={resumeGitSync}
      >
        {#snippet searchPanel()}
          {#key basePath}
            <SearchWorkspace active={searching && screen === 'editor'} embedded={true} initialState={workspace.search} onStateChange={searchChanged} baseName={currentBase?.name ?? ''} busy={transitioning} error={searchError} onSelect={openSearchResult} />
          {/key}
        {/snippet}
      </NotesWorkspace>
    {/if}
  {:else if screen === 'settings'}
    <SettingsWorkspace
      {config}
      initialSection={settingsSection}
      onWorkspacePreferencesChange={(value) => preferences = value}
      gitStatuses={gitStatuses}
      {gitPollError}
      {gitBusyBase}
      {gitActionErrors}
      onConfigChange={applyConfig}
      onSwitch={openBase}
      onBack={() => screen = 'editor'}
      onGitSync={runGitSync}
      onGitRefresh={refreshGitStatuses}
    />
  {/if}


</div>

{#if screen === 'editor' && !conflictWorkspaceActive}
  <StaleNoteDialog
    stale={staleNote}
    busy={saveStatus === 'saving'}
    onLoadDisk={loadStaleDisk}
    onOverwrite={saveStaleNote}
    onManualMerge={saveStaleNote}
  />
{/if}
