import { useLayoutEffect, useRef, useState, type ButtonHTMLAttributes } from 'react'
import { createPortal } from 'react-dom'

import { usePreferences, type Command } from '../stores/preferences'

const icons = {
  settings: (
    <>
      <path d="M10 2h4l.6 2.7 2 .9 2.4-1.3 2.8 3-1.6 2.3.5 2.1 2.3 1.4-1.1 3.8-2.8.1-1.5 1.6.1 2.6-3.8 1.2-1.5-2.2h-1L10 22.4l-3.8-1.2.1-2.6-1.5-1.6-2.8-.1-1-3.8 2.3-1.4.5-2.1-1.6-2.3 2.8-3 2.4 1.3 2-.9Z" />
      <circle cx="12" cy="12" r="3.5" />
    </>
  ),
  link: <path d="m9 15 6-6m-5-2 2-2a5 5 0 0 1 7 7l-2 2m-3 3-2 2a5 5 0 0 1-7-7l2-2" />,
  check: <path d="m4 12 5 5L20 6" strokeWidth="2.5" />,
  chat: (
    <>
      <path d="M6 3.5h12a3.5 3.5 0 0 1 3.5 3.5v7a3.5 3.5 0 0 1-3.5 3.5h-8l-5 4v-4.1A3.5 3.5 0 0 1 2.5 14V7A3.5 3.5 0 0 1 6 3.5Z" />
      <path d="M7.5 10.5h.01m4.49 0h.01m4.49 0h.01" strokeWidth="2.5" />
    </>
  ),
  people: (
    <>
      <circle cx="9" cy="8" r="3.5" />
      <path d="M2.5 20v-1a5 5 0 0 1 5-5h3a5 5 0 0 1 5 5v1M16 4.7a3.5 3.5 0 0 1 0 6.6m2 3a5 5 0 0 1 3.5 4.7v1" />
    </>
  ),
  broadcast: (
    <>
      <circle cx="12" cy="12" r="2" fill="currentColor" />
      <path d="M7.8 7.8a6 6 0 0 0 0 8.4m8.4 0a6 6 0 0 0 0-8.4M5 5a10 10 0 0 0 0 14m14 0a10 10 0 0 0 0-14" />
    </>
  ),
  removePerson: (
    <>
      <circle cx="9" cy="7.5" r="3.5" />
      <path d="M2 20v-1a5 5 0 0 1 5-5h4a5 5 0 0 1 5 5v1m1-12 5 5m0-5-5 5" />
    </>
  ),
  help: (
    <>
      <circle cx="12" cy="12" r="9.5" />
      <path d="M9 9a3 3 0 1 1 4.5 2.6Q12 12.5 12 14m0 3h.01" />
    </>
  ),
  pin: <path d="m14 3 7 7m-1-1-6 5-1 5-8-8 5-1 5-6M3 21l6-6" />,
  close: <path d="m6 6 12 12M6 18 18 6" />,
  more: <path strokeWidth="3.2" d="M5 12h.01M12 12h.01M19 12h.01" />,
  theater: <rect x="2" y="6" width="20" height="12" rx="2" />,
  expand: <path d="M3 9V4h5m8 0h5v5M3 15v5h5m8 0h5v-5" />,
  shrink: <path d="M8 4v5H3m18 0h-5V4M3 15h5v5m8 0v-5h5" />,
  layers: <path d="m12 3 10 5-10 5L2 8zM2 12l10 5 10-5M2 16l10 5 10-5" />,
  collapse: <path d="M6 4v16m6-14 6 6-6 6" />,
  reset: <path d="M3 4v6h6M3 10a9 9 0 1 1 2 8" />,
  mic: (
    <>
      <rect x="9" y="2" width="6" height="13" rx="3" fill="currentColor" />
      <path d="M5 11v1a7 7 0 0 0 14 0v-1m-7 8v3m-3 0h6" />
    </>
  ),
  micOff: <path d="m3 3 18 18M9 9v3a3 3 0 0 0 5 2m1-4V5a3 3 0 0 0-5.8-1M5 11v1a7 7 0 0 0 11.6 5.3M19 11v1q0 1-.3 2M12 19v3m-3 0h6" />,
  micLocked: (
    <>
      <rect x="6" y="2" width="6" height="12" rx="3" />
      <path d="M2 11a7 7 0 0 0 9 6.7M9 18v4m-3 0h5m5-7v-2a2.5 2.5 0 0 1 5 0v2" />
      <rect x="14" y="15" width="9" height="7" rx="1.5" />
    </>
  ),
  headphones: (
    <path d="M3 16v-4a9 9 0 0 1 18 0v4M3 13h3q2 0 2 2v4q0 2-2 2a3 3 0 0 1-3-3zm18 0h-3q-2 0-2 2v4q0 2 2 2a3 3 0 0 0 3-3z" />
  ),
  deaf: (
    <path d="M3 3l18 18M3 16v-4q0-2.5 1.2-4.5M8 4a9 9 0 0 1 13 8v4m-1 0v-3h-3M3 13h3q2 0 2 2v4q0 2-2 2a3 3 0 0 1-3-3z" />
  ),
  mixer: <path d="M5 3v3m0 4v11m7-18v11m0 4v3m7-18v5m0 4v9M2 8h6m1 8h6m1-6h6" />,
  keyboard: (
    <>
      <rect x="1.5" y="5" width="21" height="14" rx="2" />
      <path d="M5 9h.1M8.5 9h.1M12 9h.1M15.5 9h.1M19 9h.1M5 12h.1M8.5 12h.1M12 12h.1M15.5 12h.1M19 12h.1M8 15.5h8" />
    </>
  ),
  signal: <path strokeWidth="3" d="M4.5 18v1m5-6v6m5-11v11m5-16v16" />,
  audio: <path d="M3 10v4m4.5-8v12M12 3v18m4.5-14v10M21 10v4" />,
  speech: (
    <path d="M5 3h14a3 3 0 0 1 3 3v9a3 3 0 0 1-3 3h-8l-5 4v-4H5a3 3 0 0 1-3-3V6a3 3 0 0 1 3-3ZM8 9v3m4-5v7m4-5v3" />
  ),
  pause: <path strokeWidth="3.5" d="M8 5v14m8-14v14" />,
  read: <path d="M3 9h4l5-4v14l-5-4H3zM16 8a6 6 0 0 1 0 8" />,
  volume: <path d="M3 9h4l5-4v14l-5-4H3zM16 8a6 6 0 0 1 0 8m3-11a10 10 0 0 1 0 14" />,
  muted: <path d="M3 9h4l5-4v14l-5-4H3zM16 9l6 6m0-6-6 6" />,
  pip: (
    <>
      <rect x="2" y="4" width="20" height="16" rx="2" />
      <rect x="12" y="11" width="7" height="6" rx="1" fill="currentColor" />
    </>
  ),
  mention: <path d="M16 12a4 4 0 1 1-8 0 4 4 0 1 1 8 0Zm0-4v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-5 8.66" />,
  emoji: (
    <>
      <circle cx="12" cy="12" r="9.5" />
      <path d="M8.5 10v-.5m7 .5v-.5M8 14q4 5 8 0" />
    </>
  ),
  phrases: <path d="M10 6H3v7h4q0 3-3 5c4 0 6-3 6-6Zm11 0h-7v7h4q0 3-3 5c4 0 6-3 6-6Z" />,
  search: (
    <>
      <circle cx="10.5" cy="10.5" r="7" />
      <path d="m16 16 5 5" />
    </>
  ),
}

