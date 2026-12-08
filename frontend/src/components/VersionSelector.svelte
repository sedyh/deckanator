<script>
  import { createEventDispatcher } from 'svelte'
  import SteamSelect from './SteamSelect.svelte'

  export let loader = 'vanilla'
  export let mcVersions = []
  export let selectedMC = ''
  export let loaderVersions = []
  export let selectedLoaderVersion = ''
  export let selectedJava = ''
  export let locked = false
  export let disabled = false

  const dispatch = createEventDispatcher()

  let loaderSel, mcSel, loaderVersionSel, javaSel

  const loaderOptions = [
    { value: 'vanilla', label: 'Vanilla' },
    { value: 'fabric',  label: 'Fabric' },
    { value: 'quilt',   label: 'Quilt' },
    { value: 'neoforge', label: 'NeoForge' },
  ]

  $: loaderLabel = loaderOptions.find(o => o.value === loader)?.label ?? loader

  export function focusLoader() { loaderSel?.focus() }
  export function focusMC()     { mcSel?.focus() }
  export function focusLoaderVersion() { loaderVersionSel?.focus() }
  export function focusJava()   { javaSel?.focus() }

  export function fieldOfNode(n) {
    if (loaderSel?.containsNode(n)) return 'loader'
    if (mcSel?.containsNode(n))     return 'mc'
    if (loaderVersionSel?.containsNode(n)) return 'loaderVersion'
    if (javaSel?.containsNode(n))   return 'java'
    return null
  }

  $: mcOptions     = mcVersions.map(v => ({ value: v.id, label: v.id }))
  $: loaderVersionOptions = loaderVersions.map(v => ({ value: v.version, label: v.version }))
  $: javaOptions   = javaOptionsForMC(selectedMC, loader)

  $: {
    if (javaOptions.length > 0 && !javaOptions.find(o => o.value === selectedJava)) {
      selectedJava = javaOptions[0].value
    }
  }

  $: javaLabel = javaOptions.find(o => o.value === selectedJava)?.label ?? selectedJava

  function javaOptionsForMC(id, activeLoader) {
    if (!id) return []
    const parts = id.split('.')
    const major = parseInt(parts[0] || '0')
    if (major >= 26) return [
      { value: 'java-runtime-epsilon', label: 'Java 25' }
    ]
    if (major !== 1) return [
      { value: 'java-runtime-delta', label: 'Java 21' }
    ]
    const minor = parseInt(parts[1] || '0')
    const patch = parseInt(parts[2] || '0')
    if (minor >= 21 || (minor === 20 && patch >= 5)) return [
      { value: 'java-runtime-delta', label: 'Java 21' }
    ]
    if (minor >= 18) {
      const java17 = { value: 'java-runtime-gamma', label: 'Java 17' }
      if (activeLoader === 'neoforge') return [java17]
      return [java17, { value: 'java-runtime-delta', label: 'Java 21' }]
    }
    if (minor === 17) return [
      { value: 'java-runtime-alpha', label: 'Java 16' },
      { value: 'java-runtime-gamma', label: 'Java 17' }
    ]
    return [{ value: 'jre-legacy', label: 'Java 8' }]
  }

  function onLoaderChange(e) { loader         = e.detail; dispatch('change', { field: 'loader' }) }
  function onMCChange(e)     { selectedMC     = e.detail; dispatch('change', { field: 'mc' }) }
  function onLoaderVersionChange(e) { selectedLoaderVersion = e.detail; dispatch('change', { field: 'loaderVersion' }) }
  function onJavaChange(e)   { selectedJava   = e.detail; dispatch('change', { field: 'java' }) }
</script>

<div class="rows">
  <div class="row">
    <span class="row-label">Loader</span>
    {#if locked}
      <span class="val-locked">{loaderLabel}</span>
    {:else}
      <SteamSelect
        bind:this={loaderSel}
        value={loader}
        options={loaderOptions}
        {disabled}
        on:change={onLoaderChange}
      />
    {/if}
  </div>

  <div class="row">
    <span class="row-label">Minecraft</span>
    {#if locked}
      <span class="val-locked">{selectedMC || '—'}</span>
    {:else}
      <SteamSelect
        bind:this={mcSel}
        value={selectedMC}
        options={mcOptions}
        disabled={disabled || mcVersions.length === 0}
        on:change={onMCChange}
      />
    {/if}
  </div>

  {#if loader !== 'vanilla'}
    <div class="row">
      <span class="row-label">{loaderLabel}</span>
      {#if locked}
        <span class="val-locked">{selectedLoaderVersion || '—'}</span>
      {:else}
        <SteamSelect
          bind:this={loaderVersionSel}
          value={selectedLoaderVersion}
          options={loaderVersionOptions}
          disabled={disabled || loaderVersions.length === 0}
          on:change={onLoaderVersionChange}
        />
      {/if}
    </div>
  {/if}

  <div class="row">
    <span class="row-label">Java</span>
    {#if locked}
      <span class="val-locked">{javaLabel || '—'}</span>
    {:else}
      <SteamSelect
        bind:this={javaSel}
        value={selectedJava}
        options={javaOptions}
        disabled={disabled || javaOptions.length === 0}
        on:change={onJavaChange}
      />
    {/if}
  </div>
</div>

<style>
  .rows {
    display: flex;
    flex-direction: column;
    gap: 0;
    width: 100%;
  }

  .row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0.33rem 0;
    gap: 0.5rem;
  }

  .row :global(.wrap) {
    width: 9rem;
    flex-shrink: 0;
  }

  .row-label {
    font-size: 0.78rem;
    font-weight: 700;
    color: var(--text);
  }

  .val-locked {
    font-size: 0.78rem;
    font-weight: 400;
    color: var(--text-sub);
    padding: 0.39rem 0 0.39rem 0.78rem;
  }
</style>
