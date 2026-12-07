import { describe, it, expect } from 'vitest'
import { sourceRangeToEditor, snippetParts } from './search.js'

describe('search source ranges', () => {
  it('maps raw UTF-16 offsets across CRLF while preserving emoji and Cyrillic', () => {
    const source = '😀\r\nПривет\r\nмир'
    expect(sourceRangeToEditor(source, { from: 4, to: 10 })).toEqual({ anchor: 3, head: 9 })
    expect(sourceRangeToEditor(source, { from: 12, to: 15 })).toEqual({ anchor: 10, head: 13 })
  })
  it('maps a literal LF inside a CRLF pair to the editor newline', () => {
    expect(sourceRangeToEditor('a\r\nb', { from: 2, to: 3 })).toEqual({ anchor: 1, head: 2 })
  })
  it('rejects invalid source ranges before changing the editor', () => {
    expect(() => sourceRangeToEditor('text', { from: 1, to: 9 })).toThrow()
  })
  it('splits untrusted snippets into plain text and marked UTF-16 ranges', () => {
    expect(snippetParts('<script>😀</script>', [{ from: 8, to: 10 }])).toEqual([
      { text: '<script>', marked: false }, { text: '😀', marked: true }, { text: '</script>', marked: false },
    ])
  })
})
