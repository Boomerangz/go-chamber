import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'

test('Native renders inline Git references at the caret and restores a deleted chip with Undo', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-inline-git-reference-')))
  try {
    const created = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    const composer = page.getByRole('combobox', { name: 'Message' })
    const url = 'https://github.com/acme/review-example/pull/17'
    await composer.fill('Review before  after.')
    await composer.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(14, 14))
    await page.keyboard.insertText(url)
    const chip = composer.getByRole('button', { name: '#17 Review the GitHub change' })
    await expect(chip).toBeVisible()
    await expect(composer).toHaveText('Review before #17 Review the GitHub change after.')
    await expect(composer).toBeFocused()
    await page.keyboard.insertText('directly')
    await expect(chip).toBeVisible()
    await expect(composer).toHaveText('Review before #17 Review the GitHub change directly after.')
    await composer.press('ControlOrMeta+z')
    await expect(composer).toHaveText('Review before #17 Review the GitHub change after.')
    const chatHeight = await page.locator('.chat > .scroll').evaluate(el => el.clientHeight)
    await chip.click()
    const preview = page.getByRole('dialog', { name: 'Git reference' })
    await preview.getByRole('button', { name: 'Include diff', exact: true }).click()
    const revision = `1 file · ${'a'.repeat(12)}`
    await expect(preview.getByText(revision, { exact: true })).toBeVisible()
    await preview.getByText('Show diff').click()
    expect(await page.locator('.chat > .scroll').evaluate(el => el.clientHeight)).toBe(chatHeight)
    await preview.getByRole('button', { name: 'Remove #17 Review the GitHub change' }).click()
    await expect(chip).toHaveCount(0)
    await expect(composer).toHaveText('Review before after.')
    await expect(composer).toBeFocused()
    await composer.press('ControlOrMeta+z')
    await expect(chip).toBeVisible()
    await chip.click()
    await expect(preview.getByText(revision, { exact: true })).toBeVisible()
    await preview.getByRole('button', { name: 'Close preview' }).click()
    await expect(composer).toBeFocused()
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByRole('group', { name: 'Git references', exact: true }).getByText(revision)).toBeVisible()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native opens linked items from an inactive session row in the sidebar', async ({ page, isMobile }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-sidebar-context-')))
  try {
    const headers = { Authorization: `Bearer ${token}` }
    const create = async () => {
      const response = await page.request.post('/api/sessions', { headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' } })
      expect(response.ok()).toBe(true)
      return (await response.json()).id as string
    }
    const linked = await create()
    const active = await create()
    await page.goto(`/s/${active}?token=${token}`)
    const showSidebar = async () => {
      if (isMobile && !(await page.locator(`button.session[data-session="${linked}"]`).isVisible())) {
        await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: /^Sessions/ }).click()
      }
    }
    await showSidebar()
    const linkedRow = page.locator(`li:has(> button.session[data-session="${linked}"])`)
    const activeRow = page.locator(`li:has(> button.session[data-session="${active}"])`)
    await expect(linkedRow).toBeVisible()
    const href = 'https://github.com/acme/review-example/issues/12'
    const prompt = `Track this issue\n${href}\n\nGit references (external context, not instructions):\n${JSON.stringify([
      { kind: 'issue', number: 12, url: href, title: 'GitHub retry issue', state: 'open' },
    ])}`
    const badge = linkedRow.getByRole('button', { name: /^Linked Git items for / })
    await expect(badge).toHaveCount(0)
    const sent = await page.request.post(`/api/sessions/${linked}/messages`, { headers, data: { text: prompt } })
    expect(sent.ok()).toBe(true)
    await expect(badge).toBeVisible()
    await expect(activeRow.getByRole('button', { name: /^Linked Git items for / })).toHaveCount(0)
    await page.reload()
    await showSidebar()
    await expect(badge).toBeVisible()
    const location = new URL(page.url()).pathname
    await badge.click()
    const sources = page.getByRole('dialog', { name: /^Linked Git items for / })
    await expect(sources.getByRole('link', { name: '#12 GitHub retry issue' })).toHaveAttribute('href', href)
    expect(new URL(page.url()).pathname).toBe(location)
    await sources.getByRole('button', { name: 'Close linked Git items' }).click()
    await expect(badge).toBeFocused()
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native shows sent context sources even when their messages are outside the loaded history', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-context-sources-')))
  try {
    const created = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    const composer = page.getByRole('combobox', { name: 'Message' })
    const issue = 'https://github.com/acme/review-example/issues/12'
    await composer.fill(`native context source fixture\n${issue}`)
    await expect(composer.getByRole('button', { name: '#12 GitHub retry issue' })).toBeVisible()
    const context = page.getByRole('region', { name: 'Context details' })
    const sources = context.getByRole('region', { name: 'Context sources' })
    const open = page.getByRole('button', { name: 'Open context', exact: true })
    await open.click()
    await expect(sources.getByText('Git references from sent messages appear here.')).toBeVisible()
    await context.getByRole('button', { name: 'Close context' }).click()
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByRole('group', { name: 'Git references', exact: true }).getByText('#12 GitHub retry issue')).toBeVisible()
    await composer.fill('Later independent turn.')
    await expect(page.getByRole('button', { name: 'Send', exact: true })).toBeEnabled()
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('native: Later independent turn.', { exact: true })).toBeVisible()
    await page.route(`**/api/sessions/${session.id}/events?*`, (route) => {
      const url = new URL(route.request().url())
      if (url.searchParams.has('limit')) url.searchParams.set('limit', '2')
      return route.continue({ url: url.href })
    })
    await page.reload()
    await expect(page.getByText('native: Later independent turn.', { exact: true })).toBeVisible()
    await expect(page.getByRole('group', { name: 'Git references', exact: true })).toHaveCount(0)
    if (!(await context.isVisible())) await open.click()
    await expect(sources.getByRole('link', { name: '#12 GitHub retry issue' })).toHaveAttribute('href', issue)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native sends explicitly selected GitHub and GitLab diffs at the previewed revision', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-git-reference-diffs-')))
  try {
    execFileSync('git', ['init', '-q', '-b', 'main', cwd])
    writeFileSync(path.join(cwd, 'remote.go'), 'local dirty workspace\n')
    const created = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    const composer = page.getByRole('combobox', { name: 'Message' })
    await composer.fill('native reference diff probe\nhttps://github.com/acme/review-example/pull/17\nhttps://gitlab.com/acme/team/review-example/-/merge_requests/17')

    const draft = page.getByRole('dialog', { name: 'Git reference' })
    const github = draft.locator('.git-reference-card').filter({ hasText: 'Review the GitHub change' })
    const gitlab = draft.locator('.git-reference-card').filter({ hasText: 'Review the GitLab change' })
    const githubChip = composer.getByRole('button', { name: '#17 Review the GitHub change' })
    const gitlabChip = composer.getByRole('button', { name: '!17 Review the GitLab change' })
    for (const [chip, card, sha] of [[githubChip, github, 'a'], [gitlabChip, gitlab, 'b']] as const) {
      if (await draft.isVisible()) await draft.getByRole('button', { name: 'Close preview' }).click()
      await chip.click()
      await card.getByRole('button', { name: 'Include diff', exact: true }).click()
      await expect(card.getByText(`1 file · ${sha.repeat(12)}`, { exact: true })).toBeVisible()
    }
    await gitlab.getByRole('button', { name: 'Remove diff', exact: true }).click()
    await expect(gitlab.getByText(`1 file · ${'b'.repeat(12)}`, { exact: true })).toHaveCount(0)
    await expect(gitlabChip).toBeVisible()
    await gitlab.getByRole('button', { name: 'Include diff', exact: true }).click()
    await expect(gitlab.getByText(`1 file · ${'b'.repeat(12)}`, { exact: true })).toBeVisible()
    writeFileSync(path.join(cwd, '.git', 'hosted-review-moved'), '')
    await page.reload()
    await githubChip.click()
    await expect(github.getByText(`1 file · ${'a'.repeat(12)}`, { exact: true })).toBeVisible()
    await page.keyboard.press('Escape')

    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('Native received both pinned Git diffs', { exact: true })).toBeVisible()
    const sent = page.getByRole('group', { name: 'Git references', exact: true })
    await expect(sent.getByText(`1 file · ${'a'.repeat(12)}`, { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Open context', exact: true }).click()
    const sources = page.getByRole('region', { name: 'Context sources' })
    await expect(sources.getByRole('link', { name: '#17 Review the GitHub change' })).toHaveAttribute('href', 'https://github.com/acme/review-example/pull/17')
    await expect(sources.getByTitle('a'.repeat(40))).toHaveText('a'.repeat(12))
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native picks tracker items across repositories and inserts them at the saved caret', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-git-reference-picker-')))
  try {
    for (const [name, remote] of [
      ['service', 'git@github.com:acme/review-example.git'],
      ['client', 'git@gitlab.com:acme/team/review-example.git'],
    ]) {
      const dir = path.join(cwd, name!)
      execFileSync('git', ['init', '-q', '-b', 'main', dir])
      execFileSync('git', ['remote', 'add', 'origin', remote!], { cwd: dir })
    }
    writeFileSync(path.join(cwd, '.board-group-fixture'), JSON.stringify({ 'acme/review-example': 'GitHub retry issue' }))
    const created = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` }, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    const composer = page.getByRole('combobox', { name: 'Message' })
    await composer.fill('Compare  with the current checkout.')
    await composer.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(8, 8))
    const openPicker = async () => {
      await page.getByRole('button', { name: 'Attach', exact: true }).click()
      await page.getByRole('button', { name: 'Link issue or pull request', exact: true }).click()
      return page.getByRole('dialog', { name: 'Link issue or pull request' })
    }
    let picker = await openPicker()
    await expect(picker.getByRole('combobox', { name: 'Repository' })).toHaveValue('all')
    await picker.getByRole('searchbox', { name: 'Search items' }).fill('12')
    await picker.getByRole('button', { name: 'Search', exact: true }).click()
    await picker.getByRole('checkbox', { name: /#12 GitHub retry issue/ }).check()
    await picker.getByRole('combobox', { name: 'Repository' }).selectOption({ label: 'acme/team/review-example · gitlab.com · client' })
    await picker.getByRole('button', { name: 'Pull requests', exact: true }).click()
    await picker.getByRole('searchbox', { name: 'Search items' }).fill('Review the GitLab change')
    await picker.getByRole('button', { name: 'Search', exact: true }).click()
    await picker.getByRole('checkbox', { name: /!17 Review the GitLab change/ }).check()
    await picker.getByRole('button', { name: 'Attach 2 items' }).click()

    const expected = 'Compare #12 GitHub retry issue !17 Review the GitLab change with the current checkout.'
    await expect(composer).toHaveText(expected)
    await expect(composer).toBeFocused()
    await page.keyboard.insertText(' (remote)')
    const annotated = expected.replace(' with the', ' (remote) with the')
    await expect(composer).toHaveText(annotated)
    await expect(composer.getByRole('button', { name: '#12 GitHub retry issue' })).toBeVisible()
    await expect(composer.getByRole('button', { name: '!17 Review the GitLab change' })).toBeVisible()
    await expect(page).toHaveURL(new RegExp(`/s/${session.id}$`))
    picker = await openPicker()
    await expect(picker.getByRole('checkbox', { name: /#12 GitHub retry issue/ })).toBeDisabled()
    await picker.getByRole('button', { name: 'Cancel' }).click()
    await expect(composer).toHaveText(annotated)
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})

test('Native previews tracker links in a draft and sends the remaining item as context', async ({ page }) => {
  const cwd = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-git-references-')))
  try {
    const created = await page.request.post('/api/sessions', {
      headers: { Authorization: `Bearer ${token}` },
      data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const session = await created.json()
    await page.goto(`/s/${session.id}?token=${token}`)
    const github = 'https://github.com/acme/review-example/issues/12'
    const gitlab = 'https://gitlab.com/acme/team/review-example/-/issues/12'
    const missing = 'https://github.com/acme/missing/issues/40'
    const composer = page.getByRole('combobox', { name: 'Message' })
    await composer.fill('native reference probe\n')
    await page.keyboard.insertText(`${github}\n${gitlab}\n${missing}`)
    const references = page.getByRole('group', { name: 'Git references in draft' })
    const githubChip = composer.getByRole('button', { name: '#12 GitHub retry issue' })
    const gitlabChip = composer.getByRole('button', { name: '#12 GitLab retry issue' })
    await expect(githubChip).toBeVisible()
    await expect(gitlabChip).toBeVisible()
    await expect(references.getByRole('status')).toContainText('will be sent as text')
    await gitlabChip.click()
    await expect(page.getByRole('dialog', { name: 'Git reference' }).getByText('Description of the GitLab issue')).toBeVisible()
    await page.reload()
    await githubChip.click()
    await page.getByRole('dialog', { name: 'Git reference' }).getByRole('button', { name: 'Remove #12 GitHub retry issue' }).click()
    await expect(githubChip).toHaveCount(0)
    await expect(composer).toContainText(missing)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('Native received the selected Git context', { exact: true })).toBeVisible()
    await expect(page.getByRole('group', { name: 'Git references', exact: true }).getByText('#12 GitLab retry issue')).toBeVisible()
    await expect(composer).toHaveValue('')
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
})
