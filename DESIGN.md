---
name: go-chamber
description: A local supervisor for Claude Code and Codex, set as a living specification.
colors:
  paper: "#faf9f6"
  paper-2: "#f1efea"
  paper-3: "#e7e4dd"
  ink: "#2c2b27"
  ink-2: "#57554e"
  ink-3: "#68655e"
  rule: "#e4e0d9"
  rule-strong: "#8c8780"
  act: "#3550b8"
  act-ink: "#ffffff"
  act-wash: "rgba(53, 80, 184, 0.09)"
  act-ring: "rgba(53, 80, 184, 0.5)"
  req: "#8f5200"
  req-mark: "#b86a00"
  req-wash: "rgba(184, 106, 0, 0.1)"
  bad: "#b3261e"
  bad-wash: "rgba(179, 38, 30, 0.08)"
  paper-dark: "#151412"
  paper-2-dark: "#1b1a17"
  paper-3-dark: "#23211e"
  ink-dark: "#d4cfc4"
  ink-2-dark: "#a7a297"
  ink-3-dark: "#8d887e"
  rule-dark: "#2a2825"
  rule-strong-dark: "#6b665e"
  act-dark: "#9aa8e6"
  act-ink-dark: "#151412"
  req-dark: "#e3a33a"
  req-mark-dark: "#e3a33a"
  bad-dark: "#f07a6a"
typography:
  display:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'SF Pro Text', system-ui, 'Segoe UI', Roboto, sans-serif"
    fontSize: "26px"
    fontWeight: 600
    lineHeight: 1.15
    letterSpacing: "-0.022em"
  headline:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'SF Pro Text', system-ui, 'Segoe UI', Roboto, sans-serif"
    fontSize: "26px"
    fontWeight: 600
    lineHeight: 1.2
    letterSpacing: "-0.018em"
  title:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'SF Pro Text', system-ui, 'Segoe UI', Roboto, sans-serif"
    fontSize: "18px"
    fontWeight: 600
    lineHeight: 1.3
    letterSpacing: "-0.01em"
  transcript:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'SF Pro Text', system-ui, 'Segoe UI', Roboto, sans-serif"
    fontSize: "15px"
    fontWeight: 400
    lineHeight: 1.6
  body:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'SF Pro Text', system-ui, 'Segoe UI', Roboto, sans-serif"
    fontSize: "14px"
    fontWeight: 400
    lineHeight: 1.5
    fontFeature: "tnum"
  body-sm:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'SF Pro Text', system-ui, 'Segoe UI', Roboto, sans-serif"
    fontSize: "13px"
    fontWeight: 400
    lineHeight: 1.5
  masthead:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'SF Pro Text', system-ui, 'Segoe UI', Roboto, sans-serif"
    fontSize: "14px"
    fontWeight: 400
  control:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'SF Pro Text', system-ui, 'Segoe UI', Roboto, sans-serif"
    fontSize: "13px"
    fontWeight: 400
  meta:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'SF Pro Text', system-ui, 'Segoe UI', Roboto, sans-serif"
    fontSize: "12px"
    fontWeight: 400
  label:
    fontFamily: "-apple-system, BlinkMacSystemFont, 'SF Pro Text', system-ui, 'Segoe UI', Roboto, sans-serif"
    fontSize: "11.5px"
    fontWeight: 400
  code:
    fontFamily: "'PT Mono', ui-monospace, 'SF Mono', Menlo, monospace"
    fontSize: "12px"
    fontWeight: 400
rounded:
  mark: "1px"
  r: "6px"
  composer: "12px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "14px"
  gutter: "20px"
  gutter-mobile: "14px"
  turn-margin: "56px"
  measure: "72ch"
