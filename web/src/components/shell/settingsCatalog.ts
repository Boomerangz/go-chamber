import { Bell, Bot, Cpu, FolderGit2, MessageSquare, Palette, SquareTerminal } from 'lucide-react'

export type NativeSettingsTab = 'runtime' | 'skills' | 'mcp' | 'hooks' | 'presets' | 'integrations'

export const nativeTabs: { id: NativeSettingsTab; label: string }[] = [
  { id: 'runtime', label: 'Runtime & Compact' },
  { id: 'skills', label: 'Skills' },
  { id: 'mcp', label: 'MCP' },
  { id: 'hooks', label: 'Hooks' },
  { id: 'presets', label: 'Presets' },
  { id: 'integrations', label: 'Permissions & Tools' },
]

type Setting = [id: string, label: string, keywords?: string, tab?: NativeSettingsTab]

const items = (...settings: Setting[]) => settings

export const settingsPages = {
  appearance: { title: 'Appearance', description: 'Theme, text and reading layout', scope: 'This browser · Applies immediately', icon: Palette, items: items(
    ['theme', 'Color mode', 'theme sheet dark light system'],
    ['color-scheme', 'Color scheme', 'palette theme'],
    ['agent-icons', 'Agent icons', 'monochrome avatar'],
    ['text-size', 'Text size', 'font scale'],
    ['wide-transcript', 'Wide transcript', 'chat width layout'],
    ['font-smoothing', 'System font smoothing', 'antialiasing appearance'],
  ) },
  chat: { title: 'Chat', description: 'Transcript and attachments', scope: 'This browser · Transcript changes apply immediately', icon: MessageSquare, items: items(
    ['hooks', 'Hooks', 'transcript errors blocked failed events'],
    ['office-documents', 'Office documents', 'attachments docx xlsx convert original'],
  ) },
  agents: { title: 'Agents & models', description: 'Defaults, models, accounts and usage', scope: 'This server', icon: Bot, items: items(
    ['chat-defaults', 'Chat defaults', 'new agent model provider reasoning effort'],
    ['cli-env', 'CLI environment variables', 'cli environment variables env proxy base url token api key secret claude codex opencode antigravity'],
    ['native-model-profiles', 'Native model profiles', 'native model profiles preferred step limit'],
    ['native-model-defaults', 'Native model defaults', 'native model defaults personal project'],
    ['accounts', 'Accounts & quotas', 'connect sign in login providers cli subscription native codex gateway proxy'],
    ['usage', 'Native usage', 'tokens costs history'],
  ) },
  native: { title: 'Native agent', description: 'Runtime, auto-compact, skills, MCP, hooks and presets', scope: 'This server · Personal or active project', icon: Cpu, items: items(
    ['turn-limit', 'Maximum steps per turn', 'native runtime limit tool calls retry persistent shell goal continuations attempts', 'runtime'],
    ['auto-compact', 'Auto-compact', 'native compaction threshold context window clear tool outputs', 'runtime'],
    ['skills', 'Native skills', 'skill catalog SKILL.md enable disable', 'skills'],
    ['mcp', 'MCP servers', 'tools integrations model context protocol inspect oauth', 'mcp'],
    ['native-hooks', 'Native command hooks', 'hooks lifecycle tool before after turn step glob filter test', 'hooks'],
    ['agent-presets', 'Agent presets', 'native persona tool sets tools commands hooks', 'presets'],
    ['permissions', 'Native permission rules', 'security tool access approval allow deny', 'integrations'],
    ['web', 'Native web access', 'web search fetch provider credentials', 'integrations'],
    ['lsp', 'Language servers (LSP)', 'language server go to definition references hover implementation code navigation', 'integrations'],
  ) },
  terminal: { title: 'Terminal & keyboard', description: 'Fonts, transport and keyboard shortcuts', scope: 'This browser and server', icon: SquareTerminal, items: items(
    ['terminal-font', 'Terminal font', 'family typeface monospace'],
    ['terminal-font-size', 'Terminal font size', 'scale zoom pixels'],
    ['terminal-smoothing', 'Terminal font smoothing', 'antialiasing'],
    ['terminal-webrtc', 'WebRTC', 'terminal transport network interface ice stun turn websocket'],
    ['single-key-shortcuts', 'Single-key shortcuts', 'keyboard hotkeys character keys'],
    ['keyboard-shortcuts', 'Keyboard shortcuts', 'help hotkeys key bindings'],
  ) },
  notifications: { title: 'Notifications', description: 'Browser alerts and chimes', scope: 'This browser', icon: Bell, items: items(
    ['push', 'Web push', 'notifications alerts background permissions https'],
    ['sounds', 'Chimes', 'notification sounds audio'],
  ) },
  projects: { title: 'Projects & automation', description: 'Goals and changes walkthrough', scope: 'This browser · Defaults for new goals and walkthroughs', icon: FolderGit2, items: items(
    ['goal-budget', 'Default goal token budget', 'native goals tokens limit'],
    ['walkthrough-model', 'Default walkthrough model', 'changes diff review'],
  ) },
}

export type SettingsPageId = keyof typeof settingsPages
export const pageIds = Object.keys(settingsPages) as SettingsPageId[]

export function searchSettings(query: string) {
  const normalized = query.toLowerCase().trim()
  if (!normalized) return []
  const terms = normalized.split(/\s+/)
  return pageIds.flatMap((page) => settingsPages[page].items.flatMap(([id, label, keywords, tab]) => {
    const title = label.toLowerCase()
    const searchable = `${title} ${keywords ?? ''}`
    return terms.every((term) => searchable.includes(term))
      ? [{ page, id, label, tab, rank: title.includes(normalized) ? 0 : terms.every((term) => title.includes(term)) ? 1 : 2 }]
      : []
  })).sort((a, b) => a.rank - b.rank)
}
