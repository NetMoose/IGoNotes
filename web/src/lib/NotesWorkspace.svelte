<script>
  import { tick } from 'svelte';
  import TabBar from './TabBar.svelte';
  import Sidebar from './Sidebar.svelte';
  import Editor from './Editor.svelte';
  import GitStatusIndicator from './git/GitStatusIndicator.svelte';
  import GitPausedAlert from './git/GitPausedAlert.svelte';

  let {
    activeNote,
    workspace = null,
    editorSessions,
    onPositionChange,
    onActivateTab,
    onCloseTab,
    onPinTab,
    onOpenNewTab,
    onRefreshTree,
    searching = false,
    searchPanel,
    visible = true,
    content = $bindable(''),
    saveStatus = 'idle',
    basePath = '',
    gitBase = null,
    gitStatus = null,
    gitSyncBusy = false,
    gitSyncError = '',
    onGitSync,
    onResumeGit,
    error = '',
    transitioning = false,
    onSelectNote,
    onRenameNote,
    onDeleteNote,
    onSave,
    onOpenSettings,
    onOpenSearch,
  } = $props();

  let editor = $state();
  let sidebar = $state();
  let gitControlsBusy = $derived(transitioning || gitSyncBusy);

  export function flushPendingUploads() {
    return editor?.flushPendingUploads?.();
  }

  export function captureSession() { return editor?.captureSession?.(); }

  export function rememberSearchPosition() { editor?.rememberSearchPosition?.(); }

  export function restoreSearchPosition() { editor?.restoreSearchPosition?.(); }

  export function focusSearch() { sidebar?.focusSearch?.(); }

  export async function selectSearchMatch(source, range) {
    await tick();
    await sidebar?.revealNote?.(activeNote?.id, true);
    return editor?.selectSearchMatch?.(source, range);
  }

  $effect(() => {
    const id = activeNote?.id;
    if (visible && id) void sidebar?.revealNote?.(id);
  });

  export function refreshTree() {
    return sidebar?.refreshTree?.();
  }

  function runAfterUploads(callback, ...args) {
    const uploads = flushPendingUploads();
    if (!uploads) return callback(...args);
    return Promise.resolve(uploads).then(() => callback(...args));
  }
</script>

<div
  hidden={!visible}
  style:display={visible ? undefined : 'none'}
  inert={transitioning || !visible}
  aria-busy={transitioning ? 'true' : 'false'}
  class="flex flex-col h-screen w-full bg-white text-gray-800 font-sans overflow-hidden"
>
  <div class="flex-1 flex overflow-hidden">
    <Sidebar
      bind:this={sidebar}
      openedNoteId={searching ? null : activeNote?.id ?? null}
      onSelect={(...args) => runAfterUploads(onSelectNote, ...args)}
      {onOpenNewTab}
      onRefresh={onRefreshTree}
      onRename={onRenameNote}
      onDelete={onDeleteNote}
      {onOpenSearch}
      onOpenSettings={(...args) => runAfterUploads(onOpenSettings, ...args)}
      settingsDisabled={saveStatus === 'saving'}
    />

    <main class="flex-1 flex flex-col h-full overflow-hidden min-w-0">
      {#if workspace}<TabBar {workspace} onActivate={onActivateTab} onClose={onCloseTab} onPin={onPinTab} />{/if}
      {#if !searching}
      <header class="bg-white border-b border-gray-200 px-4 py-2 flex items-center justify-between shrink-0 min-h-14">
        <div class="min-w-0">
          <div class="font-semibold text-gray-800 truncate">
            {activeNote ? activeNote.name : 'Выберите заметку'}
          </div>
          {#if activeNote}
            <div aria-label="Путь открытой заметки" class="text-xs text-gray-500 truncate" title={activeNote.id}>
              {activeNote.id}
            </div>
          {/if}
          {#if error}
            <p role="alert" class="text-xs text-red-600 truncate">{error}</p>
          {/if}
        </div>
        <div class="flex gap-3 items-center shrink-0">
          {#if saveStatus === 'saving'}
            <span class="text-sm text-blue-500 font-medium flex items-center gap-1">
              <svg class="animate-spin h-4 w-4" viewBox="0 0 24 24" fill="none" aria-hidden="true"><circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle><path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path></svg>
              Сохранение...
            </span>
          {:else if saveStatus === 'saved'}
            <span class="text-sm text-green-600 font-medium flex items-center gap-1">
              <svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path></svg>
              Сохранено
            </span>
          {:else if saveStatus === 'error'}
            <span class="text-sm text-red-500 font-medium">Ошибка сохранения</span>
          {/if}

          <button
            type="button"
            onclick={(...args) => runAfterUploads(onSave, ...args)}
            disabled={!activeNote || saveStatus === 'saving'}
            class="px-4 py-1.5 bg-blue-600 text-white font-medium text-sm rounded-md hover:bg-blue-700 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-600 disabled:opacity-50 transition-colors shadow-sm cursor-pointer"
          >
            Сохранить
          </button>
        </div>
      </header>

      {/if}
      <GitPausedAlert status={gitStatus} busy={gitControlsBusy} error={gitSyncError} onResume={onResumeGit} onOpenSettings={(...args) => runAfterUploads(onOpenSettings, ...args)} />

      <div id="workspace-tab-panel" role="tabpanel" aria-labelledby={workspace ? `workspace-tab-${workspace.active_tab_id}` : undefined} class="flex-1 overflow-hidden">
        {#if workspace?.tabs.some(tab => tab.type === 'search')}
          <div hidden={!searching} inert={!searching} style:display={searching ? undefined : 'none'} class="h-full">{#if searchPanel}{@render searchPanel()}{/if}</div>
        {/if}
        {#if !searching && activeNote}
          <Editor bind:this={editor} noteId={activeNote.id} bind:content sessions={editorSessions} position={workspace?.tabs.find(tab => tab.id === workspace.active_tab_id)?.position} {onPositionChange} {visible} />
        {:else if !searching}
          <div class="h-full flex items-center justify-center text-gray-400 bg-gray-50">
            Выберите файл в меню слева
          </div>
        {/if}
      </div>
    </main>
  </div>

  <footer class="bg-gray-100 border-t border-gray-200 px-3 py-1 min-h-6 shrink-0 flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
    <span class="text-[11px] text-gray-500 font-mono flex flex-1 min-w-0 truncate items-center gap-1" title="Текущая база заметок">
      {#if basePath}
        <svg class="h-3 w-3 shrink-0" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3 7v10a2 2 0 002 2h14a2 2 0 002-2V9a2 2 0 00-2-2h-6l-2-2H5a2 2 0 00-2 2z"></path></svg>
        {basePath}
      {:else}
        Загрузка информации о базе...
      {/if}
    </span>
    {#if gitBase}
      <GitStatusIndicator base={gitBase} status={gitStatus} busy={gitControlsBusy} error={gitSyncError} onSync={onGitSync} />
    {/if}
  </footer>
</div>
