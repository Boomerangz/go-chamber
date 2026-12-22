import { defineConfig, devices } from '@playwright/test'
import path from 'node:path'

// E2E runs the real binary (make build) against a throwaway data dir with a
// fixed token. Agent CLIs are replaced by fakes from testutil/ (PATH override)
// so scenarios are deterministic and don't spend subscription quota.
const port = Number(process.env.E2E_PORT) || 7788
export const token = 'e2e-token'
const channel = process.env.E2E_CHANNEL || 'chrome'
const repoRoot = path.resolve(process.cwd(), '..')
const fakesPath = path.join(repoRoot, 'bin', 'fakes')
const gitHostFakes = path.join(repoRoot, 'e2e', 'fixtures', 'git-hosts')
const idleTimeout = process.env.E2E_IDLE_TIMEOUT || '15m'
export const e2eServerBinary = process.env.GO_CHAMBER_E2E_BINARY || path.join(repoRoot, 'bin', 'go-chamber')

export default defineConfig({
  testDir: './tests',
  fullyParallel: false,
  workers: 2,
  retries: 0,
  use: { baseURL: `http://127.0.0.1:${port}`, trace: 'retain-on-failure' },
  // The installed Google Chrome runs the suite, so a Playwright upgrade or a
  // cleared cache never needs a browser download. E2E_CHANNEL=chromium picks
  // Playwright's own build (after `npx playwright install chromium`).
  projects: [
    { name: 'desktop', use: { ...devices['Desktop Chrome'], channel } },
    { name: 'mobile', use: { ...devices['Pixel 7'], channel } },
  ],
  webServer: [{command: `node fixtures/native-provider.mjs ${port+1}`, url: `http://127.0.0.1:${port+1}/health`, reuseExistingServer:false}, {
    command: `rm -rf .data && mkdir -p .data && echo ${token} > .data/token && mkdir -p .data/claude && cp -R fixtures/claude-projects .data/claude/projects && GO_CHAMBER_MCP_OAUTH_ALLOW_LOOPBACK=1 OPENROUTER_API_KEY=e2e-native FAKEOPENCODE_DATA=.data/opencode FAKEAGY_DATA=.data/agy CLAUDE_CONFIG_DIR=.data/claude SHELL=/bin/sh PATH="${gitHostFakes}:${fakesPath}:$PATH" exec "$GO_CHAMBER_E2E_BINARY" -addr 127.0.0.1:${port} -data .data -idle-timeout ${idleTimeout} -git-merge-watch-interval 500ms -tmux=false -native-read-only-shell -native-openrouter-url http://127.0.0.1:${port+1}`,
    env: { GO_CHAMBER_E2E_BINARY: e2eServerBinary, CODEX_HOME: path.join(repoRoot, 'e2e', '.data', 'codex') },
    // A coverage-instrumented Go process writes counters when it shuts down.
    ...(process.env.GOCOVERDIR && { gracefulShutdown: { signal: 'SIGTERM', timeout: 15_000 } }),
    url: `http://127.0.0.1:${port}/api/health`,
    // Answers 401 without a token, which Playwright counts as ready.
    reuseExistingServer: false,
    timeout: 15_000,
  }],
})
