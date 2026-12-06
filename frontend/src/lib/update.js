import { writable } from 'svelte/store'
import { Events } from '@wailsio/runtime'
import { UpdateState } from '../../bindings/events/index.js'
import { Check, GetState, Install } from '../../bindings/deckanator/internal/update/updateservice.js'

/** @type {import('../../bindings/deckanator/internal/update/models.js').State} */
let latest = { revision: -1, status: '', resolved: false, version: '', stage: '', current: 0, total: 0, error: '' }
const { subscribe, set } = writable(latest)
export const updateState = { subscribe }

function accept(state) {
  if (state.revision <= latest.revision) return
  latest = state
  set(state)
}

function receive(call) {
  const revision = latest.revision
  return call.then(accept).catch(err => {
    console.error('[update]', err)
    if (latest.revision === revision && latest.status !== 'working' && latest.status !== 'done') {
      set({ ...latest, status: 'error', resolved: true, error: String(err) })
    }
  })
}

export function watchUpdates() {
  const off = Events.On(UpdateState, ({ data }) => accept(data))
  receive(GetState())
  return off
}

export function startUpdateCheck() { return receive(Check()) }
export function installUpdate(version) { return receive(Install(version)) }
