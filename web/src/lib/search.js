// Server offsets count UTF-16 in the saved source; CodeMirror normalizes line breaks.
export function sourceRangeToEditor(source, range) {
  if (!Number.isInteger(range?.from) || !Number.isInteger(range?.to)
    || range.from < 0 || range.to < range.from || range.to > source.length) {
    throw new Error('Некорректный диапазон совпадения')
  }
  const offset = (position) => source.slice(0, position).replace(/\r\n?/g, '\n').length
  const start = source[range.from] === '\n' && source[range.from - 1] === '\r' ? range.from - 1 : range.from
  return { anchor: offset(start), head: offset(range.to) }
}

export function snippetParts(text, ranges = []) {
  const parts = []
  let position = 0
  for (const range of ranges) {
    if (!Number.isInteger(range.from) || !Number.isInteger(range.to)
      || range.from < position || range.to <= range.from || range.to > text.length) continue
    if (range.from > position) parts.push({ text: text.slice(position, range.from), marked: false })
    parts.push({ text: text.slice(range.from, range.to), marked: true })
    position = range.to
  }
  if (position < text.length) parts.push({ text: text.slice(position), marked: false })
  return parts
}
