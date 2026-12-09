import { render, screen, fireEvent, waitFor } from '@testing-library/svelte'
import { describe, it, expect, vi } from 'vitest'
import TabBar from './TabBar.svelte'

const workspace = { tabs: [
  { id: 'a', type: 'note', path: 'folder/a.md', pinned: true },
  { id: 'b', type: 'note', path: 'b.md', pinned: false },
  { id: 's', type: 'search', pinned: false },
], active_tab_id: 'a' }
function setup() {
  const props = { workspace, onActivate: vi.fn(), onClose: vi.fn(), onPin: vi.fn() }
  render(TabBar, props)
  return props
}
describe('TabBar', () => {
  it('reveals the active tab again after resizing the viewport', async () => {
    setup()
    const active = screen.getByRole('tab', {name:/a.md/})
    active.scrollIntoView = vi.fn()
    await fireEvent(window, new Event('resize'))
    expect(active.scrollIntoView).toHaveBeenCalledWith({block:'nearest',inline:'nearest'})
  })
  it('marks active/pinned/search tabs and closes only ordinary tabs', async () => {
    const props = setup()
    expect(screen.getByRole('tab', { name: /a.md/ })).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByRole('tab', { name: 'Поиск' })).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Закрыть a.md' })).not.toBeInTheDocument()
    await fireEvent.click(screen.getByRole('button', { name: 'Закрыть b.md' }))
    expect(props.onClose).toHaveBeenCalledWith('b')
    expect(props.onActivate).not.toHaveBeenCalled()
  })
  it('opens the same context menu by keyboard, disables closing pinned and restores focus on Escape', async () => {
    const props = setup()
    const tab = screen.getByRole('tab', { name: /a.md/ })
    tab.focus()
    await fireEvent.keyDown(tab, { key: 'F10', shiftKey: true })
    expect(screen.getByRole('menuitem', { name: 'Закрыть' })).toBeDisabled()
    const pin = screen.getByRole('menuitem', { name: 'Открепить' })
    await waitFor(() => expect(pin).toHaveFocus())
    await fireEvent.keyDown(pin, { key: 'Escape' })
    await waitFor(() => expect(tab).toHaveFocus())
    await fireEvent.contextMenu(tab)
    await fireEvent.click(screen.getByRole('menuitem', { name: 'Открепить' }))
    expect(props.onPin).toHaveBeenCalledWith('a')
  })
  it('moves focus and activates with arrows, Home and End', async () => {
    const props = setup()
    const first = screen.getByRole('tab', { name: /a.md/ })
    await fireEvent.keyDown(first, { key: 'ArrowRight' })
    expect(props.onActivate).toHaveBeenLastCalledWith('b')
    expect(screen.getByRole('tab', { name: 'b.md' })).toHaveFocus()
    await fireEvent.keyDown(screen.getByRole('tab', { name: 'b.md' }), { key: 'End' })
    expect(props.onActivate).toHaveBeenLastCalledWith('s')
  })
})
