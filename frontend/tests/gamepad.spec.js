import { expect, test } from '@playwright/test'

async function openLauncher(page, webkitVersion) {
  await page.addInitScript(() => {
    window._wails = { environment: { OS: 'linux' } }
    Object.defineProperty(navigator, 'platform', { value: 'Linux x86_64' })
    window.pad = {
      id: 'Steam Virtual Gamepad', mapping: 'standard', axes: [0, 0],
      buttons: Array.from({ length: 17 }, () => ({ pressed: false, value: 0 })),
    }
    window.padReads = 0
    Object.defineProperty(navigator, 'getGamepads', { value: () => { window.padReads++; return [window.pad] } })
  })
  await page.route('**/wails/runtime', route => {
    const { object, method } = route.request().postDataJSON()
    const reply = object === 8 && method === 1 ? { PlatformInfo: { 'webkit2gtk-runtime': webkitVersion } } : null
    return route.fulfill({ contentType: 'application/json', body: JSON.stringify(reply) })
  })
  await page.route(url => url.pathname.endsWith('/internal/app.js') && !url.searchParams.has('original'), route => {
    const original = new URL(route.request().url())
    original.searchParams.set('original', '1')
    return route.fulfill({ contentType: 'text/javascript', body: `
      export * from ${JSON.stringify(original.href)}
      export const GetSettings = async () => ({})
      export const GetIcons = async () => []
      export const GetProfiles = async () => [{ id: 'one', name: 'Test profile', loader: 'fabric', mcVersion: '26.3', fabricLoaderVersion: '0.20.1' }]
      export const GetVanillaVersions = async () => [{ id: '26.3' }]
      export const GetLoaderGameVersions = async () => ['26.3']
      export const GetLoaderVersions = async () => [{ version: '0.20.1' }]
      export const IsInstalled = async () => true
      export const IsDeckDesktop = async () => false
      export const LogDebug = async () => {}
      export const ListMods = async () => []
      export const SearchMods = async () => ({ hits: [], total_hits: 0 })
      export const SaveProfile = async () => {}
      export const Launch = () => new Promise((resolve, reject) => {
        window.finishGame = crash => crash ? reject(new Error('game stopped')) : resolve()
      })
      export const StopGame = async () => { window.stopped = true; window.finishGame(false) }
    ` })
  })
  await page.goto('/')
  await expect(page.getByRole('button', { name: 'Play', exact: true })).toBeVisible()
  await page.evaluate(() => window.dispatchEvent(new Event('gamepadconnected')))
  await expect.poll(() => page.evaluate(() => window.padReads)).toBeGreaterThan(0)
}

async function setButton(page, index, value) {
  await page.evaluate(async ({ index, value }) => {
    window.pad.buttons[index] = { pressed: value > 0, value }
    await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)))
  }, { index, value })
}

for (const [version, west, north] of [['2.54.2', 3, 2], ['2.54.3', 2, 3]]) {
  test(`physical X opens Settings and Y opens Mods with WebKitGTK ${version}`, async ({ page }) => {
    await openLauncher(page, version)
    await setButton(page, west, 1)
    await expect(page.getByRole('button', { name: 'Done', exact: true })).toBeVisible()
    await setButton(page, west, 0)
    await page.keyboard.press('Escape')
    await expect(page.getByRole('button', { name: 'Done', exact: true })).toHaveCount(0)
    await setButton(page, north, 1)
    await expect(page.getByPlaceholder('Search...')).toBeVisible()
  })
}

test('Minecraft owns held controls until it exits, including after a crash', async ({ page }) => {
  await openLauncher(page, '2.54.4')
  const play = page.getByRole('button', { name: 'Play', exact: true })
  const settings = page.getByRole('button', { name: 'Done', exact: true })
  for (const crash of [false, true]) {
    await play.click()
    await page.waitForFunction(() => typeof window.finishGame === 'function')
    const reads = await page.evaluate(() => window.padReads)
    await setButton(page, 6, 0.6)
    await setButton(page, 7, 1)
    await setButton(page, 2, 1)
    expect(await page.evaluate(() => window.padReads)).toBe(reads)
    await page.evaluate(crash => { window.finishGame(crash); delete window.finishGame }, crash)
    await expect(play).toBeVisible()
    await expect.poll(() => page.evaluate(() => window.padReads)).toBeGreaterThan(reads)
    await expect(settings).toHaveCount(0)
    for (const index of [2, 6, 7]) await setButton(page, index, 0)
    await setButton(page, 2, 1)
    await expect(settings).toBeVisible()
    await setButton(page, 2, 0)
    await settings.click()
  }
})

test('switching back to the open launcher lets the controller stop Minecraft', async ({ page }) => {
  await openLauncher(page, '2.54.4')
  await page.getByRole('button', { name: 'Play', exact: true }).click()
  await page.waitForFunction(() => typeof window.finishGame === 'function')
  await page.evaluate(() => {
    Object.defineProperty(document, 'hasFocus', { configurable: true, value: () => false })
    window.dispatchEvent(new Event('blur'))
  })
  await setButton(page, 0, 1)
  await page.evaluate(() => { delete document.hasFocus; window.dispatchEvent(new Event('focus')) })
  await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeVisible()
  await setButton(page, 0, 0)
  await setButton(page, 0, 1)
  await expect.poll(() => page.evaluate(() => window.stopped)).toBe(true)
})
