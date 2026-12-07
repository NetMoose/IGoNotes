import { render, screen, waitFor, within } from '@testing-library/svelte'
import userEvent from '@testing-library/user-event'
import { tick } from 'svelte'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('./Editor.svelte', async () => ({
  default: (await import('../test/EditorStub.svelte')).default,
}))

vi.mock('./api.js', async (importOriginal) => {
  const actual = await importOriginal()
  return {
    ...actual,
    getNotes: vi.fn(),
    syncNotes: vi.fn(),
    createNote: vi.fn(),
    renameNote: vi.fn(),
    deleteNote: vi.fn(),
  }
})

import {
  ApiError,
  createNote,
  deleteNote,
  getNotes,
  renameNote,
  syncNotes,
} from './api.js'
import NotesWorkspace from './NotesWorkspace.svelte'
import { setEditorFlush } from '../test/EditorStub.svelte'
import NotesWorkspaceHost from '../test/NotesWorkspaceHost.svelte'

function deferred() {
  let resolve
  let reject
  const promise = new Promise((resolvePromise, rejectPromise) => {
    resolve = resolvePromise
    reject = rejectPromise
  })
  return { promise, resolve, reject }
}

function fileNode(name) {
  return {
    id: `topic/${name}`,
    name,
    type: 'file',
    parent_id: 'topic',
  }
}

function workspaceProps(overrides = {}) {
  return {
    activeNote: null,
    content: '',
    saveStatus: 'idle',
    basePath: '/notes/work',
    error: '',
    onSelectNote: vi.fn(),
    onRenameNote: vi.fn(),
    onDeleteNote: vi.fn(),
    onSave: vi.fn(),
    onOpenSettings: vi.fn(),
    ...overrides,
  }
}

async function renderWorkspace(overrides = {}) {
  const props = workspaceProps(overrides)
  const result = render(NotesWorkspace, props)
  await waitFor(() => expect(getNotes).toHaveBeenCalledOnce())
  return { props, ...result }
}

