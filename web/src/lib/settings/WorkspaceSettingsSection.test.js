import { render, screen, fireEvent, waitFor } from '@testing-library/svelte'
import { describe, it, expect, vi } from 'vitest'
import WorkspaceSettingsSection from './WorkspaceSettingsSection.svelte'

function setup(preferences = { warning_enabled: true, warning_threshold: 20 }) {
  const loadPreferences = vi.fn().mockResolvedValue(preferences)
  const savePreferences = vi.fn(async value => value)
  render(WorkspaceSettingsSection, { loadPreferences, savePreferences })
  return { loadPreferences, savePreferences }
}
describe('workspace warning preferences', () => {
  it('loads defaults and saves a changed positive threshold', async () => {
    const { savePreferences } = setup()
    const threshold = await screen.findByRole('spinbutton', { name: /Количество открытых заметок/ })
    expect(threshold).toHaveValue(20)
    expect(screen.getByRole('checkbox')).toBeChecked()
    await fireEvent.input(threshold, { target: { value: '25' } })
    await fireEvent.click(screen.getByRole('button', { name: 'Сохранить' }))
    await waitFor(() => expect(savePreferences).toHaveBeenCalledWith({ warning_enabled: true, warning_threshold: 25 }))
    expect(await screen.findByRole('status')).toHaveTextContent('Настройка сохранена')
  })
  it('rejects invalid numbers and supports explicit disabling without changing the remembered threshold', async () => {
    const { savePreferences } = setup()
    const threshold = await screen.findByRole('spinbutton')
    for (const value of ['0','-1','1.5','','1000001']) {
      await fireEvent.input(threshold, { target: { value } })
      await fireEvent.click(screen.getByRole('button', { name: 'Сохранить' }))
      expect(savePreferences).not.toHaveBeenCalled()
      expect(screen.getByRole('alert')).toHaveTextContent('положительное целое')
    }
    await fireEvent.click(screen.getByRole('checkbox'))
    expect(threshold).toBeDisabled()
    await fireEvent.click(screen.getByRole('button', { name: 'Сохранить' }))
    await waitFor(() => expect(savePreferences).toHaveBeenCalledWith({ warning_enabled: false, warning_threshold: 20 }))
  })
  it('reports load failure and retries rather than overwriting unread preferences', async () => {
    const loadPreferences = vi.fn().mockRejectedValueOnce(new Error('Не удалось загрузить')).mockResolvedValueOnce({ warning_enabled: false, warning_threshold: 7 })
    const savePreferences = vi.fn()
    render(WorkspaceSettingsSection, { loadPreferences, savePreferences })
    expect(await screen.findByRole('alert')).toHaveTextContent('Не удалось загрузить')
    expect(screen.queryByRole('button', { name: 'Сохранить' })).not.toBeInTheDocument()
    await fireEvent.click(screen.getByRole('button', { name: 'Повторить загрузку' }))
    expect(await screen.findByRole('spinbutton')).toHaveValue(7)
    expect(screen.getByRole('checkbox')).not.toBeChecked()
  })
  it('shows save failure and permits retry', async () => {
    const loadPreferences = vi.fn().mockResolvedValue({ warning_enabled: true, warning_threshold: 9 })
    const savePreferences = vi.fn().mockRejectedValueOnce(new Error('Нет соединения')).mockImplementationOnce(async value => value)
    render(WorkspaceSettingsSection, { loadPreferences, savePreferences })
    await screen.findByRole('spinbutton')
    await fireEvent.click(screen.getByRole('button', { name: 'Сохранить' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Нет соединения')
    await fireEvent.click(screen.getByRole('button', { name: 'Сохранить' }))
    expect(await screen.findByRole('status')).toHaveTextContent('Настройка сохранена')
  })
})
