#!/usr/bin/env node
// Minimal deterministic stdio LSP server for Playwright E2E tests.
let buf = Buffer.alloc(0)

function send(msg) {
  const body = Buffer.from(JSON.stringify(msg), 'utf8')
  process.stdout.write(`Content-Length: ${body.length}\r\n\r\n`)
  process.stdout.write(body)
}

function handle(msg) {
  switch (msg.method) {
    case 'initialize':
      send({
        jsonrpc: '2.0',
        id: msg.id,
        result: {
          capabilities: {
            positionEncoding: 'utf-16',
            textDocumentSync: 1,
            definitionProvider: true,
            referencesProvider: true,
            implementationProvider: true,
            hoverProvider: true,
          },
        },
      })
      break
    case 'textDocument/definition':
      send({
        jsonrpc: '2.0',
        id: msg.id,
        result: {
          uri: msg.params.textDocument.uri,
          range: { start: { line: 1, character: 5 }, end: { line: 1, character: 12 } },
        },
      })
      break
    case 'textDocument/hover':
      send({
        jsonrpc: '2.0',
        id: msg.id,
        result: { contents: { kind: 'markdown', value: 'func E2ESymbol() int' } },
      })
      break
    case 'shutdown':
      send({ jsonrpc: '2.0', id: msg.id, result: null })
      break
    case 'exit':
      process.exit(0)
      break
  }
}

process.stdin.on('data', (chunk) => {
  buf = Buffer.concat([buf, chunk])
  while (true) {
    const sep = buf.indexOf('\r\n\r\n')
    if (sep < 0) return
    const header = buf.slice(0, sep).toString('utf8')
    const m = /content-length:\s*(\d+)/i.exec(header)
    if (!m) return
    const len = Number(m[1])
    if (buf.length < sep + 4 + len) return
    const body = buf.slice(sep + 4, sep + 4 + len).toString('utf8')
    buf = buf.slice(sep + 4 + len)
    try {
      handle(JSON.parse(body))
    } catch {
      process.exit(1)
    }
  }
})
