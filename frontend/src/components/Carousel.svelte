<script>
  import { createEventDispatcher, onMount, onDestroy } from 'svelte'
  import { IconSettings, IconTrash, IconFolder } from '../lib/icons.js'
  import { OpenProfileDir } from '../../bindings/deckanator/internal/app.js'

  export let profiles = []
  export let icons = []
  export let selectedIndex = 0
  export let checking = false
  export let installPct = -1
  export let installProfileId = ''
  export let installedMap = {}

  const dispatch = createEventDispatcher()

  export let mode = 'nav'
  export let actionIdx = 0  // 0=files, 1=rename, 2=delete

  let carouselEl

  export function navigateLeft(keepAction = false) {
    if (selectedIndex > 0) { selectedIndex--; mode = keepAction ? 'action' : 'nav' }
  }
  export function navigateRight(keepAction = false) {
    if (selectedIndex < profiles.length - 1) { selectedIndex++; mode = keepAction ? 'action' : 'nav' }
  }
  export function focusCarousel() { carouselEl?.focus() }
  export function enterAction(idx = -1) {
    if (!profile) return
    carouselEl?.focus()
    mode = 'action'
    if (idx >= 0) actionIdx = idx
  }
  export function getMode() { return mode }
  export function actionUp() {
    if (mode !== 'action') return false
    actionIdx = Math.max(0, actionIdx - 1)
    return true
  }
  export function actionDown() {
    if (mode !== 'action') return false
    if (actionIdx < 2) { actionIdx++; return true }
    mode = 'nav'
    dispatch('enterPanel')
    return true
  }
  export function actionConfirm() {
    if (mode !== 'action') return false
    if (actionIdx === 0) profile && OpenProfileDir(profile.id)
    else if (actionIdx === 1) startEdit()
    else deleteProfile()
    return true
  }
  export function actionCancel() {
    if (mode === 'action') { mode = 'nav'; return true }
    return false
  }
  export function editCommit()    { if (mode !== 'edit') return false; commitEdit();  return true }
  export function editCancel()    { if (mode !== 'edit') return false; cancelEdit();  return true }
  export function editNextField() { if (mode !== 'edit') return false; if (editField === 'name') switchEditField('nick'); return true }
  export function editPrevField() { if (mode !== 'edit') return false; if (editField === 'nick') switchEditField('name'); return true }
  let editValue = ''
  let editNick  = ''
  let editField = 'name'  // 'name' | 'nick'
  let nameInputEl, nickInputEl

  const iconMap = {}
  $: icons.forEach(ic => { iconMap[ic.id] = ic })

  function getIcon(iconId) {
    return iconMap[iconId] || { emoji: '🎮', bg: '#2a2d3d' }
  }

  $: profile = profiles[selectedIndex] ?? null

  function enterActionMode() {
    if (!profile) return
    mode = 'action'
    actionIdx = 0
  }

  function startEdit() {
    if (!profile) return
    editValue = profile.name
    editNick  = profile.playerName || 'Player'
    editField = 'name'
    mode = 'edit'
  }

  function commitEdit(returnToAction = true) {
    if (profile) {
      const name = editValue.trim() || profile.name
      const nick = editNick.trim() || 'Player'
      dispatch('save', { ...profile, name, playerName: nick })
    }
    if (returnToAction) {
      mode = 'action'
      actionIdx = 1
    } else {
      mode = 'nav'
    }
    carouselEl?.focus()
  }

  function cancelEdit() {
    mode = 'action'
    actionIdx = 1
    carouselEl?.focus()
  }

  function switchEditField(to) {
    editField = to
    if (to === 'name') nameInputEl?.focus()
    else               nickInputEl?.focus()
  }

  $: if (mode === 'edit' && nameInputEl) nameInputEl.focus()

  function deleteProfile() {
    if (profile) dispatch('delete', profile.id)
    mode = 'nav'
  }

  let touchStartX = 0

  function handleTouchStart(e) {
    touchStartX = e.touches[0].clientX
  }

  function handleTouchEnd(e) {
    const dx = e.changedTouches[0].clientX - touchStartX
    if (Math.abs(dx) < 40) return
    if (dx < 0 && selectedIndex < profiles.length - 1) { selectedIndex++; mode = 'nav' }
    if (dx > 0 && selectedIndex > 0)                   { selectedIndex--; mode = 'nav' }
  }

  // One gesture = one step. A fixed unlock timer lets macOS trackpad
  // momentum (which can outlive any reasonable delay) trigger a second
  // step; instead re-arm only when the wheel stream decays to noise or
  // goes quiet, i.e. the physical gesture actually ended.
  let wheelArmed = true
  let wheelIdleTimer = null

  function handleWheel(e) {
    if (Math.abs(e.deltaX) < Math.abs(e.deltaY)) return
    if (document.querySelector('.wrap.open')) return

    clearTimeout(wheelIdleTimer)
    wheelIdleTimer = setTimeout(() => { wheelArmed = true }, 150)

    const mag = Math.abs(e.deltaX)
    if (mag < 8) { wheelArmed = true; return }
    if (mag < 30) return
    e.preventDefault()
    if (!wheelArmed) return
    wheelArmed = false
    if (e.deltaX > 0 && selectedIndex < profiles.length - 1) { selectedIndex++; mode = 'nav' }
    if (e.deltaX < 0 && selectedIndex > 0)                   { selectedIndex--; mode = 'nav' }
  }

  function handleMousedown(e) {
    if (mode === 'action' && carouselEl && !carouselEl.contains(e.target)) {
      mode = 'nav'
    }
  }

  onMount(() => {
    window.addEventListener('wheel', handleWheel, { passive: false })
    window.addEventListener('mousedown', handleMousedown)
  })
  onDestroy(() => {
    window.removeEventListener('wheel', handleWheel)
    window.removeEventListener('mousedown', handleMousedown)
  })

  function handleKeydown(_e) {
    // Navigation and action handling centralized in App.svelte's global
    // keydown handler so synthetic events from gamepad polling (dispatched
    // to window) reach the same code path as native events. Edit mode keeps
    // its own inline input handlers.
  }

  $: hints = []
