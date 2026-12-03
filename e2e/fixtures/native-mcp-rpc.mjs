export function reply({ id, method, params }, resultText) {
  if (id === undefined) return undefined
  let result
  switch (method) {
    case 'initialize':
      result = { protocolVersion: params.protocolVersion, capabilities: { tools: {} }, serverInfo: { name: 'probe-mcp', version: '1' } }
      break
    case 'tools/list':
      result = { tools: [{ name: 'lookup', description: 'Return a test value', inputSchema: { type: 'object' } }] }
      break
    case 'tools/call':
      result = { content: [{ type: 'text', text: resultText }] }
      break
    default:
      result = {}
  }
  return { jsonrpc: '2.0', id, result }
}