components:
  button:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.ink}"
    typography: "{typography.control}"
    rounded: "{rounded.r}"
    height: "30px"
    padding: "0 12px"
  button-primary:
    backgroundColor: "{colors.act}"
    textColor: "{colors.act-ink}"
    typography: "{typography.control}"
    rounded: "{rounded.r}"
    height: "30px"
    padding: "0 12px"
  button-danger:
    backgroundColor: "transparent"
    textColor: "{colors.bad}"
    typography: "{typography.control}"
    rounded: "{rounded.r}"
    height: "30px"
    padding: "0 12px"
  button-danger-hover:
    backgroundColor: "{colors.bad-wash}"
  button-ghost:
    backgroundColor: "transparent"
    textColor: "{colors.ink-2}"
    typography: "{typography.control}"
    rounded: "{rounded.r}"
  button-xs:
    height: "24px"
    padding: "0 8px"
  field:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.ink}"
    rounded: "{rounded.r}"
    height: "32px"
    padding: "0 10px"
  chip:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.ink-2}"
    typography: "{typography.meta}"
    rounded: "{rounded.r}"
    height: "24px"
    padding: "0 8px"
  count:
    backgroundColor: "{colors.ink}"
    textColor: "{colors.paper}"
    rounded: "{rounded.r}"
    height: "18px"
    padding: "0 4px"
  count-request:
    backgroundColor: "{colors.req}"
    textColor: "{colors.paper}"
    rounded: "{rounded.r}"
    height: "18px"
  session-row:
    backgroundColor: "transparent"
    textColor: "{colors.ink-2}"
    rounded: "{rounded.r}"
    padding: "6px 8px"
  session-row-active:
    backgroundColor: "{colors.paper-3}"
    textColor: "{colors.ink}"
  requires-block:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.ink}"
    rounded: "{rounded.r}"
    padding: "12px 14px 14px"
  output-block:
    backgroundColor: "{colors.paper-2}"
    textColor: "{colors.ink-2}"
    padding: "8px 12px"
  composer:
    backgroundColor: "{colors.paper-2}"
    rounded: "{rounded.composer}"
    padding: "4px 4px 4px 12px"
---

# Design System: go-chamber

## Overview

**Creative North Star: "The Living Specification"**

Every session reads like an RFC that is still being written, on paper that is easy to look at for hours. The page is one sheet of warm paper printed in one soft ink, held well short of black-on-white; quiet hairlines divide it into regions, and nothing floats above it. The system sans carries everything people read and press, labels and buttons included, in sentence case; PT Mono is kept for what is literally code: commands, paths, file names, diffs and the terminal. The transcript is a numbered document: turn numbers hang in a left margin, user turns open a new ruled section with a vertical ink rule instead of a bubble, and tool output sits in indented plaintext blocks.

Colour is reserved for meaning, not mood. Ink-blue marks what you can press, amber marks what needs you, and red marks what broke or destroys. Everything else, including session state, is carried by the form of a small square mark. The world replaces an earlier dark glass and gradient look, and later a stark cool-grey, all-mono apparatus that tired the eye over long sessions; both are rejected.

Density is high but calm: long streamed sessions in Russian and English, several agents at once, a terminal alongside. Motion is short and typographic, with a little life where the owner is needed: items settle, requests spring in from the margin, a running mark breathes and a finished one lands, and an answered request is struck through and folds into a one-line record.

**Key Characteristics:**
- One warm sheet, one soft ink, quiet hairlines; light and dark follow the system setting.
- The system sans everywhere, sentence case; PT Mono only for code and paths.
- State is form: solid, hollow, struck, dashed. No hue on state.
- Three signal colours, each with one job: act, requires, fails.
- Flat: no elevation shadows, 6px corners.
- The REQUIRES block is the signature; its answer stays in the transcript as a struck record.

## Colors

A near-neutral paper and ink pair with three narrow signal colours, each rationed to a single meaning. Dark mode swaps sheet and ink (`paper-dark`, `ink-dark`) and lifts the signals for contrast; the roles do not change.

