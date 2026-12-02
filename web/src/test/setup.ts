import '@testing-library/jest-dom/vitest'
import { cleanup } from '@testing-library/react'
import { afterEach } from 'vitest'
import { resetStableOrders } from '../lib/stable-order'
import { resetChangesViews } from '../stores/changesView'
import { resetAnswers } from '../stores/answers'

afterEach(cleanup)
// Each test is a fresh page: lists start in their natural order, and the
// Changes panel with nothing open.
afterEach(resetStableOrders)
afterEach(resetChangesViews)
// Nor half-filled answers to requests.
afterEach(resetAnswers)

// Node 22+ ships its own global localStorage, which is undefined without
// --localstorage-file and shadows jsdom's. Tests get an in-memory one.
if (typeof globalThis.localStorage?.clear !== 'function') {
  const data = new Map<string, string>()
  const storage: Storage = {
    get length() {
      return data.size
    },
    clear: () => data.clear(),
    getItem: (k) => data.get(k) ?? null,
    key: (i) => [...data.keys()][i] ?? null,
    removeItem: (k) => void data.delete(k),
    setItem: (k, v) => void data.set(k, String(v)),
  }
  Object.defineProperty(globalThis, 'localStorage', { value: storage, configurable: true })
}

// jsdom has <dialog> but no showModal/close.
if (typeof HTMLDialogElement !== 'undefined' && !HTMLDialogElement.prototype.showModal) {
  HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
    this.setAttribute('open', '')
  }
  HTMLDialogElement.prototype.close = function (this: HTMLDialogElement) {
    this.removeAttribute('open')
    this.dispatchEvent(new Event('close'))
  }
}
