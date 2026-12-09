import { render, screen, waitFor, within } from '@testing-library/svelte'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('./api.js', async (importOriginal) => {
  const actual = await importOriginal()
  return { ...actual, uploadAsset: vi.fn() }
})

import { uploadAsset } from './api.js'
import EditorHost from '../test/EditorHost.svelte'
import Editor from './Editor.svelte'

function deferred() {
  let resolve
  let reject
  const promise = new Promise((resolvePromise, rejectPromise) => {
    resolve = resolvePromise
    reject = rejectPromise
  })
  return { promise, resolve, reject }
}

async function renderEditor() {
  const result = render(EditorHost)
  await waitFor(() => expect(result.container.querySelector('.cm-editor')).toBeInTheDocument())
  return result
}

function imageFile(name) {
  return new File(['image'], name, { type: 'image/png' })
}

const focusClasses = [
  'focus-visible:outline-2',
  'focus-visible:outline-offset-2',
  'focus-visible:outline-blue-600',
]

function expectEditorFocusClasses(editor) {
  const controls = [
    ...within(editor).queryAllByRole('button'),
    ...editor.querySelectorAll('input[type="text"], input[type="url"]'),
  ].filter((control) => control.matches(':not([disabled])'))

  expect(controls.length).toBeGreaterThan(0)
  for (const control of controls) {
    expect(control).toHaveClass(...focusClasses)
    expect(control).not.toHaveClass('focus:outline-none', 'focus-visible:outline-none')
  }
}