interface Props extends ButtonHTMLAttributes<HTMLButtonElement> {
  icon: keyof typeof icons
  label: string
  hint?: string
  badge?: string
  shortcut?: Command
}

export function IconButton({
  icon,
  label,
  hint = label,
  badge,
  shortcut,
  onClick,
  onFocus,
  onBlur,
  onMouseEnter,
  onMouseLeave,
  onPointerEnter,
  onPointerLeave,
  className = '',
  ...props
}: Props) {
  const key = usePreferences((s) => shortcut && s.keys[shortcut])
  const keyName = key?.replace(/^Key/, '')
  const button = useRef<HTMLButtonElement>(null)
  const tip = useRef<HTMLSpanElement>(null)
  const [hintRoot, setHintRoot] = useState<Element | null>(null)
  const show = (visible: boolean) => {
    // Native dialogs are painted above the rest of the fullscreen room.
    setHintRoot(visible ? button.current?.closest('dialog') ?? document.fullscreenElement ?? document.body : null)
  }

  // Toolbars can scroll and clip their children. Stay inside the fullscreen root.
  useLayoutEffect(() => {
    const el = button.current
    const hint = tip.current
    if (!el || !hint) return
    const hide = () => show(false)
    const position = () => {
      const box = el.getBoundingClientRect()
      const left = box.left + (box.width - hint.offsetWidth) / 2
      hint.style.left = Math.max(8, Math.min(left, window.innerWidth - hint.offsetWidth - 8)) + 'px'
      const above = box.top - hint.offsetHeight - 8
      hint.style.top = (above >= 8 ? above : box.bottom + 8) + 'px'
    }
    position()
    // Tab can scroll a focused control into view. Chat scrolling is unrelated.
    const scroll = (e: Event) => {
      if (e.target instanceof Node && e.target.contains(el)) {
        if (document.activeElement === el) position()
        else hide()
      }
    }
    const otherControl = (e: Event) => {
      if (e.target instanceof Element && !el.contains(e.target) && e.target.closest('.icon-button')) hide()
    }
    const escape = (e: KeyboardEvent) => {
      if (e.key === 'Escape') hide()
    }
    const listeners = new AbortController()
    const { signal } = listeners
    window.addEventListener('keydown', escape, { signal })
    window.addEventListener('scroll', scroll, { capture: true, signal })
    window.addEventListener('mouseover', otherControl, { signal })
    window.addEventListener('focusin', otherControl, { signal })
    window.addEventListener('resize', hide, { signal })
    window.addEventListener('blur', hide, { signal })
    document.addEventListener('fullscreenchange', hide, { signal })
    return () => listeners.abort()
  }, [hintRoot, hint, keyName])

  return (
    <>
      <button
        {...props}
        type="button"
        ref={button}
        aria-label={label}
        aria-keyshortcuts={keyName || undefined}
        className={'icon-button ' + (badge ? 'has-badge ' : '') + className}
        onPointerEnter={(event) => {
          if (props.disabled) show(true)
          onPointerEnter?.(event)
        }}
        onPointerLeave={(event) => {
          if (props.disabled) show(false)
          onPointerLeave?.(event)
        }}
        onMouseEnter={(event) => {
          show(true)
          onMouseEnter?.(event)
        }}
        onMouseLeave={(event) => {
          show(false)
          onMouseLeave?.(event)
        }}
        onFocus={(event) => {
          show(true)
          onFocus?.(event)
        }}
        onBlur={(event) => {
          show(false)
          onBlur?.(event)
        }}
        onClick={(event) => {
          show(false)
          onClick?.(event)
        }}
      >
        <svg
          aria-hidden="true"
          width="20"
          height="20"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          {icons[icon]}
        </svg>
        {badge && (
          <span aria-hidden="true" className="rounded-full bg-mocha-mauve px-1 text-xs font-bold text-mocha-crust">
            {badge}
          </span>
        )}
      </button>
      {hintRoot &&
        createPortal(
          <span ref={tip} role="tooltip" className="icon-hint">
            {hint}
            {keyName && <kbd className="ml-2 text-mocha-mauve">{keyName}</kbd>}
          </span>,
          hintRoot,
        )}
    </>
  )
}