### Primary
- **Ink Blue** (`act`): Only the actionable. Primary buttons, links, the Browse control, the "show more" link, the caret, focus rings (`act-ring`), focused field borders, the selected model and question option (`act-wash`), and the question variant of the REQUIRES block. Never decoration, never state.

### Secondary
- **Requisition Amber** (`req-mark`, text tone `req`): What needs the owner. The REQUIRES APPROVAL block's border, top rule and keyword; the pending-request counts in the sidebar, dock rail and mobile pane bar (printed on the deeper `req` tone so their small paper figures stay legible); the request tray's kind label and hover wash. The build also uses it on the interrupted-turn banner and on a quota meter nearing its limit, both of which are things that need the owner.

### Tertiary
- **Failure Red** (`bad`, wash `bad-wash`): Failure and destruction only. Deny, Stop, close-terminal on hover, stop-task, failed tool items, DENIED decisions, error text, toasts, the offline and unauthorized health marks, and a quota meter at its limit.

### Neutral
- **Warm Paper** (`paper`): The one sheet: page, panels, sidebar, dock, cards, fields and menus all share it.
- **Pressed Paper** (`paper-2`): Only for hover and active rows (session, terminal, folder, model option) and for plaintext output blocks (tool output, request input). It is never a panel background.
- **Deep Paper** (`paper-3`): The checked segment of the agent switch and the quota meter track.
- **Ink** (`ink`): Body text, headings, the running mark, the user-turn rule, the selected-tab underline, neutral counts, filled effort segment.
- **Ink 2 / Ink 3** (`ink-2`, `ink-3`): Secondary prose and metadata, then labels, placeholders, turn numbers and idle chrome. Both text tones keep at least 4.5:1 contrast on all three paper surfaces in either theme.
- **Rule / Strong Rule** (`rule`, `rule-strong`): Hairlines that divide regions and the borders of buttons and the composer, then the edges of fields and output blocks. The strong rule holds 3:1 against the sheet in both schemes, so a field's edge is visible on its own; buttons and the filled composer don't need it and stay on the quiet rule.

### Named Rules
**The One Sheet Rule.** There is one surface colour. Regions are divided by 1px rules, never by a second panel tone; pressed paper appears only under a hovered or active row, behind output, and as the composer's tray.

**The Act Rule.** Ink-blue means "you can press this" or "this has focus". If it cannot be pressed, it is not blue.

**The Needs-You Rule.** Amber means the owner is needed now. The REQUIRES block and pending counts hold it; nothing decorative ever does.

**The Broken Rule.** Red means something failed or will be destroyed. Deny and Stop use red. Diff additions use a solid ink rail and pressed paper. Deletions use a dotted, muted rail.

## Typography

**Display Font:** none; the system sans (`-apple-system`, SF Pro Text, system-ui, Segoe UI, Roboto) sets the few headings at weight 600.
**Body Font:** the system sans, 14px, tabular figures on by default.
**Code Font:** PT Mono 400, self-hosted through `@fontsource/pt-mono` (with ui-monospace, SF Mono, Menlo), so it works offline and renders Cyrillic.

**Character:** One calm voice. The sans sets the whole interface; the mono appears only where the text is something a machine reads (a command, a path, a diff, terminal output), so it marks code rather than structure.

