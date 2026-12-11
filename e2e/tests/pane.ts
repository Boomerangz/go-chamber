import { expect, type Locator, type Page } from '@playwright/test'

// showPane opens a view on narrow screens, where only one pane is visible at
// a time; on desktop every pane is already shown and this is a no-op.
// showShells unfolds terminal mode's shell list on a phone, where it folds
// to one line while a shell is attached; elsewhere it is a no-op.
export async function showShells(page: Page) {
  if ((page.viewportSize()?.width ?? Infinity) > 720) return
  // The switcher appears once a shell attaches; wait for it rather than
  // racing a terminal that is still opening.
  const toggle = page.locator('.term-switch')
  await toggle.waitFor()
  if ((await toggle.getAttribute('aria-expanded')) === 'false') await toggle.click()
}

export async function showPane(page: Page, name: 'Sessions' | 'Chat' | 'Requests' | 'Overview') {
  if (!narrow(page)) return
  if (name === 'Overview') return chooseAppMenu(page, name)
  // Decided by the width, not by the bar's visibility at this instant: the
  // bar steps aside while a field is being typed in, and comes back a
  // moment after the tap that took the focus away.
  const bar = page.getByRole('navigation', { name: 'Views' })
  await expect(bar).toBeVisible()
  await bar.getByRole('button', { name: new RegExp(`^${name}`) }).click()
}

// narrow is the phone layout: one pane at a time, the pane bar at the foot.
export function narrow(page: Page): boolean {
  return page.viewportSize()!.width <= 720
}

export function requestsButton(page: Page) {
  const container = narrow(page) ? page.getByRole('navigation', { name: 'Views' }) : page.locator('.topbar')
  return container.getByRole('button', { name: narrow(page) ? /^Requests/ : /^Needs attention/ })
}

export async function closeRequestDialog(page: Page) {
  const dialog = page.getByRole('dialog', { name: 'Requests', exact: true })
  if (await dialog.isVisible()) await dialog.getByRole('button', { name: 'Close requests' }).click()
}

export function dockButton(page: Page, name: string) {
  return page.getByRole('toolbar', { name: 'Dock' }).getByRole('button', {
    name: name === 'Terminal' ? /^(?:Session terminal|Terminal)\b/ : new RegExp(`^${name}`),
  })
}

// showSessionDetails unfolds the session header on narrow screens, where the
// folder, model, mode and fork sit behind "⋯"; elsewhere it is a no-op.
export async function showSessionDetails(page: Page) {
  const more = page.getByRole('button', { name: 'Session details', exact: true, includeHidden: true })
  await more.waitFor({ state: 'attached' })
  if ((await more.isVisible()) && (await more.getAttribute('aria-expanded')) !== 'true') await more.click()
}

export async function openAppMenu(page: Page) {
  const accounts = page.getByRole('dialog', { name: 'Accounts & quotas', exact: true })
  const menu = page.getByRole('dialog', { name: 'App menu', exact: true })
  if (await accounts.isVisible()) await accounts.getByRole('button', { name: 'Back to app menu' }).click()
  if (!await menu.isVisible()) {
    await page.getByRole('button', { name: narrow(page) ? 'More' : 'App menu', exact: true }).click()
  }
  await expect(menu).toBeVisible()
  return menu
}

export async function chooseAppMenu(page: Page, name: string) {
  const menu = await openAppMenu(page)
  await menu.getByRole('button', { name, exact: true }).click()
}

export async function openSettingsCategory(page: Page, name: string) {
  await chooseAppMenu(page, 'Settings')
  const dialog = page.getByRole('dialog', { name: 'Settings', exact: true })
  await selectSettingsCategory(dialog, name)
  return dialog
}

export async function selectSettingsCategory(dialog: Locator, name: string) {
  await dialog.getByRole('navigation', { name: 'Settings sections' }).getByRole('button', { name, exact: true }).click()
}

export async function showTerminals(page: Page) {
  if (narrow(page)) await chooseAppMenu(page, 'Terminals')
  else await page.getByRole('radio', { name: /^Terminals/ }).click()
}

export async function showWorkspace(page: Page) {
  if (narrow(page)) await showPane(page, 'Sessions')
  else await page.getByRole('radio', { name: 'Workspace', exact: true }).click()
}

export async function showChanges(page: Page) {
  if (narrow(page)) {
    await showSessionDetails(page)
    await page.getByRole('button', { name: 'Changes', exact: true }).click()
  } else await dockButton(page, 'Changes').click()
}

// openNewSession opens the shared creation dialog from Sessions.
export async function openNewSession(page: Page) {
  const dialog = page.getByRole('dialog', { name: 'New session', exact: true })
  if (await dialog.isVisible()) return
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: 'New session…', exact: true }).click()
  await expect(dialog).toBeVisible()
}

export async function openProjectKnowledge(page: Page, cwd: string) {
  await showPane(page, 'Sessions')
  await page.getByRole('button', { name: `Project actions for ${cwd}`, exact: true }).click()
  await page.getByRole('button', { name: 'Project knowledge', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Project knowledge', exact: true })
  await expect(dialog).toBeVisible()
  return dialog
}

export async function showAccounts(page: Page) {
  const dialog = page.getByRole('dialog', { name: 'Accounts & quotas', exact: true })
  if (!await dialog.isVisible()) await chooseAppMenu(page, 'Accounts & quotas')
  await expect(dialog).toBeVisible()
  return dialog
}
