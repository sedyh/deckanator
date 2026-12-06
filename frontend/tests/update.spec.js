import { expect, test } from '@playwright/test'

test('settings can close during an update and reopen for progress or restart', async ({ page }) => {
  // Keep the real Svelte app, generated event names and Wails event dispatch.
  // Supply only the platform and release data a web browser cannot provide.
  await page.route(url => url.pathname.endsWith('/internal/app.js') && !url.searchParams.has('original'), route => {
    const original = new URL(route.request().url())
    original.searchParams.set('original', '1')
    return route.fulfill({ contentType: 'text/javascript', body: `
      export * from ${JSON.stringify(original.href)}
      export const GetVersion = async () => 'v1.0.0'
      export const GetSettings = async () => ({})
      export const GetIcons = async () => []
      export const GetProfiles = async () => [{ id: 'one', name: 'Profile 1', loader: 'vanilla' }]
      export const GetVanillaVersions = async () => []
      export const IsDeckDesktop = async () => false
      export const LogDebug = async () => {}
      export const QuitLauncher = async () => { window.quitCalled = true }
    ` })
  })
  await page.route(url => url.pathname.endsWith('/update/updateservice.js'), route => route.fulfill({
    contentType: 'text/javascript',
    body: `
      const offer = { revision: 1, status: 'available', resolved: true, version: 'v1.1.0' }
      const progress = { ...offer, revision: 2, status: 'working', stage: 'Downloading...', current: 1, total: 2 }
      const done = { ...offer, revision: 3, status: 'done' }
      const emit = data => window._wails.dispatchWailsEvent({ name: 'update:state', data })
      export const GetState = () => new Promise(resolve => { window.initialSnapshot = () => resolve(offer) })
      export const Check = async () => offer
      export const Install = () => new Promise(resolve => {
        window.installCalls = (window.installCalls || 0) + 1
        emit(progress)
        window.finishInstall = () => { emit(done); resolve(done); emit(progress); window.initialSnapshot() }
      })
    `,
  }))

  await page.goto('/')
  const settings = page.getByRole('button', { name: /Settings/i })
  const close = page.getByRole('button', { name: 'Done', exact: true })
  await settings.click()
  await page.getByRole('button', { name: 'Update to v1.1.0' }).click()
  const progress = page.getByRole('button', { name: 'Downloading... 50%' })
  await expect(progress).toBeVisible()
  await close.click()
  await expect(close).toHaveCount(0)
  await settings.click()
  await expect(progress).toBeVisible()
  await progress.click()
  await close.click()
  await expect(close).toHaveCount(0)
  await page.evaluate(() => window.finishInstall())
  await settings.click()
  await page.getByRole('button', { name: 'Restart to finish' }).click()
  expect(await page.evaluate(() => [window.installCalls, window.quitCalled])).toEqual([1, true])
})