### Hierarchy
The scale is ten steps held as tokens (`--t-mark` … `--t-display` in `index.css`); no other size is set in the chrome. The steps cluster small for the dense apparatus and then jump: the titles stand well clear of the 15px transcript, the session title in the chat header stays a quiet 18px heading, not a headline competing with the text. On phones (≤720px) headline and display drop to 20px.
- **Display** (600, 26px, 1.15, -0.022em, balanced): An empty document's one line (the empty chat and terminal hero). Its action is a plain bordered button, not a primary: an empty screen asks nothing urgent.
- **Headline** (600, 26px, 1.2, -0.018em): The notice heading.
- **Title** (600, 18px, 1.3, -0.01em): The session title in the chat header; the REQUIRES block title; the terminal header title; the folder picker and shortcut sheet headings.
- **Transcript** (400, 15px, 1.6; user turns 1.55): Assistant and user text, capped at a 72ch measure.
- **Body** (400, 14px, 1.5): Default UI prose.
- **Body small** (13px): Tool, command, file and subagent items; session titles (500); hints; turn numbers (ink-3) and the REQUIRES keyword; buttons.
- **Masthead** (400, 14px): The product name in the top bar.
- **Meta** (400, 12px): Group names, model name, token usage, health, status words (lowercase).
- **Label** (400, 11.5px, sentence case): Section titles in panels, date buckets, the decision keyword, the unseen mark, small notes. In the sessions list the unseen word ("new", "21 new") is ink among the grey meta, without a rule.
- **Mark** (400, 11px): A glyph on a tint: the agent letter, a key, a count.
- **Code** (PT Mono 400, 12–13px): Commands and tool targets in transcript lines, paths, the folder input, diffs, crumbs, terminal tabs and output blocks.

### Named Rules
**The Mono Is Code Rule.** PT Mono is set only on text a machine reads: commands, paths, file names, diffs, terminal output. Labels, buttons, numbers and keywords are the sans, in sentence case; no uppercase, no letter-spaced labels.

**The Bracket Rule.** Tags and outcomes that annotate a line are printed in square brackets generated by CSS: model tags, hook outcomes, the repo badge. Buttons are not bracketed.

## Layout

A three-column document on desktop: a 300px sessions table of contents, the transcript, and a right dock with a 76px rail for labelled session tools. Changes shows the project and Git branch below its heading. Session terminal opens shells from the session’s folder and sits beside the chat. Needs attention opens a dialog with the global requests inbox from any desktop section. Requests for the open session also appear in the chat. The desktop top bar keeps Overview, Workspace and Terminals in one 44px row. Health, Needs attention, Focus and Menu sit at the right. Menu holds Issues & PRs, Scheduled tasks, the floating panel, Server, Diagnostics, Settings, Accounts & quotas, notifications, sound, shortcuts and Sign out. System metrics load while Server is open. From 1200px the Overview button shows the running and waiting counts beside its label and exposes them as its accessible description. The sidebar’s “New session…” button and the `n` shortcut open the shared creation dialog. A project’s plus button selects that project in the dialog so its folder and the agent are visible before launch. The menu on each project opens Project knowledge for that folder. Current quota warnings appear beside the affected agent choices in the creation dialog. Terminal mode is its own two-column workspace (300px list, terminal).

The transcript column is capped at the 72ch measure plus a 56px left margin in which turn numbers hang, right-aligned in a 34px box. The REQUIRES block, the hint and the composer share that column so the request sits directly above the composer. Where the transcript is wide enough for the column and a 184px margin on each side (about 1400px windows, or focus mode), its right margin holds the turns as a table of contents: a 1px rule, each turn's number in mono and its first line in 13px `ink-3`, the turn being read in ink with an ink segment on the rule; it rides at the top of the scroll and a click goes to the turn. Nowhere narrower shows it.

The sessions list is an unnumbered outline (known rows keep their positions as activity changes): folder groups (name followed by `/` and a count in parentheses) with a 1px left rule indenting their sessions, and subagent children drawn with an L-shaped hairline connector. Each session row is one line where it fits: the agent letter (a quiet `ink-3` letter, no box), the title, then on its right the state mark, request count, unseen label, branch and age; a row with more to say than fits (waiting, a branch) takes those to a second line. The state is the mark alone, its word kept for screen readers and the tooltip, with visible words for waiting and failed; every row carries it, idle and detached included. Its "⋯" menu sits over the row's right edge on hover (always on phones, where the row keeps that edge clear). The list never scrolls sideways: long folder names and titles end in an ellipsis. The search, the folders, Archived and History read as one column that scrolls under the pinned search, so opening a section never squeezes the list. Archiving puts a session away, not its requests: an archived session that waits for you keeps its amber mark and count (the Archived fold carries the count too), stays in the Requests inbox, and its menu still stops a running turn; the archive itself says so in a notice with Undo.