describe('NotesWorkspace', () => {
  const paused = {
    base: 'work', state: 'paused', ahead: 0, behind: 0, consecutive_failures: 5, changed_paths: [],
    repository_path: '/notes/work', operation_id: 'persisted-pause-1', stage: 'push',
    last_attempt: '2026-09-30T12:34:56Z', last_success: '2026-09-29T10:00:00Z',
    remote_oid: '0123456789abcdef0123456789abcdef0123456789',
    error: { code: 'git_network', message: 'Сервер недоступен' },
  }

  it('places pause recovery between header and editor, resumes directly and waits for uploads before settings', async () => {
    const upload = deferred()
    const flush = vi.fn(() => upload.promise)
    setEditorFlush(flush)
    const onResumeGit = vi.fn()
    const { props, container } = await renderWorkspace({ activeNote: fileNode('current.md'), gitStatus: paused, onResumeGit })
    const alert = screen.getByRole('alert', { name: 'Git-синхронизация приостановлена' })
    expect(within(alert).getByText('Последовательных ошибок: 5.', { exact: true })).toBeVisible()
    expect(container.querySelector('main').children[1]).toBe(alert)
    await userEvent.setup().click(screen.getByRole('button', { name: 'Повторить и возобновить' }))
    expect(onResumeGit).toHaveBeenCalledOnce()
    expect(flush).not.toHaveBeenCalled()
    await userEvent.setup().click(screen.getByRole('button', { name: 'Открыть настройки Git' }))
    expect(props.onOpenSettings).not.toHaveBeenCalled()
    upload.resolve()
    await waitFor(() => expect(props.onOpenSettings).toHaveBeenCalledOnce())
  })

  it.each([{ transitioning: true }, { gitSyncBusy: true }])('shares busy state across indicator and recovery: %j', async (busy) => {
    await renderWorkspace({ ...busy, gitBase: { name: 'work', git_url: 'https://example.test/notes.git' }, gitStatus: paused })
    expect(screen.getByRole('button', { name: 'Повторить и возобновить' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Открыть настройки Git' })).toBeDisabled()
    screen.getByRole('button', { name: /Открыть детали Git:/ }).click()
    await tick()
    expect(screen.getByRole('button', { name: 'Синхронизировать Git' })).toBeDisabled()
  })

  it.each([null, 'ready', 'syncing', 'error', 'conflict', 'needs_reconnect', 'initializing', 'unconfigured'])('has no pause alert or recovery actions for nonpaused status %j', async (state) => {
    await renderWorkspace({ gitStatus: state === null ? null : { ...paused, state } })
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Git-синхронизация приостановлена' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Повторить и возобновить' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Открыть настройки Git' })).not.toBeInTheDocument()
  })
  beforeEach(() => {
    setEditorFlush()
    vi.mocked(getNotes).mockReset().mockResolvedValue([])
    vi.mocked(syncNotes).mockReset().mockResolvedValue(null)
    vi.mocked(createNote).mockReset()
    vi.mocked(renameNote).mockReset()
    vi.mocked(deleteNote).mockReset().mockResolvedValue(null)
  })

  it('shows the empty workspace, base path, and available settings action', async () => {
    const user = userEvent.setup()
    const { props, container } = await renderWorkspace()

    expect(screen.getByText('Выберите заметку')).toBeVisible()
    const basePath = screen.getByTitle('Текущая база заметок')
    expect(basePath).toHaveTextContent('/notes/work')
    expect(screen.queryByRole('button', { name: /Открыть детали Git:/ })).not.toBeInTheDocument()
    const settings = within(screen.getByRole('complementary')).getByRole('button', { name: 'Открыть настройки' })
    expect(settings.parentElement.lastElementChild).toBe(settings)
    expect(within(container.querySelector('main header')).queryByRole('button', { name: 'Открыть настройки' })).not.toBeInTheDocument()
    expect(settings).toHaveAttribute('title', 'Настройки')
    expect(settings).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Сохранить' })).toBeDisabled()

    await user.click(settings)

    expect(props.onOpenSettings).toHaveBeenCalledOnce()
  })

  it('renders a wrapping footer and forwards Git sync from its details', async () => {
    const user = userEvent.setup()
    const onGitSync = vi.fn()
    await renderWorkspace({
      gitBase: {
        name: 'work',
        git_url: 'https://example.test/notes.git',
        git_branch: 'main',
      },
      gitStatus: { base: 'work', state: 'ready', ahead: 0 },
      onGitSync,
    })

    const basePath = screen.getByTitle('Текущая база заметок')
    const footer = basePath.closest('footer')
    expect(footer).toHaveClass(
      'min-h-6',
      'shrink-0',
      'flex',
      'flex-wrap',
      'items-center',
      'justify-between',
      'gap-x-3',
      'gap-y-1',
    )
    expect(footer).not.toHaveClass('h-6')
    expect(basePath).toHaveClass('flex-1', 'min-w-0', 'truncate')

    await user.click(screen.getByRole('button', { name: 'Открыть детали Git: Синхронизировано' }))
    await user.click(screen.getByRole('button', { name: 'Синхронизировать Git' }))

    expect(onGitSync).toHaveBeenCalledOnce()
    expect(onGitSync).toHaveBeenCalledWith('work')
  })

  it('syncs Git without waiting for pending editor uploads', async () => {
    const user = userEvent.setup()
    const upload = deferred()
    const flush = vi.fn(() => upload.promise)
    const onGitSync = vi.fn()
    let uploadSettled = false
    upload.promise.then(() => {
      uploadSettled = true
    })
    setEditorFlush(flush)

    try {
      const { props } = await renderWorkspace({
        activeNote: fileNode('current.md'),
        content: '# Current',
        gitBase: {
          name: 'work',
          git_url: 'https://example.test/notes.git',
          git_branch: 'main',
        },
        gitStatus: { base: 'work', state: 'ready', ahead: 0 },
        onGitSync,
      })

      expect(screen.getByLabelText('Markdown')).toHaveValue('# Current')
      await user.click(screen.getByRole('button', { name: 'Открыть детали Git: Синхронизировано' }))
      await user.click(screen.getByRole('button', { name: 'Синхронизировать Git' }))

      expect(onGitSync).toHaveBeenCalledOnce()
      expect(onGitSync).toHaveBeenCalledWith('work')
      expect(flush).not.toHaveBeenCalled()
      expect(props.onSave).not.toHaveBeenCalled()
      expect(uploadSettled).toBe(false)
    } finally {
      upload.resolve()
    }
  })

  it.each([
    ['a conflict', { state: 'conflict' }, false, ''],
    ['a busy sync', { state: 'ready' }, true, ''],
    ['a sync error', { state: 'ready' }, false, 'Не удалось синхронизировать Git'],
  ])('shows Git details for %s with its safe sync state', async (_name, gitStatus, gitSyncBusy, gitSyncError) => {
    const user = userEvent.setup()
    await renderWorkspace({
      gitBase: {
        name: 'work',
        git_url: 'https://example.test/notes.git',
        git_branch: 'main',
      },
      gitStatus,
      gitSyncBusy,
      gitSyncError,
    })

    await user.click(screen.getByRole('button', { name: /Открыть детали Git:/ }))
    const sync = screen.getByRole('button', { name: 'Синхронизировать Git' })

    if (gitStatus.state === 'conflict' || gitSyncBusy) {
      expect(sync).toBeDisabled()
    } else {
      expect(sync).toBeEnabled()
    }
    if (gitSyncError) {
      expect(screen.getByRole('alert')).toHaveTextContent(gitSyncError)
    }
  })

  it('exposes explicit names and decorative SVGs for icon-only controls', async () => {
    const user = userEvent.setup()
    vi.mocked(getNotes).mockResolvedValue([fileNode('note.md')])
    await renderWorkspace()
    const controls = [
      ['Открыть настройки', 'Открыть настройки'],
      ['Обновить дерево (Синхронизировать с диском)', 'Обновить дерево (Синхронизировать с диском)'],
      ['Создать новую заметку', 'Создать новую заметку'],
      ['Создать новую папку', 'Создать новую папку'],
      ['Переименовать выбранное', 'Переименовать выбранное'],
      ['Удалить выбранное', 'Удалить выбранное'],
    ]

    for (const [name, label] of controls) {
      const button = screen.getByRole('button', { name })
      expect(button).toHaveAttribute('aria-label', label)
      expect(button.querySelector('svg')).toHaveAttribute('aria-hidden', 'true')
    }

    await user.click(screen.getByRole('button', { name: 'note.md' }))
    for (const icon of document.querySelectorAll('aside svg')) {
      expect(icon).toHaveAttribute('aria-hidden', 'true')
    }
  })

  it('gives every real Sidebar button an explicit keyboard focus outline', async () => {
    const user = userEvent.setup()
    vi.mocked(getNotes).mockResolvedValue([fileNode('note.md')])
    const { container } = await renderWorkspace()
    const sidebar = container.querySelector('aside')
    const expectedClasses = [
      'focus-visible:outline-2',
      'focus-visible:outline-offset-2',
      'focus-visible:outline-blue-600',
    ]

    for (const button of within(sidebar).getAllByRole('button')) {
      expect(button).toHaveClass(...expectedClasses)
    }

    await user.click(within(sidebar).getByRole('button', { name: 'note.md' }))
    for (const button of within(sidebar).getAllByRole('button')) {
      expect(button).toHaveClass(...expectedClasses)
    }
  })

  it('locks the workspace while a transition is pending', async () => {
    const { container, props, rerender } = await renderWorkspace({ transitioning: true })
    const root = container.firstElementChild

    expect(root).toHaveProperty('inert', true)
    expect(root).toHaveAttribute('aria-busy', 'true')

    await rerender({ ...props, transitioning: false })

    expect(root).toHaveProperty('inert', false)
    expect(root).toHaveAttribute('aria-busy', 'false')
  })

  it('forwards a selected file from the real sidebar', async () => {
    const user = userEvent.setup()
    const note = {
      id: 'topic/note.md',
      name: 'note.md',
      type: 'file',
      parent_id: 'topic',
    }
    vi.mocked(getNotes).mockResolvedValue([note])
    const { props } = await renderWorkspace()

    await user.click(screen.getByRole('button', { name: 'note.md' }))

    expect(props.onSelectNote).toHaveBeenCalledOnce()
    expect(props.onSelectNote).toHaveBeenCalledWith(note)
  })

  it('waits for editor uploads before forwarding a selected file', async () => {
    const user = userEvent.setup()
    const request = deferred()
    const flush = vi.fn(() => request.promise)
    const note = fileNode('next.md')
    setEditorFlush(flush)
    vi.mocked(getNotes).mockResolvedValue([note])
    const { props } = await renderWorkspace({
      activeNote: fileNode('current.md'),
      content: '# Current',
    })

    await user.click(screen.getByRole('button', { name: 'next.md' }))

    expect(flush).toHaveBeenCalledOnce()
    expect(props.onSelectNote).not.toHaveBeenCalled()

    request.resolve()

    await waitFor(() => expect(props.onSelectNote).toHaveBeenCalledOnce())
    expect(props.onSelectNote).toHaveBeenCalledWith(note)
  })

  it('exposes editor upload flushing through the workspace instance', async () => {
    const request = deferred()
    const flush = vi.fn(() => request.promise)
    setEditorFlush(flush)
    const { component } = await renderWorkspace({
      activeNote: fileNode('current.md'),
      content: '# Current',
    })

    const pending = component.flushPendingUploads()

    expect(flush).toHaveBeenCalledOnce()
    expect(pending).toBe(request.promise)
    request.resolve()
    await pending
  })

  it('waits for editor uploads before opening settings', async () => {
    const user = userEvent.setup()
    const request = deferred()
    const flush = vi.fn(() => request.promise)
    setEditorFlush(flush)
    const { props } = await renderWorkspace({
      activeNote: fileNode('current.md'),
      content: '# Current',
    })

    await user.click(screen.getByRole('button', { name: 'Открыть настройки' }))

    expect(flush).toHaveBeenCalledOnce()
    expect(props.onOpenSettings).not.toHaveBeenCalled()

    request.resolve()

    await waitFor(() => expect(props.onOpenSettings).toHaveBeenCalledOnce())
  })

  it('keeps settings and save synchronous without pending uploads', async () => {
    const { props } = await renderWorkspace({
      activeNote: fileNode('current.md'),
      content: '# Current',
    })

    screen.getByRole('button', { name: 'Открыть настройки' }).click()
    screen.getByRole('button', { name: 'Сохранить' }).click()

    expect(props.onOpenSettings).toHaveBeenCalledOnce()
    expect(props.onSave).toHaveBeenCalledOnce()
  })

  it('forwards and awaits deletion instead of owning the API request', async () => {
    const user = userEvent.setup()
    const request = deferred()
    const note = {
      id: 'topic/note.md',
      name: 'note.md',
      type: 'file',
      parent_id: 'topic',
    }
    vi.mocked(getNotes).mockResolvedValue([note])
    const { props } = await renderWorkspace({ onDeleteNote: vi.fn(() => request.promise) })
    await user.click(screen.getByRole('button', { name: 'note.md' }))
    await user.click(screen.getByRole('button', { name: 'Удалить выбранное' }))
    const dialog = screen.getByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Удалить' }))

    expect(props.onDeleteNote).toHaveBeenCalledOnce()
    expect(props.onDeleteNote).toHaveBeenCalledWith(note.id)
    expect(deleteNote).not.toHaveBeenCalled()
    expect(within(dialog).getByRole('button', { name: 'Удалить' })).toHaveAttribute('aria-busy', 'true')
    expect(getNotes).toHaveBeenCalledOnce()

    request.resolve(null)
    await request.promise

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    await waitFor(() => expect(getNotes).toHaveBeenCalledTimes(2))
  })

  it('forwards and awaits rename instead of owning the API request', async () => {
    const user = userEvent.setup()
    const request = deferred()
    const note = fileNode('note.md')
    vi.mocked(getNotes).mockResolvedValue([note])
    const { props } = await renderWorkspace({ onRenameNote: vi.fn(() => request.promise) })
    await user.click(screen.getByRole('button', { name: 'note.md' }))
    await user.click(screen.getByRole('button', { name: 'Переименовать выбранное' }))
    const dialog = screen.getByRole('dialog')
    const input = within(dialog).getByRole('textbox')
    await user.clear(input)
    await user.type(input, 'renamed.md')
    await user.click(within(dialog).getByRole('button', { name: 'Сохранить' }))

    expect(props.onRenameNote).toHaveBeenCalledOnce()
    expect(props.onRenameNote).toHaveBeenCalledWith(note.id, 'renamed.md')
    expect(renameNote).not.toHaveBeenCalled()
    expect(within(dialog).getByRole('button', { name: 'Сохранить' })).toHaveAttribute('aria-busy', 'true')
    expect(getNotes).toHaveBeenCalledOnce()

    request.resolve(null)
    await request.promise

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    await waitFor(() => expect(getNotes).toHaveBeenCalledTimes(2))
  })

  it('keeps the newest tree when an older load settles last', async () => {
    const user = userEvent.setup()
    const initialLoad = deferred()
    const oldNote = fileNode('old.md')
    const newNote = fileNode('new.md')
    vi.mocked(getNotes)
      .mockReturnValueOnce(initialLoad.promise)
      .mockResolvedValueOnce([newNote])
    render(NotesWorkspace, workspaceProps())
    await waitFor(() => expect(getNotes).toHaveBeenCalledOnce())

    await user.click(screen.getByTitle('Обновить дерево (Синхронизировать с диском)'))

    expect(syncNotes).toHaveBeenCalledOnce()
    expect(await screen.findByRole('button', { name: 'new.md' })).toBeVisible()
    expect(screen.queryByRole('button', { name: 'old.md' })).not.toBeInTheDocument()

    initialLoad.resolve([oldNote])
    await initialLoad.promise
    await tick()

    expect(screen.getByRole('button', { name: 'new.md' })).toBeVisible()
    expect(screen.queryByRole('button', { name: 'old.md' })).not.toBeInTheDocument()
  })

  it('allows only one pending create and disables its dialog controls', async () => {
    const user = userEvent.setup()
    const request = deferred()
    const unhandled = vi.fn((event) => event.preventDefault())
    vi.mocked(createNote).mockReturnValue(request.promise)
    window.addEventListener('unhandledrejection', unhandled)

    try {
      await renderWorkspace()
      await user.click(screen.getByTitle('Создать новую заметку'))
      const dialog = screen.getByRole('dialog')
      const input = within(dialog).getByRole('textbox')
      const confirm = within(dialog).getByRole('button', { name: 'Создать' })
      await user.type(input, 'new.md')

      await user.dblClick(confirm)

      expect(createNote).toHaveBeenCalledOnce()
      expect(input).toBeDisabled()
      expect(confirm).toBeDisabled()
      expect(confirm).toHaveAttribute('aria-busy', 'true')
      await user.keyboard('{Enter}')
      expect(createNote).toHaveBeenCalledOnce()

      request.resolve(null)
      await request.promise
      await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
      expect(unhandled).not.toHaveBeenCalled()
    } finally {
      request.resolve(null)
      window.removeEventListener('unhandledrejection', unhandled)
    }
  })

  it('shows a rename failure inside the dialog and enables retry', async () => {
    const user = userEvent.setup()
    const note = fileNode('note.md')
    vi.mocked(getNotes).mockResolvedValue([note])
    const onRenameNote = vi.fn().mockRejectedValue(new ApiError({ message: 'Не удалось переименовать' }))
    await renderWorkspace({ onRenameNote })
    await user.click(screen.getByRole('button', { name: 'note.md' }))
    await user.click(screen.getByTitle('Переименовать выбранное'))
    const dialog = screen.getByRole('dialog')
    const input = within(dialog).getByRole('textbox')
    await user.clear(input)
    await user.type(input, 'renamed.md')

    await user.click(within(dialog).getByRole('button', { name: 'Сохранить' }))

    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Не удалось переименовать')
    expect(onRenameNote).toHaveBeenCalledWith(note.id, 'renamed.md')
    expect(renameNote).not.toHaveBeenCalled()
    expect(input).toBeEnabled()
    expect(within(dialog).getByRole('button', { name: 'Сохранить' })).toBeEnabled()
    expect(within(dialog).getByRole('button', { name: 'Сохранить' })).toHaveAttribute('aria-busy', 'false')
  })

  it('does not continue a pending deletion after unmount', async () => {
    const user = userEvent.setup()
    const note = fileNode('note.md')
    const request = deferred()
    const unhandled = vi.fn((event) => event.preventDefault())
    vi.mocked(getNotes).mockResolvedValue([note])
    window.addEventListener('unhandledrejection', unhandled)

    try {
      const onDeleteNote = vi.fn(() => request.promise)
      const { unmount } = await renderWorkspace({ onDeleteNote })
      await user.click(screen.getByRole('button', { name: 'note.md' }))
      await user.click(screen.getByTitle('Удалить выбранное'))
      await user.click(screen.getByRole('button', { name: 'Удалить' }))
      expect(onDeleteNote).toHaveBeenCalledOnce()
      expect(deleteNote).not.toHaveBeenCalled()

      unmount()
      request.resolve(null)
      await request.promise
      await tick()

      expect(getNotes).toHaveBeenCalledOnce()
      expect(unhandled).not.toHaveBeenCalled()
    } finally {
      request.resolve(null)
      window.removeEventListener('unhandledrejection', unhandled)
    }
  })

  it.each([
    ['saving', 'Сохранение...'],
    ['saved', 'Сохранено'],
    ['error', 'Ошибка сохранения'],
  ])('shows the %s save status', async (saveStatus, text) => {
    await renderWorkspace({ saveStatus })

    expect(screen.getByText(text)).toBeVisible()
  })

  it('disables settings and save while saving', async () => {
    await renderWorkspace({
      activeNote: { id: 'daily.md', name: 'daily.md' },
      content: '# Daily',
      saveStatus: 'saving',
    })

    expect(screen.getByRole('button', { name: 'Открыть настройки' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Сохранить' })).toBeDisabled()
  })

  it('shows a header error as an alert', async () => {
    await renderWorkspace({ error: 'Не удалось загрузить заметку' })

    expect(screen.getByRole('alert')).toHaveTextContent('Не удалось загрузить заметку')
  })

  it('renders the active note editor with bound content and saves on request', async () => {
    const user = userEvent.setup()
    const { props } = await renderWorkspace({
      activeNote: { id: 'topic/note.md', name: 'Заметка' },
      content: '# Начало',
    })

    expect(screen.getByText('Заметка')).toBeVisible()
    expect(screen.getByLabelText('Markdown')).toHaveValue('# Начало')
    const save = screen.getByRole('button', { name: 'Сохранить' })
    expect(save).toBeEnabled()

    await user.click(save)

    expect(props.onSave).toHaveBeenCalledOnce()
  })

  it('binds editor changes back to parent state', async () => {
    const user = userEvent.setup()
    render(NotesWorkspaceHost)
    await waitFor(() => expect(getNotes).toHaveBeenCalledOnce())

    const editor = screen.getByLabelText('Markdown')
    expect(editor).toHaveValue('# Parent')
    expect(screen.getByLabelText('Parent markdown')).toHaveTextContent('# Parent')

    await user.clear(editor)
    await user.type(editor, '# Updated')

    expect(screen.getByLabelText('Parent markdown')).toHaveTextContent('# Updated')
  })

  it('refreshes only the note tree through the bound workspace path', async () => {
    const user = userEvent.setup()
    render(NotesWorkspaceHost)
    await waitFor(() => expect(getNotes).toHaveBeenCalledOnce())

    await user.click(screen.getByRole('button', { name: 'Refresh note tree' }))

    await waitFor(() => expect(getNotes).toHaveBeenCalledTimes(2))
    expect(syncNotes).not.toHaveBeenCalled()
  })

  it('shows the no-note placeholder only without an active note', async () => {
    const { rerender, props } = await renderWorkspace()

    expect(screen.getByText('Выберите файл в меню слева')).toBeVisible()

    await rerender({
      ...props,
      activeNote: { id: 'topic/note.md', name: 'Активная заметка' },
      content: 'Текст',
    })

    expect(screen.getByText('Активная заметка')).toBeVisible()
    expect(screen.queryByText('Выберите файл в меню слева')).not.toBeInTheDocument()
  })
  it('identifies the open note even when another folder is selected for file actions', async () => {
    const note = { id: 'nested/same.md', name: 'same.md', type: 'file', parent_id: 'nested' }
    getNotes.mockResolvedValue([{ id: 'nested', name: 'nested', type: 'dir', children: [note] },
      { id: 'other', name: 'other', type: 'dir', children: [] }])
    await renderWorkspace({ activeNote: note })
    const current = await screen.findByRole('button', { name: 'same.md', exact: true })
    expect(current).toHaveAttribute('aria-current', 'page')
    await userEvent.setup().click(screen.getByRole('button', { name: 'other', exact: true }))
    expect(current).toHaveAttribute('aria-current', 'page')
    expect(screen.getByLabelText('Путь открытой заметки')).toHaveAttribute('title', note.id)
  })

  it('refreshes a missing tree entry and reveals it without moving keyboard focus', async () => {
    const target = { id: 'new/note.md', name: 'note.md', type: 'file', parent_id: 'new' }
    getNotes.mockResolvedValueOnce([]).mockResolvedValue([{ id: 'new', name: 'new', type: 'dir', children: [target] }])
    const previous = Element.prototype.scrollIntoView
    const scroll = vi.fn()
    Element.prototype.scrollIntoView = scroll
    try {
      const { rerender, props, component } = await renderWorkspace()
      const save = screen.getByRole('button', { name: 'Открыть настройки' })
      save.focus()
      await rerender({ ...props, activeNote: target })
      await component.selectSearchMatch('target', { from: 0, to: 6 })
      const row = await screen.findByRole('button', { name: 'note.md', exact: true })
      await waitFor(() => expect(scroll.mock.contexts).toContain(row))
      expect(save).toHaveFocus()
      expect(row).toHaveAttribute('aria-current', 'page')
      expect(props.onSelectNote).not.toHaveBeenCalled()
    } finally {
      if (previous) Element.prototype.scrollIntoView = previous
      else delete Element.prototype.scrollIntoView
    }
  })

})
