import { expect, test } from '@playwright/test'

test('mod selection explains the loader mismatch and repairs installed dependencies', async ({ page }) => {
  await page.route(url => url.pathname.endsWith('/internal/app.js') && !url.searchParams.has('original'), route => {
    const original = new URL(route.request().url())
    original.searchParams.set('original', '1')
    return route.fulfill({ contentType: 'text/javascript', body: `
      export * from ${JSON.stringify(original.href)}
      const profile = { id: 'one', name: 'Profile 1', loader: 'fabric', mcVersion: '26.3', fabricLoaderVersion: '0.20.1' }
      const hit = (id, title) => ({ project_id: id, project_type: 'mod', title, categories: [], versions: ['26.4', '26.3'] })
      const control = hit('control', 'Controlify')
      const theurgy = hit('theurgy', 'Theurgy')
      const broken = hit('offline', 'Network test')
      const file = { id: 'control-v', version_number: '4.0.0', game_versions: ['26.3'], files: [] }
      const builds = { versions: [file], reason: '' }
      export const GetProfiles = async () => [profile]
      export const SaveProfile = async saved => {
        if (saved.mcVersion !== '26.3' || saved.loader !== 'fabric' || saved.fabricLoaderVersion !== '0.20.1') {
          throw Error('Wrong saved profile target ' + JSON.stringify(saved))
        }
      }
      export const GetVersion = async () => 'dev'
      export const GetSettings = async () => ({})
      export const GetIcons = async () => []
      export const GetVanillaVersions = async () => [{ id: '26.3', type: 'release' }]
      export const GetLoaderGameVersions = async () => ['26.3']
      export const GetLoaderVersions = async () => [{ version: '0.20.1' }]
      export const GetDatapackManagerStatus = async () => ({})
      export const CountWorlds = async () => 0
      export const IsInstalled = async () => true
      export const IsDeckDesktop = async () => false
      export const LogDebug = async () => {}
      export const SetOnScreenKeyboard = async () => {}
      export const ListMods = async () => [{ ...hit('existing', 'Installed library'), icon_url: '/icon.png', description: 'Library', version_id: 'wrong-game', filename: 'library-26.4.jar' }]
      export const SearchMods = async () => ({ hits: [control, theurgy, broken], total_hits: 3 })
      export const GetModVersions = async (id, game, kind, loader) => {
        if (game !== '26.3' || kind !== 'mod' || loader !== 'fabric') throw Error('Wrong target')
        if (id === 'theurgy') return new Promise(resolve => {
          window.finishTheurgy = () => resolve({ versions: [], reason: 'No Fabric build for Minecraft 26.3. Published for NeoForge.' })
        })
        if (id === 'offline' && !window.networkRestored) throw Error('HTTP 503')
        return builds
      }
      window.installs = []
      export const InstallMod = async (...args) => { window.installs.push(args) }
      export const RepairMods = async (...args) => { window.repairArgs = args; return 2 }
    ` })
  })
  await page.route(url => url.pathname.endsWith('/update/updateservice.js'), route => route.fulfill({
    contentType: 'text/javascript', body: 'export const GetState = async () => ({}); export const Check = GetState; export const Install = GetState',
  }))

  await page.goto('/')
  await expect(page.getByText('Profile 1', { exact: true }).first()).toBeVisible()
  await page.keyboard.press('m')
  const rows = page.locator('.mod-row')
  const control = rows.filter({ hasText: 'Controlify' })
  const theurgy = rows.filter({ hasText: 'Theurgy' })
  await control.click()
  await expect(page.getByRole('button', { name: 'Install', exact: true })).toBeEnabled()
  await theurgy.click()
  await expect(page.getByRole('button', { name: 'Checking builds…' })).toBeDisabled()
  await page.keyboard.press('Enter')
  await page.keyboard.press('Enter')
  expect(await page.evaluate(() => window.installs)).toEqual([])
  await page.evaluate(() => window.finishTheurgy())
  await expect(page.getByText('No Fabric build for Minecraft 26.3. Published for NeoForge.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'No compatible build' })).toBeDisabled()
  await expect(theurgy.locator('.ver-badge')).toHaveCount(0)
  await expect(control.locator('.ver-badge')).toHaveText('26.3')

  await rows.filter({ hasText: 'Network test' }).click()
  await expect(page.getByText(/Could not load versions.*503/)).toBeVisible()
  await page.evaluate(() => { window.networkRestored = true })
  await page.getByRole('button', { name: 'Retry' }).click()
  await expect(page.getByRole('button', { name: 'Install', exact: true })).toBeEnabled()
  await control.click()
  await page.getByRole('button', { name: 'Install', exact: true }).click()
  await expect.poll(() => page.evaluate(() => window.installs)).toEqual([['one', 'control', 'control-v', 'mod', 'fabric', '26.3', '0.20.1']])
  await page.getByRole('button', { name: 'Installed', exact: true }).click()
  const legacy = rows.filter({ hasText: 'Installed library' })
  await legacy.click()
  await expect(legacy.locator('.ver-badge')).toHaveCount(0)
  await expect(legacy).toContainText('Check build')
  await expect(page.getByText(/Installed file library-26.4.jar/)).toBeVisible()
  await page.getByRole('button', { name: 'Repair dependencies' }).click()
  await expect(page.getByText('Repaired 2 projects.')).toBeVisible()
  expect(await page.evaluate(() => window.repairArgs)).toEqual(['one', 'fabric', '26.3', '0.20.1'])
})