Spacing works on small steps (4, 6, 8, 10, 12, 14px) with a 20px gutter. From 721px to 1100px the sidebar defaults to 260px. Changes and Context open over the chat while the sessions list stays in place. Close or Escape from the panel returns focus to its tool. Session terminal uses a split layout. At 720px the layout becomes a single pane. An open chat keeps one 45px title row with its title, state mark, permission indicator and details button. The details include the folder, usage, rename, model and project Changes. Native shows these in an anchored panel. The fixed bottom bar keeps four 44px targets labelled Sessions, Chat, Requests and More across sections. More opens the app menu and includes Overview and Terminals. A dropped connection shows the retry control in the top bar. The gutter drops to 14px, turn numbers move inline, inputs use 16px to avoid zoom and the folder picker becomes an 88dvh bottom sheet. Safe-area insets are honoured.

The empty composer is 42px high with a mouse, 46px on a phone, with its text line vertically centred. Phone action targets stay 44px. On a phone, the composer action is Stop while the agent is busy and the draft is empty; a sendable draft replaces it with Steer (or Queue message). Stop never sits in the chat header. A placeholder never grows the field; a multiline draft grows it up to 40dvh and clearing it restores the compact row. The input and button row keep the same height as a turn starts and ends. Native Git references stay inline, with a diff indicator when attached. Opening a reference displays its preview in a dialog. At window heights of 700px or less, active reviews, queued messages and the goal share one compact row above the conversation. Each opens its own details. In Focus mode, Context opens temporarily over the chat.

## Elevation & Depth

The system is flat. Nothing is lifted: panels, menus, the folder picker and the toast sit on the same paper and are separated from what is underneath only by a rule (the picker by a 1px ink border over a 55% paper scrim). `box-shadow` appears only as a line: a 1px `act` ring around a focused field or composer, an inset 1px rule on the meter track, an inset 2px paper gap inside a selected radio (model or question option), a 1px amber line that doubles the frame of a focused permission card, and an inset 1px amber underline on a search hit.

### Named Rules
**The Flat Sheet Rule.** No elevation shadow, blur, glass or gradient fill anywhere. Depth is expressed by a rule, a border weight change (rule to ink), or pressed paper.

## Shapes

Corners are softened: 6px (`r`) on every control, block, row, count and menu, 12px on the composer; 1px on the small state marks and the model radio. Counts are numbers in a square, never a pill. Borders are 1px throughout; 2px appears only as the selected-tab underline (mode switch, terminal tabs, pane bar) and the 3px amber top rule of the REQUIRES block. Dashed lines carry a single meaning, something not yet settled: detached state, a connecting health mark, a streaming tool line, an open subagent's rail, reasoning, the device-code box and the unseen rule.

### Named Rules
**The State Is Form Rule.** Session and agent state is a small square mark next to a lowercase word, and only its form changes: solid ink square = running (it breathes), solid and still = waiting for you, hollow = idle, struck (a diagonal slash) = interrupted, dashed outline = detached. State never takes a hue: a session that waits for you says so in ink, and the amber count beside it carries the "needs you".

## Components