</script>

<!-- svelte-ignore a11y-no-noninteractive-tabindex -->
<!-- svelte-ignore a11y-no-noninteractive-element-interactions -->
<div
  class="carousel"
  tabindex="0"
  role="listbox"
  bind:this={carouselEl}
  on:keydown={handleKeydown}
>
  <!-- svelte-ignore a11y-no-static-element-interactions -->
  <div
    class="track"
    on:touchstart={handleTouchStart}
    on:touchend={handleTouchEnd}
  >
    {#each profiles as item, i}
      {@const offset = i - selectedIndex}
      {@const isActive = offset === 0}
      {@const isAdjacent = Math.abs(offset) === 1}

      {#if Math.abs(offset) <= 2}
        <!-- svelte-ignore a11y-click-events-have-key-events -->
        <div
          class="card-wrap"
          class:adjacent={isAdjacent}
          style="
            transform: translateX({offset * 13.89}rem) scale({isActive ? 1 : 0.82}) translateZ(0);
            opacity: {isActive ? 1 : Math.abs(offset) === 1 ? 0.4 : 0};
            z-index: {10 - Math.abs(offset)};
            pointer-events: {isActive || isAdjacent ? 'auto' : 'none'};
          "
          on:click={() => { if (!isActive) { selectedIndex = i; mode = 'nav' } }}
        >
          <div class="card-label">
            {#if mode === 'edit' && isActive}
              <div class="label-row">
                <input
                  bind:this={nameInputEl}
                  class="name-input"
                  class:input-active={editField === 'name'}
                  placeholder="Name"
                  maxlength="15"
                  bind:value={editValue}
                  on:blur={(e) => { if (mode === 'edit' && !(e.currentTarget?.closest('.card-label')?.contains(/** @type {Node} */ (e.relatedTarget)))) commitEdit(false) }}
                  on:focus={() => editField = 'name'}
                />
              </div>
              <div class="label-row">
                <input
                  bind:this={nickInputEl}
                  class="name-input name-input-nick"
                  class:input-active={editField === 'nick'}
                  placeholder="Username"
                  maxlength="16"
                  bind:value={editNick}
                  on:blur={(e) => { if (mode === 'edit' && !(e.currentTarget?.closest('.card-label')?.contains(/** @type {Node} */ (e.relatedTarget)))) commitEdit(false) }}
                  on:focus={() => editField = 'nick'}
                />
                <span class="label-id">#{item.id}</span>
              </div>
            {:else}
              <div class="label-row">
                <span class="label-name">{item.name.slice(0, 15)}</span>
              </div>
              <div class="label-row">
                <span class="label-nick">{(item.playerName || 'Player').slice(0, 16)}</span>
                <span class="label-id">#{item.id}</span>
              </div>
            {/if}
          </div>

          <div class="card profile-card" class:active={isActive}>
            <div class="art" style="background:{getIcon(item.icon).bg}">
              <span
                class="emoji"
                class:dim={isActive && checking || (item.id === installProfileId && installPct >= 0)}
                class:not-installed={installedMap[item.id] !== true && !(item.id === installProfileId && installPct >= 0)}
              >{getIcon(item.icon).emoji}</span>
              {#if item.id === installProfileId && installPct >= 0}
                <div class="art-fill" style="--reveal:{installPct}%" />
              {:else if isActive && checking}
                <span class="art-spinner" />
              {/if}
            </div>

            <div class="btns" class:btns-inactive={!isActive}>
              {#if mode === 'action' && isActive}
                <button
                  class="action-btn"
                  class:focused={actionIdx === 0}
                  tabindex="-1"
                  on:click|stopPropagation={() => OpenProfileDir(item.id)}
                  on:mouseenter={() => actionIdx = 0}
                >
                  <span class="btn-icon">{@html IconFolder}</span>
                  <span>Files</span>
                </button>
                <div class="btn-sep"></div>
                <button
                  class="action-btn"
                  class:focused={actionIdx === 1}
                  tabindex="-1"
                  on:click|stopPropagation={startEdit}
                  on:mouseenter={() => actionIdx = 1}
                >
                  <span class="btn-icon">{@html IconSettings}</span>
                  <span>Rename</span>
                </button>
                <div class="btn-sep"></div>
                <button
                  class="action-btn danger"
                  class:focused={actionIdx === 2}
                  tabindex="-1"
                  on:click|stopPropagation={deleteProfile}
                  on:mouseenter={() => actionIdx = 2}
                >
                  <span class="btn-icon">{@html IconTrash}</span>
                  <span>Delete</span>
                </button>
              {:else}
                <button class="action-btn" tabindex="-1" on:click|stopPropagation={() => OpenProfileDir(item.id)}>
                  <span class="btn-icon">{@html IconFolder}</span>
                  <span>Files</span>
                </button>
                <div class="btn-sep"></div>
                <button class="action-btn" tabindex="-1" on:click|stopPropagation={startEdit}>
                  <span class="btn-icon">{@html IconSettings}</span>
                  <span>Rename</span>
                </button>
                <div class="btn-sep"></div>
                <button class="action-btn danger" tabindex="-1" on:click|stopPropagation={deleteProfile}>
                  <span class="btn-icon">{@html IconTrash}</span>
                  <span>Delete</span>
                </button>
              {/if}
            </div>
          </div>
        </div>
      {/if}
    {/each}

    {#if profiles.length === 0}
      <div class="empty-state">No profiles yet</div>
    {/if}
  </div>

  <div class="dots">
    {#each profiles as _, i}
      <button
        class="dot"
        class:active={i === selectedIndex}
        on:click={() => { selectedIndex = i; mode = 'nav' }}
        tabindex="-1"
      />
    {/each}
  </div>

</div>

<style>
  .carousel {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.56rem;
    outline: none;
  }

  .track {
    position: relative;
    width: 13.33rem;
    height: 8.22rem;
    display: flex;
    align-items: flex-end;
    justify-content: center;
    overflow: visible;
  }

  .card-wrap {
    position: absolute;
    bottom: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0.33rem;
    transition: transform 200ms cubic-bezier(.25,.46,.45,.94),
                opacity   200ms ease;
    will-change: transform, opacity;
  }
  .card-wrap.adjacent { cursor: pointer; }

  .card-label {
    width: 13.33rem;
    display: flex;
    flex-direction: column;
    gap: 0.1rem;
  }

  .label-row {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
    white-space: nowrap;
  }

  .label-name {
    font-size: 0.78rem;
    font-weight: 700;
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .label-nick {
    font-size: 0.67rem;
    font-weight: 400;
    color: var(--accent);
    overflow: hidden;
    text-overflow: ellipsis;
    flex: 1;
  }

  .label-id {
    font-size: 0.61rem;
    font-weight: 400;
    color: var(--text-sub);
    font-family: monospace;
    flex-shrink: 0;
  }

  .name-input {
    font-size: 0.78rem;
    font-weight: 700;
    background: transparent;
    color: var(--text);
    border: none;
    outline: none;
    border-bottom: 2px solid rgba(255,255,255,0.15);
    flex: 1;
    min-width: 0;
    padding: 0 0 0.1rem;
    caret-color: var(--accent);
    opacity: 0.45;
  }

  .name-input.input-active {
    border-bottom-color: var(--accent);
    opacity: 1;
  }

  .name-input-nick {
    font-size: 0.67rem;
    font-weight: 400;
  }

  .card {
    width: 13.33rem;
    height: 6.67rem;
    display: flex;
    flex-direction: row;
  }

  .art {
    width: 6.67rem;
    height: 6.67rem;
    flex-shrink: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    position: relative;
  }

  .emoji {
    font-size: 3.33rem;
    line-height: 1;
    filter: drop-shadow(0 0.11rem 0.44rem rgba(0,0,0,0.5));
    transition: opacity 150ms ease;
  }
  .emoji.dim { opacity: 0.25; }
  .emoji.not-installed { opacity: 0.4; filter: drop-shadow(0 0.11rem 0.44rem rgba(0,0,0,0.5)) grayscale(0.6); }

  .art-fill {
    position: absolute;
    inset: 0;
    background: rgba(0,0,0,0.72);
    clip-path: inset(0 0 var(--reveal) 0);
    transition: clip-path 350ms ease;
  }

  .art-spinner {
    position: absolute;
    width: 1.67rem;
    height: 1.67rem;
    border: 0.17rem solid rgba(255,255,255,0.15);
    border-top-color: rgba(255,255,255,0.8);
    border-radius: 50%;
    animation: art-spin 0.7s linear infinite;
  }

  @keyframes art-spin { to { transform: rotate(360deg); } }

  .btns {
    flex: 1;
    display: flex;
    flex-direction: column;
    background: var(--card-btn);
  }
  .btns-inactive { pointer-events: none; }

  .action-btn {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 0.56rem;
    padding: 0 0.78rem;
    font-size: 0.72rem;
    font-weight: 400;
    color: var(--text-sub);
    background: transparent;
    transition: background var(--t), color var(--t), font-weight var(--t);
    white-space: nowrap;
  }
  .action-btn:hover { background: rgba(255,255,255,0.16); color: var(--text); font-weight: 700; }
  .action-btn.focused { background: rgba(255,255,255,0.16); color: var(--text); font-weight: 700; box-shadow: inset 0 0 0 2px var(--accent); }
  .action-btn.danger:hover { background: rgba(217,95,95,0.12); color: var(--red); font-weight: 700; }
  .action-btn.danger.focused { background: rgba(217,95,95,0.12); color: var(--red); font-weight: 700; box-shadow: inset 0 0 0 2px var(--accent); }

  .btn-icon {
    display: flex;
    align-items: center;
    flex-shrink: 0;
    color: inherit;
  }
  .btn-icon :global(svg) { width: 0.78rem; height: 0.78rem; }

  .btn-sep {
    height: 1px;
    background: var(--card-sep);
  }


  /* ── Dots ── */
  .dots { display: flex; gap: 0.33rem; align-items: center; min-height: 0.33rem; margin-top: 0.33rem; }
  .dot {
    width: 0.33rem;
    height: 0.33rem;
    border-radius: 50%;
    background: rgba(255,255,255,0.2);
    transition: background var(--t), transform var(--t);
    cursor: pointer;
  }
  .dot.active {
    background: var(--accent);
    transform: scale(1.5);
  }


  .empty-state {
    color: var(--text-sub);
    font-size: 0.72rem;
    position: absolute;
    top: 50%;
    transform: translateY(-50%);
  }
</style>
