import { afterEach } from 'vitest'
import { cleanup } from '@testing-library/react'

// jsdom does not expose Web Crypto's randomUUID in every version; the chat
// optimistic-message path relies on it, so polyfill from Node when missing.
if (typeof globalThis.crypto?.randomUUID !== 'function') {
  let counter = 0
  Object.defineProperty(globalThis.crypto, 'randomUUID', {
    configurable: true,
    value: () => `00000000-0000-4000-8000-${String(++counter).padStart(12, '0')}`,
  })
}

afterEach(() => {
  cleanup()
  localStorage.clear()
  sessionStorage.clear()
})