### Buttons
Plain typed commands on paper.
- **Shape:** 6px corners, 1px border, 30px tall (36px on mobile), sans 13px.
- **Default:** paper with a rule border and ink text; hover fills `paper-2` and lifts the border to the strong rule; active presses to `paper-2`.
- **Primary:** solid ink-blue with white (dark: paper) text; hover swaps the border to ink. One primary per group (New session, Send/Steer).
- **Answer:** inside a request (the REQUIRES block, a tray line) the primary is solid ink with paper text, hover to `ink-2`, so the block holds one hue; blue stays on its focus ring.
- **Danger:** transparent with a red border and red text; hover adds `bad-wash`.
- **Ghost / Icon:** borderless and `ink-2` until hover shows a rule border; icon buttons are 28px square.
- **Disabled:** `ink-3` text on a plain rule border, on the sheet: a disabled primary loses its fill, and nothing disabled is faded with opacity. Borderless controls (agent segment, dock rail) rest at `ink-2` so their disabled `ink-3` reads apart.
- **Focus:** 2px `act-ring` outline, 1px offset, globally. A permission card that holds focus (so A/S/D answer it) draws its amber frame twice as heavy instead, never a ring a pixel outside its border.
- **Choices:** radios and checkboxes are 12px squares with 1px corners on the sheet, never the browser's control: checked is ink-blue, a radio with a 2px paper gap inside, a checkbox with a paper tick.

### Chips
- **Style:** 24px, sans 12px, 6px corners, strong-rule border on paper, `ink-2` text; hover to an ink border and ink text. Used for recent folders and terminal projects.

### Cards / Containers
- **Corner Style:** 6px.
- **Background:** paper; output blocks inside them are `paper-2` with a 1px strong-rule left edge, max 220 to 280px tall and scrolling.
- **Shadow Strategy:** none (see Elevation & Depth).
- **Border:** 1px rule; the folder picker uses 1px ink.
- **Internal Padding:** 12 to 16px.

### Inputs / Fields
- **Style:** 32px, 1px strong-rule border, 6px corners, paper; selects draw their own 10px chevron.
- **Focus:** border turns ink-blue plus a 1px ink-blue ring. The session search is a bottom rule only, which turns blue on focus. The composer, which holds focus most of a session, only lifts its edge to the strong rule, so neither blue nor a heavy frame stands on screen; its caret stays blue.
- **Composer:** a `paper-2` tray with 12px corners and a quiet rule edge, wrapping an auto-growing textarea with the action buttons inside it, sharing the transcript column. Attach and Send/Steer are 32px icons (44px on phones), as is Stop, named by their label and title. The send keys live in the empty field's placeholder ("↵ send · ⇧↵ newline"), not in a standing line.
- **Native replies:** the quiet ellipsis at the edge of an answer holds Start from answer and Save as note. It appears on hover or keyboard focus and stays visible on touch screens.
- **Header pickers:** the model button and the mode and reviewer selects read as `ink-2` text with a chevron until pointed at; hover or an open menu draws the strong rule. On phones they keep their fields behind "⋯".
- **Show N idle:** `ink-3` text without an underline, ink on hover; it is housekeeping, not a link.
- **Header usage:** the session's total only when the agent reports one (Codex); a single turn's tokens and cost stay on that turn's foot.

### Navigation
- **Mode switch:** sans 13px/500 text tabs the full height of the top bar; `ink-3` at rest, ink with a 2px ink underline when checked. On a wide bar a tab's count sits on its corner, in the padding after the word, so a count that comes or goes moves no tab.
- **Sessions TOC:** rows with a transparent 1px border; hover to `paper-2`; active to `paper-3` with an ink title, no frame.
- **Dock rail.** Changes, Context and Session terminal show their labels beneath lucide icons at 1.5 stroke. A 1px ink border marks the open tool. The terminal count sits on its button’s corner.
- **Mobile.** Sessions, Chat and Requests switch panes. Requests opens in a dialog from Terminals, Server, Diagnostics and Issues & PRs. The selected pane has a 2px ink rule, and Requests shows an amber count. More opens the app menu independently of the session details.

### The REQUIRES Block (signature)
The only amber object on screen. A 2px-cornered paper block with a 1px amber border and a 3px amber rule across its top. The title line pairs the keyword `Requires approval` (sans, `req`) with the request name in 18px/600 (the keyword at 13px), then the prompt, `tool: Name`, the input in an output block, and Allow (the ink answer), Allow for session (default), Deny (danger). A question uses the same amber block with `Requires answer` and bordered option rows that take `act-wash` when checked. It enters from the left margin, draws its top rule across once it has settled, and scrolls itself into view.

