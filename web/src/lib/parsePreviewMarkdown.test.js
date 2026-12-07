import { describe, expect, it } from 'vitest'
import { Marked } from 'marked'
import { parsePreviewMarkdown } from './parsePreviewMarkdown.js'

describe('preview embedded image payloads', () => {
  it('preserves image references, literal code and text without consuming source tokens', () => {
    const uri = 'data:image/png;base64,' + 'Ab+/'.repeat(8192)
    const source = [
      'IGONOTESBASE64PAYLOAD0END',
      '![reference][image]',
      '[image]: ' + uri,
      '`' + uri + '`',
      '```text\n' + uri + '\n```',
    ].join('\n\n')
    const template = document.createElement('template')
    template.innerHTML = parsePreviewMarkdown(new Marked(), source)
    expect(template.content.querySelector('img').getAttribute('src') === uri).toBe(true)
    expect([...template.content.querySelectorAll('code')].map(e => e.textContent.trim())).toEqual([uri, uri])
    expect(template.content.textContent).toContain('IGONOTESBASE64PAYLOAD0END')
  })

  it('leaves normal Markdown and small data URLs identical to Marked', () => {
    const source = '# Title\n\n- [x] task\n\n![small](DATA:image/png;BASE64,AAAA)\n\n[link](https://example.test/)'
    expect(parsePreviewMarkdown(new Marked(), source)).toBe(new Marked().parse(source))
  })
})
