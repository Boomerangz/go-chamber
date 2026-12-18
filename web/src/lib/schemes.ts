// A colour scheme is a pair of palettes, one for each sheet. The default,
// Chamber, is the stylesheet's own and has no palette here; every other
// scheme is written onto the page's root as the same tokens the stylesheet
// declares, so nothing else in the app knows schemes exist.
//
// A palette may optionally declare a `chrome` frame: a bold, saturated surface
// for the topbar, sidebar, and dock rail that wraps a crisp, neutral reading
// sheet (inspired by framed workspace themes).
export interface ChromePalette {
  bg: string
  hover: string
  ink: string
  ink2: string
  rule: string
}

export interface Palette {
  paper: string
  paper2: string
  paper3: string
  ink: string
  ink2: string
  ink3: string
  rule: string
  ruleStrong: string
  act: string
  actInk: string
  req: string
  bad: string
  chrome?: ChromePalette
}

export interface Scheme {
  id: string
  name: string
  light: Palette
  dark: Palette
}

export const DEFAULT_SCHEME = 'chamber'

// CHAMBER_PALETTE mirrors the default stylesheet tokens in index.css so the
// Settings preview card always shows Chamber's own colours (and tests guard it).
export const CHAMBER_PALETTE: { light: Palette; dark: Palette } = {
  light: { paper: '#faf9f5', paper2: '#f2f0ea', paper3: '#e7e4dc', ink: '#252420', ink2: '#55534c', ink3: '#6a675f', rule: '#e5e1d8', ruleStrong: '#c7c2b7', act: '#3550b8', actInk: '#ffffff', req: '#925400', bad: '#b82a22' },
  dark: { paper: '#141413', paper2: '#1c1b19', paper3: '#252421', ink: '#e2ddd4', ink2: '#aca79d', ink3: '#8e8980', rule: '#2a2926', ruleStrong: '#4a4741', act: '#9aa8e6', actInk: '#141413', req: '#e5a840', bad: '#f07c6c' },
}

