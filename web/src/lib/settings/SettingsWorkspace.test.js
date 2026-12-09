import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../api.js', async (importOriginal) => {
  const actual = await importOriginal()
  return {
    ...actual,
    createBase: vi.fn(),
    getInfo: vi.fn(),
    getWorkspacePreferences: vi.fn().mockResolvedValue({ warning_enabled: true, warning_threshold: 20 }),
    updateBase: vi.fn(),
    forgetBase: vi.fn(),
    getClipperConnections: vi.fn(),
    getClipperImports: vi.fn().mockResolvedValue({ imports: [] }),
    createClipperConnection: vi.fn(),
  }
})

import { ApiError, createBase, forgetBase, getInfo, updateBase, getClipperConnections, createClipperConnection } from '../api.js'
import BaseCard from './BaseCard.svelte'
import SettingsWorkspace from './SettingsWorkspace.svelte'

const config = {
  base_dir: '/notes',
  bases: [
    { name: 'personal', path: '/notes/personal', auto_sync: false },
    { name: 'work', path: '/srv/work', auto_sync: false },
  ],
  current_base: 'personal',
  setup_completed: true,
}

const oneBaseConfig = {
  ...config,
  bases: [config.bases[0]],
}

function deferred() {
  let resolve
  let reject
  const promise = new Promise((resolvePromise, rejectPromise) => {
    resolve = resolvePromise
    reject = rejectPromise
  })
  return { promise, resolve, reject }
}

function renderWorkspace(overrides = {}) {
  const props = {
    config,
    onConfigChange: vi.fn(),
    onSwitch: vi.fn(),
    onBack: vi.fn(),
    ...overrides,
  }
  return { props, ...render(SettingsWorkspace, props) }
}

function baseArticle(name) {
  return screen.getByRole('article', { name: `База ${name}` })
}

describe('BaseCard', () => {
  it('passes only the exact base name to onOpen', async () => {
    const user = userEvent.setup()
    const onOpen = vi.fn()
    render(BaseCard, {
      base: config.bases[1],
      onOpen,
      onEdit: vi.fn(),
      onForget: vi.fn(),
    })

    await user.click(screen.getByRole('button', { name: 'Открыть' }))

    expect(onOpen).toHaveBeenCalledOnce()
    expect(onOpen).toHaveBeenCalledWith('work')
  })

  it('passes the base and exact Forget trigger to onForget', async () => {
    const user = userEvent.setup()
    const onForget = vi.fn()
    render(BaseCard, {
      base: config.bases[1],
      canForget: true,
      onOpen: vi.fn(),
      onEdit: vi.fn(),
      onForget,
    })
    const trigger = screen.getByRole('button', { name: 'Забыть' })

    await user.click(trigger)

    expect(onForget).toHaveBeenCalledOnce()
    expect(onForget).toHaveBeenCalledWith(config.bases[1], trigger)
  })
})

