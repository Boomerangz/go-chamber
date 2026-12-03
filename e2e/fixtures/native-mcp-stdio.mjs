import { createInterface } from 'node:readline'
import { reply } from './native-mcp-rpc.mjs'

const lines = createInterface({ input: process.stdin })
lines.on('line', (line) => {
  const response = reply(JSON.parse(line), process.argv[2])
  if (response) process.stdout.write(JSON.stringify(response) + '\n')
})