### Decision Record (signature)
When a request is answered, the block strikes a 1px ink line across its title, fades and collapses, and a single line is written into the transcript: the outcome keyword (sans, ink; red for denied) followed by the request name in `ink-3`, struck through only when denied (an approved name struck through reads as cancelled), with any answer text beneath. A skipped question and an answered one name nothing; the answer is the record. The transcript keeps what was decided.

### Unseen Mark
"new since you left": a small sans label in ink followed by a dashed ink rule running to the column edge, placed before the first unseen item.

### Transcript Items
Tool, command and file items are one line with a 13px lucide icon, the command or target in mono and its summary in the sans; pending and streaming lines take a dashed underline, failed ones turn red. The line itself opens what it folds (a command's output, a tool's input and output), so a finished item never takes a second row; failed output opens by itself. Only a failing exit code is tagged (`[exit 2]` in red); a clean exit says nothing. Hooks are a single line with the hook name and a bracketed outcome; by default only hooks that blocked the agent or failed are shown (`[blocked]` struck through in ink, `[error]` red), and Appearance's Hooks choice shows all hooks or none. Reasoning folds behind a `+`/`−` summary with a dashed left rule, its line previewing in italic `ink-3` where the thought started (while it streams, its newest line); finished reasoning with no text takes no line. A run of finished tool lines in one turn (three, or two that only read or searched) folds into one line saying what they did ("Ran 6 commands · read 2 files"); the thoughts between them and the failures fold in too, the failures counted on the line in red (`[1 failed]`) and opened, with their output, when the run is. Edits, running lines and denied commands keep lines of their own. Subagents indent under a dashed rail that turns solid when finished.

### Meters
Quota meters are 4px bars (36px wide in the folded quota summary, which names each agent by its letter box so the window and reset read whole): a `paper-3` track with an inset hairline and a solid ink fill, amber when nearing the limit and red at the limit.

### Loading and Pending
Work on its way shows one recognisable progress mark: a 12px ring in the current colour, open on one side, turning every 800ms, before an `ink-3` line ("loading sessions…", "searching messages…") or inside a busy button. It is the system's one round shape and one deliberate exception to the square grammar, kept because a spinner reads as "working" at a glance where a breathing square reads like one more state mark; state marks themselves stay square. A live socket that dropped still takes the dashed, breathing square. A busy button keeps its colour and focus, sets `aria-busy`, guards against a second trigger, and swaps its label for the "…ing" form ("Starting…", "Allowing…", "Stopping…"). Controls that a success removes stay busy until they leave. Lists that have not loaded yet show dashed skeleton rows, never their empty state. A load that failed says so in red with a Retry. Choices such as the model or permission mode apply at once in the unsettled form (`ink-3`, dashed underline) and revert if the server refuses. While a turn runs and no reply streams (a tool or subagent may), the transcript tail reads "working · 0:42", or "waiting for you" in `ink-2` beside a still mark when a request is open (the block above it carries the amber).

### Notices
Failures that can't be shown in place stack beside what is being read, at most three: in the open chat, off the transcript column (whose messages carry their actions), in the margin to its right under the chat header when a sheet fits there, else at the transcript's end just above the composer; with no session open, the empty workspace's top right corner; with neither on screen, bottom right clear of the dock rail on desktop and just above the pane bar on phones. A notice never sits on a control, and the stack takes no clicks outside its sheets. Each is a paper sheet with a 1px rule (red for errors): a small title naming what failed ("Couldn't fork the session"), the reason in sans, and a lucide X. Errors stay until dismissed; a quiet confirmation ("Path copied") fades after 4s, or 8s when it offers one action as a quiet button ("Archived … · Undo"). A later unrelated success never clears an unread error.