describe('SettingsWorkspace', () => {
  beforeEach(() => {
    vi.mocked(createBase).mockReset()
    vi.mocked(updateBase).mockReset()
    vi.mocked(forgetBase).mockReset()
    vi.mocked(getInfo).mockReset().mockResolvedValue({ app_name: 'IGoNotes', app_version: 'v0.0.1-alpha.99' })
    vi.mocked(getClipperConnections).mockReset().mockResolvedValue({ connections: [] })
    vi.mocked(createClipperConnection).mockReset()
  })

  it('renders the bases tab, paths, current state, and only an eligible Forget action', () => {
    renderWorkspace()

    const basesPanel = screen.getByRole('tabpanel', { name: 'Базы заметок' })
    expect(screen.getByRole('heading', { name: 'Базы заметок' })).toBeVisible()
    expect(within(basesPanel).getByText('/notes/personal')).toBeVisible()
    expect(within(basesPanel).getByText('/srv/work')).toBeVisible()
    expect(within(baseArticle('personal')).getByText('Текущая')).toBeVisible()
    const basesTab = screen.getByRole('tab', { name: 'Базы заметок' })
    const gitTab = screen.getByRole('tab', { name: 'Git-синхронизация' })
    const gitPanel = document.getElementById('settings-git-panel')
    expect(basesTab).toHaveAttribute('id', 'settings-bases-tab')
    expect(basesTab).toHaveAttribute('aria-selected', 'true')
    expect(basesTab).toHaveAttribute('aria-controls', 'settings-bases-panel')
    expect(gitTab).toHaveAttribute('id', 'settings-git-tab')
    expect(gitTab).toHaveAttribute('aria-selected', 'false')
    expect(gitTab).toHaveAttribute('aria-controls', 'settings-git-panel')
    expect(basesPanel).toHaveAttribute('id', 'settings-bases-panel')
    expect(basesPanel).toHaveAttribute('aria-labelledby', 'settings-bases-tab')
    expect(gitPanel).toHaveAttribute('id', 'settings-git-panel')
    expect(gitPanel).toHaveAttribute('aria-labelledby', 'settings-git-tab')
    expect(gitTab).toBeEnabled()
    expect(screen.getAllByRole('button', { name: 'Забыть' })).toHaveLength(1)
    expect(screen.queryByText('Git, скоро')).not.toBeInTheDocument()
    expect(screen.queryByText('Автосинхронизация выключена')).not.toBeInTheDocument()
  })

  it('uses responsive horizontal-to-sidebar settings navigation', () => {
    renderWorkspace()

    const tablist = screen.getByRole('tablist', { name: 'Разделы настроек' })
    expect(tablist).toHaveClass('flex', 'overflow-x-auto', 'md:sticky', 'md:flex-col')
    expect(tablist).not.toHaveClass('grid-cols-2', 'md:grid-cols-1')
    for (const tab of screen.getAllByRole('tab')) {
      expect(tab).toHaveClass('shrink-0')
    }
  })

  it('selects and focuses enabled tabs with responsive arrow-key navigation', async () => {
    const user = userEvent.setup()
    const listeners = []
    vi.stubGlobal('matchMedia', vi.fn(() => ({
      matches: false,
      addEventListener: vi.fn((event, listener) => listeners.push(listener)),
      removeEventListener: vi.fn(),
    })))

    try {
      renderWorkspace()
      const tablist = screen.getByRole('tablist', { name: 'Разделы настроек' })
      const basesTab = screen.getByRole('tab', { name: 'Базы заметок' })
      const gitTab = screen.getByRole('tab', { name: 'Git-синхронизация' })
      const aboutTab = screen.getByRole('tab', { name: 'О программе' })
      const clipperTab = screen.getByRole('tab', { name: 'Веб-клиппер' })
      const workspaceTab = screen.getByRole('tab', { name: 'Вкладки' })
      expect(screen.getAllByRole('tab').map((tab) => tab.textContent.trim())).toEqual([
        'Базы заметок', 'Git-синхронизация', 'Веб-клиппер', 'Вкладки', 'О программе',
      ])
      expect(tablist).toHaveAttribute('aria-orientation', 'horizontal')

      basesTab.focus()
      await user.keyboard('{ArrowRight}')
      expect(gitTab).toHaveFocus()
      expect(gitTab).toHaveAttribute('aria-selected', 'true')
      expect(screen.getByRole('tabpanel', { name: 'Git-синхронизация' })).not.toHaveAttribute('hidden')

      await user.keyboard('{ArrowRight}')
      expect(clipperTab).toHaveFocus()
      expect(clipperTab).toHaveAttribute('aria-selected', 'true')
      const clipperPanel = screen.getByRole('tabpanel', { name: 'Веб-клиппер' })
      expect(clipperTab).toHaveAttribute('aria-controls', clipperPanel.id)
      expect(clipperPanel).toHaveAttribute('aria-labelledby', clipperTab.id)
      await user.keyboard('{ArrowRight}')
      expect(workspaceTab).toHaveFocus()
      await user.keyboard('{ArrowRight}')
      expect(aboutTab).toHaveFocus()
      const aboutPanel = screen.getByRole('tabpanel', { name: 'О программе' })
      expect(aboutTab).toHaveAttribute('aria-controls', aboutPanel.id)
      expect(aboutPanel).toHaveAttribute('aria-labelledby', aboutTab.id)
      expect(await within(aboutPanel).findByText('v0.0.1-alpha.99')).toBeVisible()
      await user.keyboard('{ArrowRight}')
      expect(basesTab).toHaveFocus()

      listeners[0]({ matches: true })
      await waitFor(() => expect(tablist).toHaveAttribute('aria-orientation', 'vertical'))
      await user.keyboard('{ArrowUp}')
      expect(aboutTab).toHaveFocus()
      await user.keyboard('{ArrowUp}')
      expect(workspaceTab).toHaveFocus()
      await user.keyboard('{ArrowUp}')
      expect(clipperTab).toHaveFocus()
      await user.keyboard('{ArrowUp}')
      expect(gitTab).toHaveFocus()
      await user.keyboard('{ArrowUp}')
      expect(basesTab).toHaveFocus()
      expect(basesTab).toHaveAttribute('aria-selected', 'true')
      await user.keyboard('{End}')
      expect(aboutTab).toHaveFocus()
      await user.keyboard('{Home}')
      expect(basesTab).toHaveFocus()
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('destroys the one-time secret on tab navigation without changing config', async () => {
    const user = userEvent.setup()
    const secret = 'workspace-only-secret'
    vi.mocked(createClipperConnection).mockResolvedValue({
      connection: { id: 'new', label: 'Browser', created_at: '2026-10-21', revoked_at: null }, secret,
    })
    const { props } = renderWorkspace()
    expect(getClipperConnections).not.toHaveBeenCalled()
    await user.click(screen.getByRole('tab', { name: 'Веб-клиппер' }))
    await user.type(screen.getByLabelText('Название подключения'), 'Browser')
    await user.click(screen.getByRole('button', { name: 'Создать подключение' }))
    expect(await screen.findByText(secret)).toBeVisible()
    await user.click(screen.getByRole('tab', { name: 'О программе' }))
    expect(document.body.textContent).not.toContain(secret)
    await user.click(screen.getByRole('tab', { name: 'Веб-клиппер' }))
    expect(document.body.textContent).not.toContain(secret)
    expect(props.onConfigChange).not.toHaveBeenCalled()
    expect(JSON.stringify(config)).not.toContain(secret)
  })

  it('ignores a late secret after leaving the clipper tab and reentering', async () => {
    const user = userEvent.setup()
    const request = deferred()
    vi.mocked(createClipperConnection).mockReturnValue(request.promise)
    renderWorkspace()
    await user.click(screen.getByRole('tab', { name: 'Веб-клиппер' }))
    await user.type(screen.getByLabelText('Название подключения'), 'Browser')
    await user.click(screen.getByRole('button', { name: 'Создать подключение' }))
    await user.click(screen.getByRole('tab', { name: 'Базы заметок' }))
    await user.click(screen.getByRole('tab', { name: 'Веб-клиппер' }))
    request.resolve({ connection: { id: 'late', label: 'Browser', created_at: '2026-10-21', revoked_at: null }, secret: 'late-secret' })
    await request.promise
    await waitFor(() => expect(screen.getByRole('button', { name: 'Создать подключение' })).toBeEnabled())
    expect(document.body.textContent).not.toContain('late-secret')
  })

  it('forwards Git data and sync callback through the enabled Git panel', async () => {
    const user = userEvent.setup()
    const onGitSync = vi.fn()
    const gitConfig = {
      ...config,
      bases: [{ ...config.bases[0], git_url: 'origin', git_branch: 'main' }, config.bases[1]],
    }
    renderWorkspace({
      config: gitConfig,
      onGitSync,
      gitStatuses: [{ base: 'personal', state: 'ready', ahead: 0, behind: 0, changed_paths: [] }],
    })

    await user.click(screen.getByRole('tab', { name: 'Git-синхронизация' }))
    const gitPanel = screen.getByRole('tabpanel', { name: 'Git-синхронизация' })
    await user.click(within(gitPanel).getByRole('button', { name: 'Синхронизировать сейчас' }))

    expect(onGitSync).toHaveBeenCalledOnce()
    expect(onGitSync).toHaveBeenCalledWith('personal')
  })

  it('locks workspace navigation and base management while a Git action is pending', () => {
    renderWorkspace({ gitBusyBase: 'personal' })

    expect(screen.getByRole('button', { name: 'Назад к заметкам' })).toBeDisabled()
    expect(screen.getByRole('tab', { name: 'Базы заметок' })).toBeDisabled()
    expect(screen.getByRole('tab', { name: 'Git-синхронизация' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Добавить базу' })).toBeDisabled()
    expect(within(baseArticle('personal')).getByRole('button', { name: 'Изменить' })).toBeDisabled()
    expect(within(baseArticle('work')).getByRole('button', { name: 'Открыть' })).toBeDisabled()
  })

  it('keeps only Edit actions when there is one active base', () => {
    renderWorkspace({ config: oneBaseConfig })
    const card = baseArticle('personal')

    expect(within(card).queryByRole('button', { name: 'Открыть' })).not.toBeInTheDocument()
    expect(within(card).queryByRole('button', { name: 'Забыть' })).not.toBeInTheDocument()
    expect(within(card).getByRole('button', { name: 'Изменить' })).toBeEnabled()
  })

  it('focuses Add and Edit panel headings and returns focus to the list on Cancel', async () => {
    const user = userEvent.setup()
    renderWorkspace()

    await user.click(screen.getByRole('button', { name: 'Добавить базу' }))
    const addHeading = screen.getByRole('heading', { name: 'Добавить базу' })
    expect(addHeading).toHaveAttribute('tabindex', '-1')
    await waitFor(() => expect(addHeading).toHaveFocus())

    await user.click(screen.getByRole('button', { name: 'Отмена' }))
    const listHeading = screen.getByRole('heading', { name: 'Базы заметок' })
    await waitFor(() => expect(listHeading).toHaveFocus())

    await user.click(within(baseArticle('personal')).getByRole('button', { name: 'Изменить' }))
    const editHeading = screen.getByRole('heading', { name: 'Изменить базу' })
    expect(editHeading).toHaveAttribute('tabindex', '-1')
    await waitFor(() => expect(editHeading).toHaveFocus())

    await user.click(screen.getByRole('button', { name: 'Отмена' }))
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Базы заметок' })).toHaveFocus())
  })

  it('adds a base and returns to the list with the saved config', async () => {
    const user = userEvent.setup()
    const savedConfig = {
      ...oneBaseConfig,
      bases: [...oneBaseConfig.bases, config.bases[1]],
    }
    vi.mocked(createBase).mockResolvedValue(savedConfig)
    const { props } = renderWorkspace({ config: oneBaseConfig })

    await user.click(screen.getByRole('button', { name: 'Добавить базу' }))
    expect(screen.getByRole('radio', { name: 'Создать новую' })).toBeChecked()
    expect(screen.getByRole('radio', { name: 'Подключить существующую' })).not.toBeChecked()
    await user.type(screen.getByLabelText('Имя базы'), 'work')
    await user.type(screen.getByLabelText('Родительский каталог'), '/notes')
    await user.click(screen.getByRole('button', { name: 'Добавить' }))

    expect(createBase).toHaveBeenCalledOnce()
    expect(createBase).toHaveBeenCalledWith({ mode: 'create', name: 'work', path: '/notes' })
    await waitFor(() => expect(props.onConfigChange).toHaveBeenCalledOnce())
    expect(props.onConfigChange).toHaveBeenCalledWith(savedConfig)
    expect(screen.getByRole('heading', { name: 'Базы заметок' })).toBeVisible()
    expect(screen.queryByRole('radio', { name: 'Создать новую' })).not.toBeInTheDocument()
  })

  it('edits the active base by its original name and remains in settings', async () => {
    const user = userEvent.setup()
    const savedConfig = {
      ...config,
      current_base: 'renamed',
      bases: [{ name: 'renamed', path: '/other', auto_sync: false }, config.bases[1]],
    }
    vi.mocked(updateBase).mockResolvedValue(savedConfig)
    const { props } = renderWorkspace()

    await user.click(within(baseArticle('personal')).getByRole('button', { name: 'Изменить' }))
    const name = screen.getByLabelText('Имя базы')
    const path = screen.getByLabelText('Каталог существующей базы')
    expect(name).toHaveValue('personal')
    expect(path).toHaveValue('/notes/personal')
    await user.clear(name)
    await user.type(name, 'renamed')
    await user.clear(path)
    await user.type(path, '/other')
    await user.click(screen.getByRole('button', { name: 'Сохранить' }))

    expect(updateBase).toHaveBeenCalledOnce()
    expect(updateBase).toHaveBeenCalledWith('personal', { name: 'renamed', path: '/other' })
    await waitFor(() => expect(props.onConfigChange).toHaveBeenCalledOnce())
    expect(props.onConfigChange).toHaveBeenCalledWith(savedConfig)
    expect(screen.getByRole('heading', { name: 'Базы заметок' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Назад к заметкам' })).toBeVisible()
  })

  it('applies forgotten config before closing and then focuses the list heading', async () => {
    const user = userEvent.setup()
    const savedConfig = oneBaseConfig
    vi.mocked(forgetBase).mockResolvedValue(savedConfig)
    let result
    const onConfigChange = vi.fn(async (nextConfig) => {
      expect(screen.getByRole('heading', { name: 'Базы заметок' })).not.toHaveFocus()
      expect(screen.getByRole('dialog')).toBeInTheDocument()
      await result.rerender({ ...result.props, config: nextConfig })
    })
    result = renderWorkspace({ onConfigChange })
    const trigger = within(baseArticle('work')).getByRole('button', { name: 'Забыть' })

    await user.click(trigger)
    expect(screen.getByRole('dialog', { name: /work/ })).toHaveTextContent(
      'Каталог и файлы останутся на диске',
    )
    await user.click(screen.getByRole('button', { name: 'Отмена' }))
    await waitFor(() => expect(trigger).toHaveFocus())

    await user.click(trigger)
    expect(screen.getByRole('dialog')).toHaveTextContent('Каталог и файлы останутся на диске')
    await user.click(screen.getByRole('button', { name: 'Забыть базу' }))

    expect(forgetBase).toHaveBeenCalledOnce()
    expect(forgetBase).toHaveBeenCalledWith('work')
    await waitFor(() => expect(onConfigChange).toHaveBeenCalledWith(savedConfig))
    expect(screen.queryByRole('article', { name: 'База work' })).not.toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    const heading = screen.getByRole('heading', { name: 'Базы заметок' })
    await waitFor(() => expect(heading).toHaveFocus())
    expect(heading).toHaveAttribute('tabindex', '-1')
  })

  it('names the Forget dialog exactly and Escape restores the Forget trigger', async () => {
    const user = userEvent.setup()
    renderWorkspace()
    const trigger = within(baseArticle('work')).getByRole('button', { name: 'Забыть' })

    await user.click(trigger)

    const dialog = screen.getByRole('dialog', { name: 'Забыть базу work?' })
    expect(dialog).toHaveAttribute('aria-modal', 'true')
    await waitFor(() => expect(
      within(dialog).getByRole('button', { name: 'Забыть базу' }),
    ).toHaveFocus())
    await user.keyboard('{Escape}')

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    await waitFor(() => expect(trigger).toHaveFocus())
  })

  it('keeps a pending Forget modal locked and calls the API once', async () => {
    const user = userEvent.setup()
    const request = deferred()
    vi.mocked(forgetBase).mockReturnValue(request.promise)
    renderWorkspace()
    await user.click(within(baseArticle('work')).getByRole('button', { name: 'Забыть' }))
    const dialog = screen.getByRole('dialog', { name: 'Забыть базу work?' })
    const cancel = within(dialog).getByRole('button', { name: 'Отмена' })
    const confirm = within(dialog).getByRole('button', { name: 'Забыть базу' })

    await fireEvent.click(confirm)
    await fireEvent.click(confirm)

    expect(forgetBase).toHaveBeenCalledOnce()
    expect(cancel).toBeDisabled()
    expect(confirm).toBeDisabled()
    expect(confirm).toHaveAttribute('aria-busy', 'true')
    await fireEvent.keyDown(dialog, { key: 'Escape' })
    expect(screen.getByRole('dialog', { name: 'Забыть базу work?' })).toBeInTheDocument()

    request.resolve(oneBaseConfig)
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('closes to a workspace alert when an add config callback rejects', async () => {
    const user = userEvent.setup()
    const savedConfig = config
    const onConfigChange = vi.fn().mockRejectedValue(new Error('Родитель отклонил конфигурацию'))
    const unhandled = vi.fn((event) => event.preventDefault())
    vi.mocked(createBase).mockResolvedValue(savedConfig)
    window.addEventListener('unhandledrejection', unhandled)

    try {
      renderWorkspace({ config: oneBaseConfig, onConfigChange })
      await user.click(screen.getByRole('button', { name: 'Добавить базу' }))
      await user.type(screen.getByLabelText('Имя базы'), 'work')
      await user.type(screen.getByLabelText('Родительский каталог'), '/notes')
      await user.click(screen.getByRole('button', { name: 'Добавить' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('Родитель отклонил конфигурацию')
      expect(screen.queryByLabelText('Имя базы')).not.toBeInTheDocument()
      expect(screen.getByRole('button', { name: 'Добавить базу' })).toBeEnabled()
      expect(createBase).toHaveBeenCalledOnce()
      expect(onConfigChange).toHaveBeenCalledOnce()
      await Promise.resolve()
      expect(unhandled).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener('unhandledrejection', unhandled)
    }
  })

  it('closes and focuses the list with an alert when a forget config callback throws', async () => {
    const user = userEvent.setup()
    const onConfigChange = vi.fn(() => {
      throw new Error('Не удалось применить конфигурацию')
    })
    const unhandled = vi.fn((event) => event.preventDefault())
    vi.mocked(forgetBase).mockResolvedValue(oneBaseConfig)
    window.addEventListener('unhandledrejection', unhandled)

    try {
      renderWorkspace({ onConfigChange })
      await user.click(within(baseArticle('work')).getByRole('button', { name: 'Забыть' }))
      await user.click(screen.getByRole('button', { name: 'Забыть базу' }))

      expect(await screen.findByRole('alert')).toHaveTextContent('Не удалось применить конфигурацию')
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
      await waitFor(() => expect(
        screen.getByRole('heading', { name: 'Базы заметок' }),
      ).toHaveFocus())
      expect(screen.getByRole('button', { name: 'Добавить базу' })).toBeEnabled()
      expect(forgetBase).toHaveBeenCalledOnce()
      expect(onConfigChange).toHaveBeenCalledOnce()
      await Promise.resolve()
      expect(unhandled).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener('unhandledrejection', unhandled)
    }
  })

  it('invalidates Forget against changed config without calling the API', async () => {
    const user = userEvent.setup()
    const result = renderWorkspace()
    await user.click(within(baseArticle('work')).getByRole('button', { name: 'Забыть' }))

    await result.rerender({ ...result.props, config: oneBaseConfig })
    await user.click(screen.getByRole('button', { name: 'Забыть базу' }))

    expect(forgetBase).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    await waitFor(() => expect(
      screen.getByRole('heading', { name: 'Базы заметок' }),
    ).toHaveFocus())
  })

  it('puts a failed Forget error on its card and restores the trigger focus', async () => {
    const user = userEvent.setup()
    vi.mocked(forgetBase).mockRejectedValue(new ApiError({ message: 'Не удалось забыть базу' }))
    renderWorkspace()
    const card = baseArticle('work')
    const trigger = within(card).getByRole('button', { name: 'Забыть' })

    await user.click(trigger)
    await user.click(screen.getByRole('button', { name: 'Забыть базу' }))

    await waitFor(() => expect(within(card).getByRole('alert')).toHaveTextContent('Не удалось забыть базу'))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    await waitFor(() => expect(trigger).toHaveFocus())
  })

  it('calls only onSwitch, disables all card actions while pending, and recovers in-card', async () => {
    const user = userEvent.setup()
    const request = deferred()
    const onSwitch = vi.fn(() => request.promise)
    renderWorkspace({ onSwitch })
    const workCard = baseArticle('work')
    const open = within(workCard).getByRole('button', { name: 'Открыть' })

    await user.click(open)

    expect(onSwitch).toHaveBeenCalledOnce()
    expect(onSwitch).toHaveBeenCalledWith('work')
    expect(createBase).not.toHaveBeenCalled()
    expect(updateBase).not.toHaveBeenCalled()
    expect(forgetBase).not.toHaveBeenCalled()
    for (const action of screen.getAllByRole('button').filter((button) => (
      ['Открыть', 'Изменить', 'Забыть'].includes(button.textContent.trim())
    ))) {
      expect(action).toBeDisabled()
    }

    request.reject(new Error('Не удалось открыть базу'))
    await waitFor(() => expect(within(workCard).getByRole('alert')).toHaveTextContent('Не удалось открыть базу'))
    expect(open).toBeEnabled()
  })

  it.each([
    ['add', oneBaseConfig, createBase, 'Добавить базу', 'Добавить', 'work', '/notes'],
    ['edit', config, updateBase, 'Изменить', 'Сохранить', 'renamed', '/other'],
  ])('keeps the %s form draft after a path API error', async (
    operation,
    fixture,
    apiCall,
    openLabel,
    submitLabel,
    nextName,
    nextPath,
  ) => {
    const user = userEvent.setup()
    vi.mocked(apiCall).mockRejectedValue(new ApiError({
      field: 'path',
      message: 'Каталог недоступен',
    }))
    renderWorkspace({ config: fixture })

    if (operation === 'add') {
      await user.click(screen.getByRole('button', { name: openLabel }))
    } else {
      await user.click(within(baseArticle('personal')).getByRole('button', { name: openLabel }))
    }
    const name = screen.getByLabelText('Имя базы')
    const path = screen.getByLabelText(operation === 'add' ? 'Родительский каталог' : 'Каталог существующей базы')
    await user.clear(name)
    await user.type(name, nextName)
    await user.clear(path)
    await user.type(path, nextPath)
    await user.click(screen.getByRole('button', { name: submitLabel }))

    expect(await screen.findByText('Каталог недоступен')).toBeVisible()
    expect(name).toHaveValue(nextName)
    expect(path).toHaveValue(nextPath)
    expect(screen.queryByRole('heading', { name: 'Базы заметок' })).not.toBeInTheDocument()
  })

  it('shows a general mutation error as an alert without closing the form', async () => {
    const user = userEvent.setup()
    vi.mocked(createBase).mockRejectedValue(new ApiError({ message: 'Не удалось добавить базу' }))
    renderWorkspace({ config: oneBaseConfig })
    await user.click(screen.getByRole('button', { name: 'Добавить базу' }))
    await user.type(screen.getByLabelText('Имя базы'), 'work')
    await user.type(screen.getByLabelText('Родительский каталог'), '/notes')

    await user.click(screen.getByRole('button', { name: 'Добавить' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Не удалось добавить базу')
    expect(screen.getByLabelText('Имя базы')).toHaveValue('work')
    expect(screen.getByLabelText('Родительский каталог')).toHaveValue('/notes')
  })

  it('guards repeated mutation and switch attempts with a single flight', async () => {
    const user = userEvent.setup()
    const mutation = deferred()
    vi.mocked(createBase).mockReturnValue(mutation.promise)
    const first = renderWorkspace({ config: oneBaseConfig })
    await user.click(screen.getByRole('button', { name: 'Добавить базу' }))
    await user.type(screen.getByLabelText('Имя базы'), 'work')
    await user.type(screen.getByLabelText('Родительский каталог'), '/notes')
    const add = screen.getByRole('button', { name: 'Добавить' })

    await fireEvent.click(add)
    await fireEvent.click(add)
    expect(createBase).toHaveBeenCalledOnce()
    mutation.resolve(config)
    await waitFor(() => expect(first.props.onConfigChange).toHaveBeenCalledOnce())
    first.unmount()

    const switching = deferred()
    const onSwitch = vi.fn(() => switching.promise)
    renderWorkspace({ onSwitch })
    const open = within(baseArticle('work')).getByRole('button', { name: 'Открыть' })
    await fireEvent.click(open)
    await fireEvent.click(open)

    expect(onSwitch).toHaveBeenCalledOnce()
    switching.resolve()
    await switching.promise
  })

  it.each(['resolve', 'reject'])('ignores a pending add %s after unmount', async (settlement) => {
    const user = userEvent.setup()
    const request = deferred()
    const onConfigChange = vi.fn()
    const unhandled = vi.fn((event) => event.preventDefault())
    vi.mocked(createBase).mockReturnValue(request.promise)
    window.addEventListener('unhandledrejection', unhandled)

    try {
      const { unmount } = renderWorkspace({ config: oneBaseConfig, onConfigChange })
      await user.click(screen.getByRole('button', { name: 'Добавить базу' }))
      await user.type(screen.getByLabelText('Имя базы'), 'work')
      await user.type(screen.getByLabelText('Родительский каталог'), '/notes')
      await user.click(screen.getByRole('button', { name: 'Добавить' }))
      unmount()

      if (settlement === 'resolve') request.resolve(config)
      else request.reject(new ApiError({ message: 'Поздняя ошибка' }))
      await request.promise.catch(() => {})
      await Promise.resolve()

      expect(onConfigChange).not.toHaveBeenCalled()
      expect(unhandled).not.toHaveBeenCalled()
    } finally {
      window.removeEventListener('unhandledrejection', unhandled)
    }
  })
})

describe('workspace settings navigation', () => {
  it('opens the tabs section directly from warning navigation', async () => {
    const loadWorkspacePreferences = vi.fn().mockResolvedValue({ warning_enabled: true, warning_threshold: 20 })
    renderWorkspace({ initialSection: 'workspace', loadWorkspacePreferences })
    expect(screen.getByRole('tab', { name: 'Вкладки' })).toHaveAttribute('aria-selected', 'true')
    expect(await screen.findByRole('spinbutton')).toHaveValue(20)
    expect(loadWorkspacePreferences).toHaveBeenCalledOnce()
  })
})