describe('Editor image uploads', () => {
  beforeEach(() => {
    vi.mocked(uploadAsset).mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('selects raw UTF-16 search matches in the real editor, including the already open document', async () => {
    const source = '😀\r\nПривет\r\nмир'
    const { component, container } = render(Editor, { noteId: 'same.md', content: source })
    await waitFor(() => expect(container.querySelector('.cm-editor')).toBeInTheDocument())
    await userEvent.setup().click(screen.getByRole('button', { name: 'Предварительный просмотр' }))
    await component.selectSearchMatch(source, { from: 4, to: 10 })
    await waitFor(() => expect(window.getSelection().toString()).toBe('Привет'))
    expect(container.querySelector('.cm-editor')).toBeVisible()
    await component.selectSearchMatch(source, { from: 12, to: 15 })
    await waitFor(() => expect(window.getSelection().toString()).toBe('мир'))
  })

  it('keeps concurrent image uploads in insertion order when they resolve out of order', async () => {
    const user = userEvent.setup()
    const firstUpload = deferred()
    const secondUpload = deferred()
    vi.mocked(uploadAsset)
      .mockReturnValueOnce(firstUpload.promise)
      .mockReturnValueOnce(secondUpload.promise)
    const { container } = await renderEditor()
    const fileInput = container.querySelector('input[type="file"]')
    const output = screen.getByLabelText('Markdown content')

    await user.upload(fileInput, imageFile('first.png'))
    await user.upload(fileInput, imageFile('second.png'))
    expect(uploadAsset).toHaveBeenCalledTimes(2)

    secondUpload.resolve({ path: 'second.png' })
    await secondUpload.promise
    await waitFor(() => expect(output).toHaveTextContent('![[second.png]]'))

    firstUpload.resolve({ path: 'first.png' })
    await firstUpload.promise
    await waitFor(() => expect(output).toHaveTextContent('![[first.png]]'))

    const markdown = output.textContent
    expect(markdown.indexOf('![[first.png]]')).toBeLessThan(markdown.indexOf('![[second.png]]'))
    expect(markdown).not.toContain('Загрузка...')
    expect(markdown).not.toContain('igonotes-upload')
  })

  it('replaces an invalid upload response with the upload error placeholder', async () => {
    const user = userEvent.setup()
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(uploadAsset).mockResolvedValue({})
    const { container } = await renderEditor()
    const fileInput = container.querySelector('input[type="file"]')
    const output = screen.getByLabelText('Markdown content')

    await user.upload(fileInput, imageFile('invalid.png'))

    await waitFor(() => expect(output).toHaveTextContent('![[Ошибка загрузки]]'))
    expect(output).not.toHaveTextContent('![[undefined]]')
    expect(output).not.toHaveTextContent('Загрузка...')
    expect(consoleError).toHaveBeenCalledOnce()
  })

  it('settles a pending upload after unmount without side effects', async () => {
    const user = userEvent.setup()
    const request = deferred()
    const unhandled = vi.fn((event) => event.preventDefault())
    vi.mocked(uploadAsset).mockReturnValue(request.promise)
    window.addEventListener('unhandledrejection', unhandled)

    try {
      const { container, unmount } = await renderEditor()
      await user.upload(container.querySelector('input[type="file"]'), imageFile('pending.png'))
      expect(uploadAsset).toHaveBeenCalledOnce()

      unmount()
      request.resolve({ path: 'pending.png' })
      await request.promise
      await Promise.resolve()

      expect(unhandled).not.toHaveBeenCalled()
    } finally {
      request.resolve({ path: 'pending.png' })
      window.removeEventListener('unhandledrejection', unhandled)
    }
  })

  it('flushes the final uploaded image before a note transition changes content', async () => {
    const user = userEvent.setup()
    const request = deferred()
    vi.mocked(uploadAsset).mockReturnValue(request.promise)
    const { container } = await renderEditor()
    const output = screen.getByLabelText('Markdown content')
    const flushed = screen.getByLabelText('Flushed markdown')
    const transitionStatus = screen.getByLabelText('Transition status')

    try {
      await user.upload(container.querySelector('input[type="file"]'), imageFile('pending.png'))
      expect(output).toHaveTextContent('Загрузка...')

      await user.click(screen.getByRole('button', { name: 'Transition note' }))

      expect(transitionStatus).toHaveTextContent('note.md')
      expect(flushed.textContent).toBe('')

      request.resolve({ path: 'assets/images/pending.png' })

      await waitFor(() => expect(transitionStatus).toHaveTextContent('next.md'))
      expect(flushed).toHaveTextContent('![[assets/images/pending.png]]')
      expect(flushed).not.toHaveTextContent('Загрузка...')
      expect(flushed).not.toHaveTextContent('igonotes-upload')
    } finally {
      request.resolve({ path: 'assets/images/pending.png' })
    }
  })

  it('keeps toolbar icon buttons named and their SVGs decorative', async () => {
    await renderEditor()
    const names = [
      'Жирный',
      'Курсив',
      'Зачеркнутый',
      'Подчеркнутый',
      'Заголовок',
      'Цитата',
      'Блок кода',
      'Инлайн код',
      'Список',
      'Нумерованный список',
      'Чекбокс',
      'Таблица',
      'Ссылка',
      'Вставить картинку',
      'Режим редактора',
      'Предварительный просмотр',
    ]

    for (const name of names) {
      const button = screen.getByRole('button', { name })
      expect(button).toHaveAttribute('title', name)
      expect(button).toHaveAttribute('aria-label', name)
      expect(button.querySelector('svg')).toHaveAttribute('aria-hidden', 'true')
    }
  })

  it('gives every visible Editor control an explicit keyboard focus outline', async () => {
    const user = userEvent.setup()
    const { container } = await renderEditor()
    const editor = container.firstElementChild

    expectEditorFocusClasses(editor)

    for (const menu of ['Заголовок', 'Блок кода']) {
      await user.click(within(editor).getByRole('button', { name: menu }))
      expectEditorFocusClasses(editor)
      await user.click(within(editor).getByRole('button', { name: menu }))
    }

    await user.click(within(editor).getByRole('button', { name: 'Ссылка' }))
    expectEditorFocusClasses(editor)
  })
})

describe('Editor preview image paths and frontmatter', () => {
  async function preview(content, noteId = 'research/articles/note.md') {
    const result = render(Editor, { noteId, content })
    await userEvent.setup().click(screen.getByRole('button', { name: 'Предварительный просмотр' }))
    return result
  }

  it('previews multi-megabyte embedded images without overflowing the Markdown parser', async () => {
    const uri = 'data:image/gif;base64,' + 'Ab+/'.repeat(2 * 1024 * 1024)
    const { container } = await preview('![large](' + uri + ')\n\n# After the image')
    expect(container.querySelector('article img')).toHaveAttribute('src', uri)
    expect(container.querySelector('article h1')).toHaveTextContent('After the image')
  }, 20000)

  it('resolves nested images, legacy uploads and wiki links without changing external URLs', async () => {
    const { container } = await preview([
      '![clip](../../assets/images/clip.png)',
      '![same](./same.png)',
      '![upload](assets/images/upload.png)',
      '![[assets/images/wiki.png]]',
      '![[./wiki.png]]',
      '![web](https://example.com/a.png?x=1&y=2)',
      '![data](data:image/png;base64,AAAA)',
      '![raw](/api/raw?path=assets%2Fimages%2Fready.png)',
      '![escape](../../../escape.png)',
      '![scheme](javascript:evil)',
    ].join('\n\n'))
    const images = container.querySelector('article').querySelectorAll('img')
    const sources = [...images].map((image) => image.getAttribute('src'))
    expect(sources).toEqual([
      '/api/raw?path=assets%2Fimages%2Fclip.png',
      '/api/raw?path=research%2Farticles%2Fsame.png',
      '/api/raw?path=assets%2Fimages%2Fupload.png',
      '/api/raw?path=assets%2Fimages%2Fwiki.png',
      '/api/raw?path=.%2Fwiki.png',
      'https://example.com/a.png?x=1&y=2',
      'data:image/png;base64,AAAA',
      '/api/raw?path=assets%2Fimages%2Fready.png',
      null, null,
    ])
  })

  it('uses the current note path after switching notes while preview stays open', async () => {
    const content = '![same](./same.png)'
    const { container, rerender } = await preview(content)
    expect(container.querySelector('article img')).toHaveAttribute('src', '/api/raw?path=research%2Farticles%2Fsame.png')
    await rerender({ noteId: 'other/note.md', content })
    expect(container.querySelector('article img')).toHaveAttribute('src', '/api/raw?path=other%2Fsame.png')
  })

  it('renders frontmatter as exact literal text, including HTML-like title and quotes', async () => {
    const frontmatter = '  title: "<img src=x onerror=evil()> & <b>hello</b>"\nsource: \'<&>"\'\n  '
    const { container } = await preview(`---\n${frontmatter}\n---\n# Body`)
    const details = container.querySelector('article details')
    expect(details.querySelector('pre').textContent).toBe(frontmatter)
    expect(details.querySelector('img, b, [onerror]')).toBeNull()
    expect(container.querySelector('article h1')).toHaveTextContent('Body')
  })

  it('round-trips encoded filenames and escaped HTML image attributes without injecting API parameters', async () => {
    const { container } = await preview('<img src="./%E5%9B%BE%20a%2520.png?x=1&amp;path=outside#part" alt="&quot;&lt;alt&gt;" title="&quot; onerror=&quot;evil">')
    const image = container.querySelector('article img')
    const url = new URL(image.getAttribute('src'), 'http://localhost')
    expect([...url.searchParams.keys()]).toEqual(['path'])
    expect(url.searchParams.get('path')).toBe('research/articles/图 a%20.png?x=1&path=outside#part')
    expect(image.getAttribute('alt')).toBe('"<alt>')
    expect(image.getAttribute('title')).toBe('" onerror="evil')
    expect(image.hasAttribute('onerror')).toBe(false)
  })

  it('preserves leading blank lines inside frontmatter text', async () => {
    const frontmatter = '\n\ntitle: "<&>"\n'
    const { container } = await preview(`---\n${frontmatter}\n---\nBody`)
    expect(container.querySelector('article details pre').textContent).toBe(frontmatter)
  })

  it('keeps Markdown image title and alt text escaped while resolving its URL', async () => {
    const { container } = await preview('![&quot;&lt;alt&gt;](./a%20b%2520.png "&quot; onerror=&quot;evil")')
    const image = container.querySelector('article img')
    expect(image).toHaveAttribute('src', '/api/raw?path=research%2Farticles%2Fa%20b%2520.png')
    expect(image).toHaveAttribute('alt', '"<alt>')
    expect(image).toHaveAttribute('title', '" onerror="evil')
    expect(image.hasAttribute('onerror')).toBe(false)
  })

  it('retains highlighted code, interactive tasks and link attributes', async () => {
    const { container } = await preview('```js\nconst answer = 42\n```\n\n- [ ] task\n\n[link](https://example.com)')
    expect(container.querySelector('article code')).toHaveClass('hljs', 'language-js')
    expect(container.querySelector('article code span')).toBeInTheDocument()
    const checkbox = container.querySelector('article input[type="checkbox"]')
    expect(checkbox).not.toBeDisabled()
    expect(container.querySelector('article a')).toHaveAttribute('target', '_blank')
    expect(container.querySelector('article a')).toHaveAttribute('rel', 'noopener noreferrer')
  })
})

describe('Editor independent note sessions', () => {
  // jsdom has no layout metrics; CodeMirror measures ranges after undo redraws.
  beforeEach(() => {
    Range.prototype.getClientRects = () => []
    Range.prototype.getBoundingClientRect = () => ({ top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0 })
  })

  afterEach(() => {
    delete Range.prototype.getClientRects
    delete Range.prototype.getBoundingClientRect
  })

  it('restores per-note undo and selection after remount without retaining old callbacks', async () => {
    const { EditorView } = await import('@codemirror/view')
    const { undo } = await import('@codemirror/commands')
    const sessions = new Map()
    const first = render(Editor, { noteId: 'a.md', content: 'Alpha', sessions })
    const view = EditorView.findFromDOM(first.container.querySelector('.cm-editor'))
    view.dispatch({ changes: { from: 5, insert: ' changed' }, selection: { anchor: 3 } })
    first.unmount()
    const second = render(Editor, { noteId: 'b.md', content: 'Beta', sessions })
    second.unmount()
    const restored = render(Editor, { noteId: 'a.md', content: 'Alpha changed', sessions })
    const restoredView = EditorView.findFromDOM(restored.container.querySelector('.cm-editor'))
    expect(restoredView.state.selection.main.anchor).toBe(3)
    expect(undo(restoredView)).toBe(true)
    expect(restoredView.state.doc.toString()).toBe('Alpha')
    expect(restored.component.getPosition().anchor).toBeLessThanOrEqual(5)
    await userEvent.setup().click(screen.getByRole('button', { name: 'Предварительный просмотр' }))
    expect(restored.container.querySelector('article')).toHaveTextContent('Alpha')
    expect(restored.container.querySelector('article')).not.toHaveTextContent('changed')
  })

  it('discards stale undo and clamps persisted selection on external content changes', async () => {
    const { EditorView } = await import('@codemirror/view')
    const { undo } = await import('@codemirror/commands')
    const sessions = new Map()
    const first = render(Editor, { noteId: 'a.md', content: 'Long document', sessions })
    const view = EditorView.findFromDOM(first.container.querySelector('.cm-editor'))
    view.dispatch({ changes: { from: 13, insert: '!' }, selection: { anchor: 14 } })
    first.unmount()
    const restored = render(Editor, { noteId: 'a.md', content: 'New', sessions })
    const restoredView = EditorView.findFromDOM(restored.container.querySelector('.cm-editor'))
    expect(restoredView.state.doc.toString()).toBe('New')
    expect(restoredView.state.selection.main.anchor).toBe(3)
    expect(undo(restoredView)).toBe(false)
  })

  it('captures the previous note before switching content and restores independent modes', async () => {
    const sessions = new Map()
    const result = render(Editor, { noteId: 'a.md', content: 'Alpha', sessions })
    await userEvent.setup().click(screen.getByRole('button', { name: 'Предварительный просмотр' }))
    await result.rerender({ noteId: 'b.md', content: 'Beta', sessions })
    expect(sessions.get('a.md').state.doc.toString()).toBe('Alpha')
    await result.rerender({ noteId: 'a.md', content: 'Alpha', sessions })
    expect(result.container.querySelector('article')).toHaveTextContent('Alpha')
    await result.rerender({ visible: false })
    expect(result.container.querySelector('article')).toBeNull()
    await result.rerender({ visible: true })
    expect(result.container.querySelector('article')).toHaveTextContent('Alpha')
  })

  it('keeps undo isolated when switching notes in one view and resets externally replaced content', async () => {
    const { EditorView } = await import('@codemirror/view')
    const { undo } = await import('@codemirror/commands')
    const sessions = new Map()
    const result = render(Editor, { noteId: 'a.md', content: 'Alpha', sessions })
    const view = EditorView.findFromDOM(result.container.querySelector('.cm-editor'))
    view.dispatch({ changes: { from: 5, insert: ' changed' } })
    await result.rerender({ noteId: 'b.md', content: 'Beta', sessions })
    expect(undo(view)).toBe(false)
    view.dispatch({ changes: { from: 4, insert: ' changed' } })
    await result.rerender({ noteId: 'a.md', content: 'Alpha changed', sessions })
    expect(undo(view)).toBe(true)
    expect(view.state.doc.toString()).toBe('Alpha')
    await result.rerender({ content: 'External' })
    expect(view.state.doc.toString()).toBe('External')
    expect(undo(view)).toBe(false)
  })

  it('restores preview scroll after image load and ignores an old note image completing later', async () => {
    const result = render(Editor, {
      noteId: 'a.md', content: '![image](./same.png)',
      position: { mode: 'preview', preview_scroll: 42, source_scroll: 30 },
    })
    await waitFor(() => expect(result.container.querySelector('article')?.parentElement.scrollTop).toBe(42))
    const oldImage = result.container.querySelector('article img')
    const preview = oldImage.closest('article').parentElement
    preview.scrollTop = 0
    oldImage.dispatchEvent(new Event('load'))
    expect(preview.scrollTop).toBe(42)
    await result.rerender({ noteId: 'b.md', content: 'Beta', position: { mode: 'preview', preview_scroll: 7 } })
    const currentPreview = result.container.querySelector('article').parentElement
    await waitFor(() => expect(currentPreview.scrollTop).toBe(7))
    oldImage.dispatchEvent(new Event('error'))
    expect(currentPreview.scrollTop).toBe(7)
  })

  it('stops delayed preview scroll restoration once the user scrolls', async () => {
    const result = render(Editor, {
      noteId: 'a.md', content: '![image](./same.png)',
      position: { mode: 'preview', preview_scroll: 42 },
    })
    await waitFor(() => expect(result.container.querySelector('article')?.parentElement.scrollTop).toBe(42))
    const image = result.container.querySelector('article img')
    const preview = image.closest('article').parentElement
    preview.dispatchEvent(new WheelEvent('wheel', { bubbles: true }))
    preview.scrollTop = 90
    image.dispatchEvent(new Event('load'))
    expect(preview.scrollTop).toBe(90)
  })

  it('restores persisted preview and source positions and reports cursor changes', async () => {
    const { EditorView } = await import('@codemirror/view')
    const onPositionChange = vi.fn()
    const result = render(Editor, {
      noteId: 'a.md', content: 'Alpha',
      position: { anchor: 90, head: 2, source_scroll: 30, preview_scroll: 42, mode: 'preview' },
      onPositionChange,
    })
    await waitFor(() => expect(result.container.querySelector('article')).toBeInTheDocument())
    const view = EditorView.findFromDOM(result.container.querySelector('.cm-editor'))
    expect(view.state.selection.main.anchor).toBe(5)
    expect(view.state.selection.main.head).toBe(2)
    expect(result.component.getPosition().mode).toBe('preview')
    view.dispatch({ selection: { anchor: 1 } })
    expect(onPositionChange).toHaveBeenLastCalledWith(expect.objectContaining({ anchor: 1, head: 1 }))
  })
})
