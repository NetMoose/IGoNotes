// Keep large embedded image payloads out of Marked's backtracking block regexes.
// Tokens retain the data-URL syntax; restore the unchanged, HTML-safe Base64
// alphabet after parsing, including occurrences in code or reference images.
export function parsePreviewMarkdown(marked, source) {
  let prefix = 'IGONOTESBASE64PAYLOAD';
  while (source.includes(prefix)) prefix += 'X';
  const payloads = [];
  const compact = source.replace(/(data:image\/[a-z\d.+-]+;base64,)([a-z\d+/=]+)/gi, (url, header, payload) => {
    if (payload.length < 16384) return url;
    const index = payloads.push(payload) - 1;
    return `${header}${prefix}${index}END`;
  });
  const html = marked.parse(compact);
  return payloads.length
    ? html.replace(new RegExp(`${prefix}(\\d+)END`, 'g'), (_, index) => payloads[Number(index)])
    : html;
}
