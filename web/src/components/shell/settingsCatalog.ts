import { Bell, Bot, FolderGit2, MessageSquare, Palette, Plug, SquareTerminal } from 'lucide-react'

type Setting = [id: string, label: string, keywords?: string]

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
  agents: { title: 'Agents & models', description: 'Defaults, runtime limits and accounts', scope: 'This server', icon: Bot, items: items(
    ['chat-defaults', 'Chat defaults', 'new agent model provider reasoning effort'],
    ['agent-presets', 'Agent presets', 'native persona tool sets tools commands hooks'],
    ['turn-limit', 'Maximum steps per turn', 'native runtime limit tool calls retry'],
    ['native-model-profiles', 'Native model profiles', 'native model profiles preferred step limit'],
    ['native-model-defaults', 'Native model defaults', 'native model defaults personal project'],
    ['accounts', 'Accounts & quotas', 'connect sign in login providers cli subscription native codex gateway proxy'],
    ['usage', 'Native usage', 'tokens costs history'],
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
  integrations: { title: 'Integrations & permissions', description: 'MCP, LSP servers and Native access rules', scope: 'This server · Personal or active project', icon: Plug, items: items(
    ['mcp', 'MCP servers', 'tools integrations model context protocol'],
    ['lsp', 'Language servers (LSP)', 'language server go to definition references hover implementation code navigation'],
    ['permissions', 'Native permission rules', 'security tool access approval allow deny'],
    ['web', 'Native web access', 'web search fetch provider credentials'],
    ['skills', 'Native skills', 'skill catalog SKILL.md'],
  ) },
}

export type SettingsPageId = keyof typeof settingsPages
export const pageIds = Object.keys(settingsPages) as SettingsPageId[]

export function searchSettings(query: string) {
  const normalized = query.toLowerCase().trim()
  if (!normalized) return []
  const terms = normalized.split(/\s+/)
  return pageIds.flatMap((page) => settingsPages[page].items.flatMap(([id, label, keywords]) => {
    const title = label.toLowerCase()
    const searchable = `${title} ${keywords ?? ''}`
    return terms.every((term) => searchable.includes(term))
      ? [{ page, id, label, rank: title.includes(normalized) ? 0 : terms.every((term) => title.includes(term)) ? 1 : 2 }]
      : []
  })).sort((a, b) => a.rank - b.rank)
}
