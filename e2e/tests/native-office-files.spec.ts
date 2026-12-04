import { expect, test } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { token } from '../playwright.config'
import { showSessionDetails } from './pane'

function officeFixture(root: string) {
  const cwd = path.join(root, 'workspace')
  mkdirSync(cwd)
  mkdirSync(path.join(root, 'word'))
  writeFileSync(path.join(root, 'word/document.xml'),
    '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Office fixture sentence 5913</w:t></w:r></w:p></w:body></w:document>')
  const external = path.join(root, 'sample.docx')
  execFileSync('zip', ['-q', external, 'word/document.xml'], { cwd: root })
  return { cwd, bytes: readFileSync(external) }
}

test('Native converts or keeps a local office document and can read the original', async ({ page }) => {
  const root = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-office-')))
  try {
    const { cwd, bytes } = officeFixture(root)
    const headers = { Authorization: `Bearer ${token}` }
    const response = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(response.ok()).toBe(true)
    const { id } = await response.json()
    await page.goto(`/s/${id}?token=${token}`)
    const composer = page.getByRole('combobox', { name: 'Message' })
    await composer.fill('native office probe')
    const office = page.getByRole('dialog', { name: 'Office documents' })
    const pick = async (name: string, mode: string) => {
      await page.getByRole('button', { name: 'Attach', exact: true }).click()
      await page.getByLabel('Attach local files').setInputFiles({
        name, mimeType: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document', buffer: bytes,
      })
      await expect(office).toContainText(name)
      await office.getByRole('button', { name: mode, exact: true }).click()
      await expect(composer.getByRole('button', { name, exact: true })).toBeVisible()
    }
    await pick('Converted.docx', 'Convert to text')
    await pick('Original.docx', 'Attach original')
    await page.reload()
    await expect(composer.getByRole('button', { name: 'Converted.docx', exact: true })).toBeVisible()
    await composer.getByRole('button', { name: 'Original.docx', exact: true }).click()
    const preview = page.getByRole('dialog', { name: 'Original.docx', exact: true })
    await expect(preview.getByText('Office fixture sentence 5913', { exact: true })).toBeVisible()
    const href = await preview.getByRole('link', { name: 'Download' }).getAttribute('href')
    const download = await page.request.get(href!, { headers })
    expect(download.ok()).toBe(true)
    expect(await download.body()).toEqual(bytes)
    await preview.getByRole('button', { name: 'Close', exact: true }).click()
    await expect.poll(() => page.evaluate(() => Boolean(history.state?.viewer))).toBe(false)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('Native received the conversion and read the original Office document', { exact: true })).toBeVisible()
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('Native comparison retains the original Office file after the source session is deleted', async ({ page }) => {
  const root = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-office-comparison-')))
  try {
    const { cwd, bytes } = officeFixture(root)
    const headers = { Authorization: `Bearer ${token}` }
    const created = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const source = await created.json()
    const uploaded = await page.request.post(`/api/sessions/${source.id}/office?name=Comparison.docx&mode=original`, { headers, data: bytes })
    expect(uploaded.status()).toBe(201)
    const { id: file } = await uploaded.json()
    const marker = `@office(${file},${Buffer.from('Comparison.docx').toString('base64')})`
    const sent = await page.request.post(`/api/sessions/${source.id}/messages`, { headers, data: { text: 'native office comparison probe ' + marker } })
    expect(sent.ok()).toBe(true)
    const reply = (model: string) => `Office original read by test/${model}`
    await page.goto(`/s/${source.id}?token=${token}`)
    await expect(page.getByText(reply('native'), { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Ask another model', exact: true }).click()
    const group = page.getByRole('dialog', { name: 'Multi-run' })
    await group.getByRole('checkbox', { name: /Native reviewer/ }).check()
    await group.getByRole('button', { name: 'Launch additional run' }).click()
    await expect(group.getByText(reply('reviewer'), { exact: true })).toBeVisible()

    const sessions = async () => (await (await page.request.get('/api/sessions', { headers })).json() as { cwd: string; id: string }[]).filter((session) => session.cwd === cwd)
    const verifyCopy = async (destination: string) => {
      const copy = await page.request.get(`/api/sessions/${destination}/office/${file}`, { headers })
      expect(copy.ok()).toBe(true)
      expect(await copy.body()).toEqual(bytes)
    }
    const reviewer = (await sessions()).find((session) => session.id !== source.id)!
    await verifyCopy(reviewer.id)
    expect((await page.request.delete(`/api/sessions/${source.id}`, { headers })).ok()).toBe(true)
    expect((await page.request.get(`/api/sessions/${source.id}/office/${file}`, { headers })).status()).toBe(404)
    await expect(group.getByText(reply('native'), { exact: true })).toHaveCount(0)
    await group.getByRole('button', { name: 'Add a model' }).click()
    await group.getByLabel('Model to add').selectOption('openrouter:test/native')
    await group.getByRole('button', { name: 'Add run', exact: true }).click()
    await expect(group.getByText(reply('native'), { exact: true })).toBeVisible()
    const added = (await sessions()).find((session) => session.id !== reviewer.id)!
    await verifyCopy(added.id)
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('Native fork can preview and read an Office original after deleting the source', async ({ page }) => {
  const root = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-office-fork-')))
  try {
    const { cwd, bytes } = officeFixture(root)
    const headers = { Authorization: `Bearer ${token}` }
    const created = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const source = await created.json()
    const uploaded = await page.request.post(`/api/sessions/${source.id}/office?name=Fork.docx&mode=original`, { headers, data: bytes })
    expect(uploaded.status()).toBe(201)
    const { id: file } = await uploaded.json()
    const marker = `@office(${file},${Buffer.from('Fork.docx').toString('base64')})`
    const sent = await page.request.post(`/api/sessions/${source.id}/messages`, { headers, data: { text: 'native office before fork ' + marker } })
    expect(sent.ok()).toBe(true)
    await page.goto(`/s/${source.id}?token=${token}`)
    await expect(page.getByText('Office ready to fork', { exact: true })).toBeVisible()
    await showSessionDetails(page)
    await page.getByRole('button', { name: 'Fork', exact: true }).click()
    const previous = page.url()
    await page.getByRole('button', { name: 'Create fork', exact: true }).click()
    await expect(page).not.toHaveURL(previous)

    expect((await page.request.delete(`/api/sessions/${source.id}`, { headers })).ok()).toBe(true)
    expect((await page.request.get(`/api/sessions/${source.id}/office/${file}`, { headers })).status()).toBe(404)
    await page.getByRole('button', { name: 'Fork.docx', exact: true }).click()
    const preview = page.getByRole('dialog', { name: 'Fork.docx', exact: true })
    await expect(preview.getByText('Office fixture sentence 5913', { exact: true })).toBeVisible()
    const href = await preview.getByRole('link', { name: 'Download' }).getAttribute('href')
    const copy = await page.request.get(href!, { headers })
    expect(copy.ok()).toBe(true)
    expect(await copy.body()).toEqual(bytes)
    await preview.getByRole('button', { name: 'Close', exact: true }).click()
    await expect.poll(() => page.evaluate(() => Boolean(history.state?.viewer))).toBe(false)

    await page.getByRole('combobox', { name: 'Message' }).fill('native office after fork')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByText('Fork read the original from inherited context', { exact: true })).toBeVisible()
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

test('Native sends Office originals in a transcript when the fork uses another agent', async ({ page }) => {
  const root = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-office-agent-fork-')))
  try {
    const { cwd, bytes } = officeFixture(root)
    const headers = { Authorization: `Bearer ${token}` }
    const created = await page.request.post('/api/sessions', {
      headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
    })
    expect(created.ok()).toBe(true)
    const source = await created.json()
    const upload = async (name: string) => {
      const response = await page.request.post(`/api/sessions/${source.id}/office?name=${name}&mode=original`, { headers, data: bytes })
      expect(response.status()).toBe(201)
      return (await response.json()).id as string
    }
    const file = await upload('Switch.docx')
    const unused = await upload('Unused.docx')
    const marker = `@office(${file},${Buffer.from('Switch.docx').toString('base64')})`
    const sent = await page.request.post(`/api/sessions/${source.id}/messages`, { headers, data: { text: 'native office before fork ' + marker } })
    expect(sent.ok()).toBe(true)
    await page.goto(`/s/${source.id}?token=${token}`)
    await expect(page.getByText('Office ready to fork', { exact: true })).toBeVisible()
    await showSessionDetails(page)
    await page.getByRole('button', { name: 'Fork', exact: true }).click()
    await page.getByLabel('Fork agent').selectOption('opencode')
    await page.getByRole('button', { name: 'Create fork', exact: true }).click()
    const handoff = page.locator('.item.user', { hasText: 'Read its full transcript file at' })
    await expect(handoff).toBeVisible()
    await expect(page.locator('.chat-header .avatar-opencode')).toBeAttached()
    const transcript = (await handoff.innerText()).match(/transcript file at ("[^"]+")/)?.[1]
    expect(transcript).toBeTruthy()
    const fork = new URL(page.url()).pathname.split('/').at(-1)!
    expect((await page.request.delete(`/api/sessions/${source.id}`, { headers })).ok()).toBe(true)
    expect((await page.request.get(`/api/sessions/${source.id}/office/${file}`, { headers })).status()).toBe(404)

    const history = readFileSync(JSON.parse(transcript!), 'utf8')
    expect(history).not.toContain(marker)
    const original = history.match(/\[Office document: Switch\.docx\. Original at ("[^"]+")\.\]/)?.[1]
    expect(original).toBeTruthy()
    expect(path.basename(path.dirname(JSON.parse(original!)))).toBe(fork)
    expect(readFileSync(JSON.parse(original!))).toEqual(bytes)
    expect((await page.request.get(`/api/sessions/${fork}/office/${unused}`, { headers })).status()).toBe(404)

    await expect(page.locator('.chat-meta .status', { hasText: 'idle' })).toBeVisible()
    expect((await page.request.delete(`/api/sessions/${fork}`, { headers })).ok()).toBe(true)
    expect(() => readFileSync(JSON.parse(original!))).toThrow(/ENOENT/)
    expect(() => readFileSync(JSON.parse(transcript!))).toThrow(/ENOENT/)
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
})

for (const goal of [false, true]) {
  test(`Native handoff keeps the selected Office original ${goal ? 'as a goal' : 'as a message'}`, async ({ page }) => {
    const root = realpathSync(mkdtempSync(path.join(tmpdir(), 'native-office-handoff-')))
    try {
      const { cwd, bytes } = officeFixture(root)
      const headers = { Authorization: `Bearer ${token}` }
      const created = await page.request.post('/api/sessions', {
        headers, data: { agent: 'native', cwd, model: 'openrouter:test/native' },
      })
      expect(created.ok()).toBe(true)
      const source = await created.json()
      const sendDocument = async (name: string, prompt: string) => {
        const uploaded = await page.request.post(`/api/sessions/${source.id}/office?name=${name}&mode=original`, { headers, data: bytes })
        expect(uploaded.status()).toBe(201)
        const { id } = await uploaded.json()
        const marker = `@office(${id},${Buffer.from(name).toString('base64')})`
        const sent = await page.request.post(`/api/sessions/${source.id}/messages`, { headers, data: { text: `${prompt} ${marker}` } })
        expect(sent.ok()).toBe(true)
        return id
      }
      const relevant = await sendDocument('Source.docx', 'native office handoff source')
      await page.goto(`/s/${source.id}?token=${token}`)
      const assignment = 'Carry out the office handoff probe'
      await expect(page.getByText(assignment, { exact: true })).toBeVisible()
      const later = await sendDocument('Later.docx', 'native office handoff unrelated')
      await expect(page.getByText('Unrelated document received', { exact: true })).toBeVisible()

      const row = page.getByRole('listitem').filter({ has: page.getByText(assignment, { exact: true }) })
      await row.getByRole('button', { name: 'Reply actions' }).click()
      await row.getByRole('button', { name: 'Start new session from this answer' }).click()
      const dialog = page.getByRole('dialog', { name: 'Start new session from this answer' })
      if (goal) await dialog.getByLabel('Run as goal').check()
      await dialog.getByRole('button', { name: 'Start session', exact: true }).click()
      await expect(page.getByText('Handoff read only the selected Office original', { exact: true })).toBeVisible()
      if (goal) {
        const strip = page.getByRole('region', { name: 'Session goal' })
        await expect(strip).toContainText(assignment)
        await expect(strip).not.toContainText('Source.docx')
        await expect(strip.getByText('Complete', { exact: true })).toBeVisible()
      }

      const { pathname } = new URL(page.url())
      const destination = pathname.split('/').at(-1)!
      expect(destination).not.toBe(source.id)
      expect((await page.request.get(`/api/sessions/${destination}/office/${later}`, { headers })).status()).toBe(404)
      expect((await page.request.delete(`/api/sessions/${source.id}`, { headers })).ok()).toBe(true)
      expect((await page.request.get(`/api/sessions/${source.id}/office/${relevant}`, { headers })).status()).toBe(404)
      const copy = await page.request.get(`/api/sessions/${destination}/office/${relevant}`, { headers })
      expect(copy.ok()).toBe(true)
      expect(await copy.body()).toEqual(bytes)
      await page.getByRole('combobox', { name: 'Message' }).fill('native office after handoff')
      await page.getByRole('button', { name: 'Send', exact: true }).click()
      await expect(page.getByText('Handoff still read the file after the source was deleted', { exact: true })).toBeVisible()
    } finally {
      rmSync(root, { recursive: true, force: true })
    }
  })
}