export const schemes: Scheme[] = [
  // Calm & classic full-sheet schemes
  {
    id: 'graphite',
    name: 'Graphite',
    light: { paper: '#ffffff', paper2: '#f5f5f7', paper3: '#eaeaf0', ink: '#18181b', ink2: '#4b4b53', ink3: '#686873', rule: '#e6e6ec', ruleStrong: '#c9c9d4', act: '#4654d1', actInk: '#ffffff', req: '#945200', bad: '#c22b2b' },
    dark: { paper: '#111215', paper2: '#18191d', paper3: '#22242a', ink: '#ececf0', ink2: '#a8a9b4', ink3: '#878896', rule: '#262830', ruleStrong: '#444754', act: '#8f9bff', actInk: '#111215', req: '#e6a83e', bad: '#f27878' },
  },
  {
    id: 'slate',
    name: 'Slate',
    light: { paper: '#fbfcfe', paper2: '#f1f4f9', paper3: '#e4e9f2', ink: '#161f2e', ink2: '#445066', ink3: '#5d6a82', rule: '#dfe5ef', ruleStrong: '#bec8d8', act: '#1b64d2', actInk: '#ffffff', req: '#8f5500', bad: '#c02d3a' },
    dark: { paper: '#0e1116', paper2: '#151a22', paper3: '#1e2530', ink: '#e2e8f0', ink2: '#9fb0c6', ink3: '#7f92ab', rule: '#242c38', ruleStrong: '#424f63', act: '#6cb2ff', actInk: '#0e1116', req: '#e3ac45', bad: '#f47b86' },
  },
  {
    id: 'everforest',
    name: 'Everforest',
    light: { paper: '#f9faf5', paper2: '#eff2e8', paper3: '#e3e7da', ink: '#252e27', ink2: '#4d5950', ink3: '#637065', rule: '#dfe4d6', ruleStrong: '#bdc5b3', act: '#2f7254', actInk: '#ffffff', req: '#8c5600', bad: '#b53835' },
    dark: { paper: '#181e1b', paper2: '#202824', paper3: '#29332e', ink: '#dde4d8', ink2: '#a5b2a0', ink3: '#879683', rule: '#2d3832', ruleStrong: '#4c5c53', act: '#85c79e', actInk: '#181e1b', req: '#deb057', bad: '#e87e7a' },
  },
  {
    id: 'nord',
    name: 'Nord',
    light: { paper: '#f7f9fc', paper2: '#edf1f7', paper3: '#e1e7f0', ink: '#252c38', ink2: '#465166', ink3: '#5d6a80', rule: '#dde3ed', ruleStrong: '#bcc6d6', act: '#375f8c', actInk: '#ffffff', req: '#8a5800', bad: '#ae3441' },
    dark: { paper: '#222732', paper2: '#2a303d', paper3: '#333a49', ink: '#e2e7f0', ink2: '#adb7c9', ink3: '#8e9ab0', rule: '#373f50', ruleStrong: '#56627a', act: '#88c0d0', actInk: '#222732', req: '#ebcb8b', bad: '#e8838e' },
  },
  {
    id: 'solarized',
    name: 'Solarized',
    light: { paper: '#fdf6e3', paper2: '#eee8d5', paper3: '#e3dcc6', ink: '#073642', ink2: '#42585f', ink3: '#586d74', rule: '#e2dac2', ruleStrong: '#b5b8b0', act: '#1d6aa5', actInk: '#fdf6e3', req: '#7d5a00', bad: '#bd2f2a' },
    dark: { paper: '#002b36', paper2: '#073642', paper3: '#0e4452', ink: '#b2c4c4', ink2: '#93a5a6', ink3: '#7f9599', rule: '#134957', ruleStrong: '#3b646e', act: '#4aa3e0', actInk: '#002b36', req: '#d8a520', bad: '#f07872' },
  },
  {
    id: 'catppuccin',
    name: 'Catppuccin',
    light: { paper: '#f8f9fc', paper2: '#eef0f6', paper3: '#e2e5ef', ink: '#343752', ink2: '#555873', ink3: '#676a85', rule: '#dfe2ec', ruleStrong: '#bfc4d6', act: '#335ce0', actInk: '#ffffff', req: '#915200', bad: '#c22446' },
    dark: { paper: '#181825', paper2: '#1f1f30', paper3: '#29293e', ink: '#cdd6f4', ink2: '#a8b1d4', ink3: '#8c94b8', rule: '#2e2f44', ruleStrong: '#4f5270', act: '#89b4fa', actInk: '#181825', req: '#f2c777', bad: '#f38ba8' },
  },
  {
    id: 'rose-pine',
    name: 'Rosé Pine',
    light: { paper: '#fbf7f3', paper2: '#f3ece6', paper3: '#e8dfd8', ink: '#3e3857', ink2: '#5a5473', ink3: '#6e6885', rule: '#e7ddd5', ruleStrong: '#c9bdb5', act: '#6d4fa0', actInk: '#ffffff', req: '#8f5408', bad: '#ad3858' },
    dark: { paper: '#191724', paper2: '#211f30', paper3: '#2b283d', ink: '#e2e0f5', ink2: '#b3aec9', ink3: '#948fb0', rule: '#302c45', ruleStrong: '#544f70', act: '#c4a7e7', actInk: '#191724', req: '#f6c177', bad: '#eb6f92' },
  },

  // Color-frame schemes (saturated chrome wrapping a crisp reading sheet)
  {
    id: 'lime',
    name: 'Lime',
    light: {
      paper: '#fbfdf8', paper2: '#f1f6ea', paper3: '#e3ecd7',
      ink: '#1c2610', ink2: '#445432', ink3: '#596b45',
      rule: '#dde6d1', ruleStrong: '#b9c9a6',
      act: '#326e12', actInk: '#ffffff', req: '#8c5000', bad: '#bd242e',
      chrome: { bg: '#a3d362', hover: '#91c44f', ink: '#172606', ink2: '#29400e', rule: '#89ba4a' },
    },
    dark: {
      paper: '#121510', paper2: '#1a1f17', paper3: '#242b20',
      ink: '#e6efe0', ink2: '#adc29f', ink3: '#8ea680',
      rule: '#293224', ruleStrong: '#48593f',
      act: '#9be05a', actInk: '#121c08', req: '#ebb64d', bad: '#f27d7d',
      chrome: { bg: '#273d17', hover: '#334f1f', ink: '#eefade', ink2: '#c2deaa', rule: '#3c5c25' },
    },
  },
  {
    id: 'mustard',
    name: 'Mustard',
    light: {
      paper: '#fdfcf7', paper2: '#f7f3e4', paper3: '#ece4ca',
      ink: '#29200b', ink2: '#574824', ink3: '#6e5d35',
      rule: '#e8dfc5', ruleStrong: '#ccbe97',
      act: '#8a5200', actInk: '#ffffff', req: '#8f4c00', bad: '#bd2429',
      chrome: { bg: '#f2cf5c', hover: '#e6bf43', ink: '#261b02', ink2: '#453308', rule: '#dbb43b' },
    },
    dark: {
      paper: '#16140f', paper2: '#1f1c15', paper3: '#2b271d',
      ink: '#f2ead8', ink2: '#c4b698', ink3: '#a69777',
      rule: '#332d21', ruleStrong: '#594e38',
      act: '#f5c84c', actInk: '#211703', req: '#f2a944', bad: '#f27d7a',
      chrome: { bg: '#47350e', hover: '#594313', ink: '#fff6db', ink2: '#e8d299', rule: '#6b521a' },
    },
  },
  {
    id: 'tangerine',
    name: 'Tangerine',
    light: {
      paper: '#fffbf8', paper2: '#f9efe8', paper3: '#f0dfd3',
      ink: '#2e170e', ink2: '#5e3c2e', ink3: '#754f40',
      rule: '#ebd9cc', ruleStrong: '#cfaea0',
      act: '#bd3c0c', actInk: '#ffffff', req: '#8f4e00', bad: '#ba1f36',
      chrome: { bg: '#f7ad86', hover: '#ed9a6f', ink: '#2e1003', ink2: '#4d1f0a', rule: '#e08b60' },
    },
    dark: {
      paper: '#171210', paper2: '#211916', paper3: '#2e231e',
      ink: '#f5e8e1', ink2: '#c7ada0', ink3: '#ab8e80',
      rule: '#362822', ruleStrong: '#5c443a',
      act: '#ff915c', actInk: '#260f05', req: '#f5be56', bad: '#ff7a88',
      chrome: { bg: '#522316', hover: '#662d1d', ink: '#ffede6', ink2: '#ebbfb0', rule: '#783826' },
    },
  },
  {
    id: 'blossom',
    name: 'Blossom',
    light: {
      paper: '#fffbfd', paper2: '#f9eff4', paper3: '#f0dee7',
      ink: '#2e1221', ink2: '#5e364b', ink3: '#754960',
      rule: '#ecd8e2', ruleStrong: '#d1aebf',
      act: '#b81d68', actInk: '#ffffff', req: '#8f4e00', bad: '#b81c36',
      chrome: { bg: '#f5bdd1', hover: '#eba7bf', ink: '#300c1b', ink2: '#521a32', rule: '#de95b0' },
    },
    dark: {
      paper: '#171115', paper2: '#21181e', paper3: '#2e222a',
      ink: '#f5e6ef', ink2: '#c9acc0', ink3: '#ad8ea3',
      rule: '#362630', ruleStrong: '#5e4354',
      act: '#ff80bf', actInk: '#290b1a', req: '#f5c25b', bad: '#ff788a',
      chrome: { bg: '#4d1c34', hover: '#612442', ink: '#ffebf5', ink2: '#ebb8d2', rule: '#732d50' },
    },
  },
  {
    id: 'lavender',
    name: 'Lavender',
    light: {
      paper: '#fcfbff', paper2: '#f3f0fa', paper3: '#e5dff5',
      ink: '#1e1633', ink2: '#4b406b', ink3: '#615585',
      rule: '#e1daf0', ruleStrong: '#beb2db',
      act: '#6d32d6', actInk: '#ffffff', req: '#8f4e00', bad: '#bd1f54',
      chrome: { bg: '#c9b3ed', hover: '#b89ee3', ink: '#1c0e38', ink2: '#341e5e', rule: '#a88bd6' },
    },
    dark: {
      paper: '#13111a', paper2: '#1c1926', paper3: '#272336',
      ink: '#ece8fa', ink2: '#b7aed4', ink3: '#998eb8',
      rule: '#2e2940', ruleStrong: '#514870',
      act: '#c494ff', actInk: '#1a0e30', req: '#f5c25b', bad: '#ff789c',
      chrome: { bg: '#36205c', hover: '#452a73', ink: '#f4edff', ink2: '#cfbff0', rule: '#55368a' },
    },
  },
  {
    id: 'sky',
    name: 'Sky',
    light: {
      paper: '#fafcff', paper2: '#eef4fb', paper3: '#dde8f5',
      ink: '#112038', ink2: '#3b5070', ink3: '#50678a',
      rule: '#d7e3f2', ruleStrong: '#adc3de',
      act: '#1657cc', actInk: '#ffffff', req: '#8f4f00', bad: '#bd2241',
      chrome: { bg: '#a4cff5', hover: '#8ec0ed', ink: '#091c38', ink2: '#19355e', rule: '#7cb2e3' },
    },
    dark: {
      paper: '#0f131a', paper2: '#161c26', paper3: '#202938',
      ink: '#e6effa', ink2: '#a8bbd6', ink3: '#899fbd',
      rule: '#263142', ruleStrong: '#445773',
      act: '#6bb8ff', actInk: '#0b1729', req: '#f2c14e', bad: '#ff7a8f',
      chrome: { bg: '#18335e', hover: '#204278', ink: '#ebf4ff', ink2: '#b8d3f7', rule: '#2b528f' },
    },
  },
  {
    id: 'aqua',
    name: 'Aqua',
    light: {
      paper: '#f8fdfd', paper2: '#ebf6f6', paper3: '#d9eded',
      ink: '#0c282b', ink2: '#35575b', ink3: '#4a6e73',
      rule: '#d2e8e8', ruleStrong: '#a2c9c9',
      act: '#067073', actInk: '#ffffff', req: '#8f4f00', bad: '#bd2438',
      chrome: { bg: '#82d5dc', hover: '#6ac8d0', ink: '#052529', ink2: '#103e45', rule: '#59bac2' },
    },
    dark: {
      paper: '#0d1517', paper2: '#131f22', paper3: '#1c2d31',
      ink: '#e2f5f5', ink2: '#9fc4c4', ink3: '#80a8a8',
      rule: '#22363b', ruleStrong: '#3f6169',
      act: '#45e0d8', actInk: '#072022', req: '#f2c24e', bad: '#ff7d82',
      chrome: { bg: '#113e45', hover: '#185059', ink: '#e6fcfc', ink2: '#b0e3e6', rule: '#22636e' },
    },
  },
  {
    id: 'denim',
    name: 'Denim',
    light: {
      paper: '#fafbfe', paper2: '#eff2f7', paper3: '#e1e7f0',
      ink: '#162033', ink2: '#425069', ink3: '#596882',
      rule: '#dce2ec', ruleStrong: '#b8c3d6',
      act: '#2255b8', actInk: '#ffffff', req: '#8f5000', bad: '#bd243c',
      chrome: { bg: '#4b6285', hover: '#3e5373', ink: '#ffffff', ink2: '#dce6f5', rule: '#3a4d6b' },
    },
    dark: {
      paper: '#10131a', paper2: '#171c26', paper3: '#212836',
      ink: '#e6ecf7', ink2: '#aab8cf', ink3: '#8c9cb8',
      rule: '#273040', ruleStrong: '#475670',
      act: '#7aaeff', actInk: '#0d1524', req: '#f0bf54', bad: '#f57a8c',
      chrome: { bg: '#273854', hover: '#314669', ink: '#f0f5ff', ink2: '#c2d2eb', rule: '#3c547a' },
    },
  },
]