### Keyboard
⌘K opens a switcher over sessions and terminals, with what waits for the owner first. `?` lists every shortcut. Single keys (j/k, r, /, c, n, f, t, 1–3) act only when the owner isn't typing and never inside the terminal; Escape in an empty, idle composer leaves it. Key hints are drawn as `kbd`: sans 11px on a `paper-2` tint with 4px corners, no border, one key per box (⇧ and ↵ are two boxes), alternatives set apart by "·", and the word after the same small gap everywhere.

### Motion
Short and typographic. Hover and colour changes take 120ms; transcript entries take 200ms on `cubic-bezier(0.16, 1, 0.3, 1)` and settle 2px up while fading in. What needs the owner and what reorders springs: a request (its block and its tray line) springs 16px in from the left margin, and a block that arrives while the session is open then draws its 3px amber rule across from the left, as a pen would (640ms on the ease-out, the first 30% held so the block settles first; a request already open when the session opens shows its rule at once). The strike that records the answer is its rhyme and the sessions list settles on a spring of 320ms visual duration with a 0.22 bounce, a slight overshoot and never a wobble. A running state mark breathes (opacity to 40% and back over 2.4s); a turn that ends on its own shows `done` for 1.5s while its mark lands (scales down from 1.7x through 0.85x to rest, then turns hollow). An answered request is struck through, then fades and collapses in 450ms; meters fill in 400ms. Sound is opt-in and off by default: a rising two-note sine chime (E5, A5) when an agent needs a decision and one soft D5 when a turn ends, about 0.35s each at low volume, synthesized with no audio files; a burst of events makes one chime. Under reduced motion, entries are a 120ms linear fade and nothing travels or breathes, and a global guard in the stylesheet removes all CSS transitions and animations.

## Do's and Don'ts

### Do:
- **Do** divide regions with 1px `rule` hairlines on the one `paper` sheet.
- **Do** show state with the square mark's form (solid, hollow, struck, dashed) and a lowercase word.
- **Do** reserve `act` for pressable controls, links and focus; `req-mark` for what needs the owner; `bad` for failure and destruction.
- **Do** set everything in the system sans, and only code, paths and diffs in PT Mono.
- **Do** keep 6px corners and 1px borders.
- **Do** record every answered request as a decision line in the transcript.
- **Do** give every new motion a reduced-motion variant that only fades.
- **Do** keep light and dark on the same roles, switched by `prefers-color-scheme` unless the owner picked a sheet under Appearance (`data-theme` on the root; terminals follow it too).

### Don't:
- **Don't** use elevation shadows, blur, glass, or gradient fills; `box-shadow` is allowed only as a 1px focus ring or inset hairline.
- **Don't** put a hue on session or terminal state.
- **Don't** use amber or ink-blue decoratively, or red for emphasis.
- **Don't** use `paper-2` as a panel or card background (the composer's tray is the one exception).
- **Don't** draw chat bubbles; user turns are ruled sections.
- **Don't** use pill shapes or uppercase letter-spaced labels; radii stay at 6px (12px on the composer; the progress ring is the one exception).
- **Don't** load fonts from a CDN; the UI must work offline.
- **Don't** style Claude or Codex as the default; both are a letter on the same tint.

## Appearance

The app menu opens Settings, whose Appearance section is kept per browser (`gc.appearance`; the hooks choice in `gc.layout`):
- **Theme:** System, Light or Dark. System leaves the root bare; a choice sets `data-theme`.
- **Text:** Small, Default or Large moves the transcript's `--t-read` one step down or up the scale (14, 15, 16px); the chrome keeps its sizes.
- **Hooks:** Objected (those that blocked the agent or failed), All or None (failures still show).
- **Wide transcript:** the measure goes from 72ch to 120ch for tables and logs; the column, REQUIRES and composer widen with it.
