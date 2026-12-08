import { expect, test } from '@playwright/test'

test('selects a compatible Minecraft and NeoForge build and saves the installed selection', async ({ page }) => {
  await page.route(url => url.pathname.endsWith('/internal/app.js') && !url.searchParams.has('original'), route => {
    const original = new URL(route.request().url())
    original.searchParams.set('original', '1')
    return route.fulfill({ contentType: 'text/javascript', body: `
      export * from ${JSON.stringify(original.href)}
      export const GetVersion = async () => 'dev'
      export const GetSettings = async () => ({})
      export const GetIcons = async () => []
      export const GetProfiles = async () => [{ id: 'one', name: 'Test profile', loader: 'vanilla' }]
      export const GetVanillaVersions = async () => [{ id: '26.4' }, { id: '26.3' }, { id: '1.20.6' }, { id: '1.20.4' }]
      export const GetLoaderGameVersions = async loader => loader === 'neoforge' ? ['26.3', '1.20.6', '1.20.4'] : []
      export const GetLoaderVersions = async (loader, game) => loader === 'neoforge' && game === '26.3'
        ? [{ version: '26.3.0.119' }, { version: '26.3.0.118' }] : []
      export const SaveProfile = async profile => { window.savedProfile = profile }
      export const Install = async (...args) => { window.installArgs = args }
      export const IsInstalled = async () => Boolean(window.installArgs)
      export const IsDeckDesktop = async () => false
      export const CountWorlds = async () => 0
      export const LogDebug = async () => {}
    ` })
  })
  await page.route(url => url.pathname.endsWith('/update/updateservice.js'), route => route.fulfill({
    contentType: 'text/javascript', body: 'export const GetState = async () => ({}); export const Check = GetState; export const Install = GetState',
  }))
  await page.goto('/')
  await page.getByRole('button', { name: 'Vanilla', exact: true }).click()
  await page.getByRole('option', { name: 'NeoForge', exact: true }).click()
  await page.getByRole('button', { name: '26.3', exact: true }).click()
  await expect(page.getByRole('option', { name: '26.4', exact: true })).toHaveCount(0)
  await page.getByRole('option', { name: '1.20.4', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Java 17', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Download', exact: true })).toBeDisabled()
  await page.getByRole('button', { name: '1.20.4', exact: true }).click()
  await page.getByRole('option', { name: '1.20.6', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Java 21', exact: true })).toBeVisible()
  await page.getByRole('button', { name: '1.20.6', exact: true }).click()
  await page.getByRole('option', { name: '26.3', exact: true }).click()
  await page.getByRole('button', { name: '26.3.0.119', exact: true }).click()
  await page.getByRole('option', { name: '26.3.0.118', exact: true }).click()
  await page.getByRole('button', { name: 'Download', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Play', exact: true })).toBeVisible()
  expect(await page.evaluate(() => window.installArgs)).toEqual(['neoforge', '26.3', '26.3.0.118', 'java-runtime-epsilon'])
  expect(await page.evaluate(() => window.savedProfile)).toMatchObject({ loader: 'neoforge', mcVersion: '26.3', fabricLoaderVersion: '26.3.0.118' })
})