export function findScheme(id: string): Scheme | undefined {
  return schemes.find((s) => s.id === id)
}

const chevron = (ink3: string) =>
  `url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='10' height='6' fill='none' stroke='%23${ink3.slice(1)}' stroke-width='1.5'%3E%3Cpath d='M1 1l4 4 4-4'/%3E%3C/svg%3E")`

const wash = (colour: string, percent: number) => `color-mix(in srgb, ${colour} ${percent}%, transparent)`

// tokens maps a palette to the custom properties the stylesheet declares.
export function tokens(p: Palette): Record<string, string> {
  const out: Record<string, string> = {
    '--paper': p.paper,
    '--paper-2': p.paper2,
    '--paper-3': p.paper3,
    '--ink': p.ink,
    '--ink-2': p.ink2,
    '--ink-3': p.ink3,
    '--rule': p.rule,
    '--rule-strong': p.ruleStrong,
    '--act': p.act,
    '--act-ink': p.actInk,
    '--act-wash': wash(p.act, 12),
    '--act-ring': wash(p.act, 55),
    '--req': p.req,
    '--req-mark': p.req,
    '--req-wash': wash(p.req, 10),
    '--bad': p.bad,
    '--bad-wash': wash(p.bad, 10),
    '--chevron': chevron(p.ink3),
  }
  if (p.chrome) {
    out['--chrome'] = p.chrome.bg
    out['--chrome-hover'] = p.chrome.hover
    out['--chrome-ink'] = p.chrome.ink
    out['--chrome-ink-2'] = p.chrome.ink2
    out['--chrome-rule'] = p.chrome.rule
  }
  return out
}
