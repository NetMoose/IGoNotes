import { render, screen, fireEvent, waitFor } from '@testing-library/svelte'
import { describe, it, expect, vi, beforeEach } from 'vitest'
vi.mock('./api.js', async (original) => ({ ...await original(), getSearchStatus: vi.fn(), searchNotes: vi.fn() }))
import { getSearchStatus, searchNotes } from './api.js'
import SearchWorkspace from './SearchWorkspace.svelte'
const status = { state: 'ready', scope: 'root1', index_revision: 'r1' }
const item = { id: 'a.md', name: 'a.md', path: 'a.md', revision: 'n1', snippet: '<script>😀</script>', matches: [{ from: 8, to: 10 }], first_match: { from: 0, to: 2 } }
const page = { scope: 'root1', index_revision: 'r1', items: [item], has_more: false, next_cursor: '' }
beforeEach(() => { vi.clearAllMocks(); getSearchStatus.mockResolvedValue(status); searchNotes.mockResolvedValue(page) })
async function query(text) { await fireEvent.input(screen.getByRole('searchbox'), { target: { value: text } }) }
describe('SearchWorkspace', () => {
  it('restores a page beyond the bounded cursor history without confusing page number with history length', async () => {
    searchNotes.mockImplementation(async ({cursor}) => {
      const number = Number(cursor || 0)
      return {...page, items:[{...item,id:`page-${number}.md`,name:`page-${number}.md`}],has_more:true,next_cursor:String(number+1)}
    })
    const onStateChange=vi.fn()
    render(SearchWorkspace,{active:true,embedded:true,initialState:{query:'word',page:34,scroll:0},onStateChange,onSelect:vi.fn()})
    await screen.findByRole('button',{name:/page-34.md/})
    expect(onStateChange).toHaveBeenLastCalledWith(expect.objectContaining({page:34}))
  })
  it('restores a persisted query and reports state without a fullscreen back button when embedded', async () => {
    const onStateChange = vi.fn()
    render(SearchWorkspace, { active:true, embedded:true, initialState:{query:'word',page:0,scroll:40}, onStateChange, onSelect:vi.fn() })
    expect(screen.getByRole('searchbox')).toHaveValue('word')
    await screen.findByRole('button',{name:/a.md/})
    expect(screen.queryByRole('button',{name:/Назад к заметкам/})).toBeNull()
    expect(onStateChange).toHaveBeenCalledWith(expect.objectContaining({query:'word',page:0}))
  })
  it('shows the active base, skips blank input and renders snippets as safe plain text', async () => {
    const onSelect = vi.fn()
    const { container } = render(SearchWorkspace, { active: true, baseName: 'personal', onBack: vi.fn(), onSelect })
    expect(screen.getByRole('heading', { name: /personal/ })).toBeVisible()
    await waitFor(() => expect(getSearchStatus).toHaveBeenCalled())
    expect(searchNotes).not.toHaveBeenCalled()
    await query('😀')
    await screen.findByText('<script>', { exact: false })
    expect(container.querySelector('script')).toBeNull()
    expect(container.querySelector('mark').textContent).toBe('😀')
    await fireEvent.click(screen.getByRole('button', { name: /a.md/ }))
    expect(onSelect).toHaveBeenCalledWith(item, '😀', 'root1')
    await query(' ')
    await waitFor(() => expect(screen.queryByRole('button', { name: /a.md/ })).toBeNull())
  })
  it('ignores a superseded response even when the server ignores abort', async () => {
    let resolveOld
    searchNotes.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    render(SearchWorkspace, { active: true, baseName: 'personal', onBack: vi.fn(), onSelect: vi.fn() })
    await query('old')
    await waitFor(() => expect(searchNotes).toHaveBeenCalledTimes(1))
    await query('new')
    await screen.findByRole('button', { name: /a.md/ })
    resolveOld({ ...page, items: [{ ...item, name: 'old.md' }] })
    await new Promise(resolve => setTimeout(resolve, 20))
    expect(screen.queryByText('old.md')).toBeNull()
  })
  it('discards all pages after a cursor revision failure and offers a refresh', async () => {
    searchNotes.mockResolvedValueOnce({ ...page, has_more: true, next_cursor: 'cursor1' })
      .mockRejectedValueOnce({ code: 'search_cursor_stale', message: 'Выдача изменилась' })
    render(SearchWorkspace, { active: true, baseName: 'personal', onBack: vi.fn(), onSelect: vi.fn() })
    await query('word')
    await fireEvent.click(await screen.findByRole('button', { name: 'Следующая страница' }))
    await screen.findByRole('alert')
    expect(screen.queryByRole('button', { name: /a.md/ })).toBeNull()
    expect(screen.getByRole('button', { name: 'Обновить результаты' })).toBeVisible()
  })
  it.each(['preparing', 'updating', 'error'])('shows %s without querying a partial index', async (state) => {
    getSearchStatus.mockResolvedValue({ ...status, state, message: state === 'error' ? 'Индекс недоступен' : '' })
    render(SearchWorkspace, { active: true, baseName: 'personal', onBack: vi.fn(), onSelect: vi.fn() })
    await query('word')
    await waitFor(() => expect(getSearchStatus).toHaveBeenCalled())
    expect(searchNotes).not.toHaveBeenCalled()
    if (state === 'error') expect(await screen.findByRole('alert')).toHaveTextContent('Индекс недоступен')
    else expect(await screen.findByRole('status')).toHaveTextContent(/поиска/)
  })

  it('retains the query, list and scroll on a same-base return, and aborts inactive work', async () => {
    const props = { active: true, baseName: 'personal', onBack: vi.fn(), onSelect: vi.fn() }
    const { container, rerender } = render(SearchWorkspace, props)
    await query('word')
    await screen.findByRole('button', { name: /a.md/ })
    const list = container.querySelector('ul').parentElement
    list.scrollTop = 90
    const signal = searchNotes.mock.calls[0][0].signal
    await rerender({ ...props, active: false })
    expect(signal.aborted).toBe(true)
    await rerender(props)
    await waitFor(() => expect(getSearchStatus).toHaveBeenCalledTimes(2))
    expect(screen.getByRole('searchbox')).toHaveValue('word')
    expect(screen.getByRole('button', { name: /a.md/ })).toBeVisible()
    expect(list.scrollTop).toBe(90)
    expect(searchNotes).toHaveBeenCalledTimes(1)
  })

  it('keeps only the viewed page and uses cursor history to request the previous page', async () => {
    const second = { ...item, id: 'b.md', name: 'b.md', path: 'b.md' }
    searchNotes.mockResolvedValueOnce({ ...page, has_more: true, next_cursor: 'cursor1' })
      .mockResolvedValueOnce({ ...page, items: [second] })
      .mockResolvedValueOnce({ ...page, has_more: true, next_cursor: 'cursor1' })
    const props = { active: true, baseName: 'personal', onBack: vi.fn(), onSelect: vi.fn() }
    const { rerender } = render(SearchWorkspace, props)
    await query('word')
    await fireEvent.click(await screen.findByRole('button', { name: 'Следующая страница' }))
    await screen.findByRole('button', { name: /b.md/ })
    expect(screen.queryByRole('button', { name: /a.md/ })).toBeNull()
    await rerender({ ...props, active: false })
    await rerender(props)
    await waitFor(() => expect(getSearchStatus).toHaveBeenCalledTimes(3))
    expect(searchNotes).toHaveBeenCalledTimes(2)
    await fireEvent.click(screen.getByRole('button', { name: 'Предыдущая страница' }))
    await screen.findByRole('button', { name: /a.md/ })
    expect(screen.queryByRole('button', { name: /b.md/ })).toBeNull()
    expect(searchNotes.mock.calls.map(([request]) => request.cursor ?? '')).toEqual(['', 'cursor1', ''])
  })

  it('gates results when an active ready index starts updating and refreshes the new revision without typing', async () => {
    const props = { active: true, baseName: 'personal', onBack: vi.fn(), onSelect: vi.fn() }
    const { rerender } = render(SearchWorkspace, props)
    await query('word')
    await screen.findByRole('button', { name: /a.md/ })
    getSearchStatus.mockResolvedValue({ ...status, state: 'updating' })
    await waitFor(() => expect(screen.queryByRole('button', { name: /a.md/ })).toBeNull(), { timeout: 2400 })
    expect(screen.getByRole('status')).toHaveTextContent('Обновление поиска')
    getSearchStatus.mockResolvedValue({ ...status, index_revision: 'r2' })
    searchNotes.mockResolvedValue({ ...page, index_revision: 'r2', items: [{ ...item, id: 'new.md', name: 'new.md' }] })
    await screen.findByRole('button', { name: /new.md/ }, { timeout: 2400 })
    expect(searchNotes).toHaveBeenCalledTimes(2)
    const pollCount = getSearchStatus.mock.calls.length
    await waitFor(() => expect(getSearchStatus.mock.calls.length).toBeGreaterThan(pollCount), { timeout: 2400 })
    expect(searchNotes).toHaveBeenCalledTimes(2)
    await rerender({ ...props, active: false })
    const stoppedCount = getSearchStatus.mock.calls.length
    await new Promise(resolve => setTimeout(resolve, 1650))
    expect(getSearchStatus).toHaveBeenCalledTimes(stoppedCount)
  }, 10000)

})
