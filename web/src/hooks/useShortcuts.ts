import { useCallback, useEffect, useRef, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'

import { useListening } from '../stores/listening'
import { usePreferences, savePreferences, type Command } from '../stores/preferences'
import { useStreamStore } from '../stores/streamStore'
import { useRoomStore } from '../stores/roomStore'

export function useShortcuts(
  active: boolean,
  blocked: boolean,
  toggle: () => void,
  setMic: (enabled: boolean) => void
) {
  const keys = usePreferences(useShallow((s) => s.keys))
  const [help, setHelp] = useState(false)
  const [hold, setHold] = useState(false)
  const [theater, setTheater] = useState(false)
  const [pressed, setPressed] = useState(false)
  const held = useRef(false)
  const heldKey = useRef('')
  const latest = useRef({ toggle, setMic })
  latest.current = { toggle, setMic }
  const release = useCallback(() => {
    if (!held.current) return
    held.current = false
    heldKey.current = ''
    setPressed(false)
    latest.current.setMic(false)
  }, [])
  const press = useCallback(() => {
    if (held.current || !hold || blocked || !active) return
    held.current = true
    setPressed(true)
    latest.current.setMic(true)
  }, [hold, active, blocked])

  const changeMode = useCallback(
    (value: boolean) => {
      release()
      latest.current.setMic(false)
      setHold(value)
    },
    [release]
  )

  const id = useRoomStore((s) => s.participantId)
  useEffect(() => {
    setHold(false)
  }, [id])
  const source = useStreamStore((s) => s.sourceSince)
  const frame = useStreamStore((s) => s.hasFrame)
  const lastVideo = useRef<number | null>(null)
  useEffect(() => {
    if (!source) lastVideo.current = null
    if (source && frame && lastVideo.current !== source) {
      lastVideo.current = source
      if (useListening.getState().mode === 'stream' && usePreferences.getState().autoTheater) setTheater(true)
    }
  }, [source, frame])
  const playing = useListening((s) => s.playing)
  useEffect(() => {
    if (!id || playing) setTheater(false)
    if (!active) setHelp(false)
  }, [active, playing, id])
  useEffect(() => {
    if (!active || blocked) release()
    if (!active) return
    function keydown(e: KeyboardEvent) {
      if (
        e.defaultPrevented ||
        e.repeat ||
        e.isComposing ||
        e.ctrlKey ||
        e.metaKey ||
        e.altKey ||
        document.querySelector('dialog[open]')
      )
        return
      if (e.key === 'Escape' && document.fullscreenElement) {
        e.preventDefault()
        void document.exitFullscreen().catch(() => {})
        return
      }
      const target = e.target
      if (
        target instanceof Element &&
        target.closest(
          'input,textarea,select,[contenteditable],[role=menu],[role=listbox],[role=textbox],[role=combobox]'
        )
      )
        return
      if (e.code.startsWith('Arrow') && target instanceof Element && target.closest('button,a,summary')) return
      if (e.shiftKey && e.key !== '?') return
      const code = e.key === '?' ? '?' : e.code
      const command = (Object.keys(keys) as Command[]).find((c) => keys[c] && keys[c] === code)
      if (!command) return
      const mix = useListening.getState()
      const player = document.querySelector<HTMLElement>('[data-player]')
      switch (command) {
        case 'ptt':
          if (!hold || blocked || held.current) return
          heldKey.current = e.code
          press()
          break
        case 'mic':
          if (hold || blocked) return
          latest.current.toggle()
          break
        case 'deaf':
          release()
          useListening.setState({ deaf: !mix.deaf })
          break
        case 'help':
          release()
          setHelp(true)
          break
        case 'chat':
          document.querySelector<HTMLElement>('[data-open-chat]')?.click()
          break
        case 'fullscreen':
          if (!player) return
          player.querySelector<HTMLButtonElement>('[data-fullscreen]')?.click()
          break
        case 'theater':
          if (!player || playing || document.fullscreenElement) return
          setTheater((v) => !v)
          break
        case 'mute':
        case 'up':
        case 'down': {
          if (!player || !document.activeElement?.closest('[data-playback]')) return
          const profile = usePreferences.getState()[mix.mode]
          if (command === 'mute') useListening.setState({ streamMuted: !mix.streamMuted })
          else savePreferences({ [mix.mode]: { ...profile, stream: profile.stream + (command === 'up' ? 5 : -5) } })
          break
        }
      }
      e.preventDefault()
    }
    function keyup(e: KeyboardEvent) {
      if (heldKey.current && e.code === heldKey.current) release()
    }
    function visibility() {
      if (document.hidden) release()
    }
    const off = useRoomStore.subscribe((s) => {
      if (!s.liveConnected || s.reconnecting) release()
    })
    window.addEventListener('keydown', keydown)
    window.addEventListener('keyup', keyup, true)
    window.addEventListener('blur', release)
    document.addEventListener('visibilitychange', visibility)
    return () => {
      off()
      release()
      window.removeEventListener('keydown', keydown)
      window.removeEventListener('keyup', keyup, true)
      window.removeEventListener('blur', release)
      document.removeEventListener('visibilitychange', visibility)
    }
  }, [active, blocked, hold, keys, press, release, playing])
  return { press, release, pressed, hold, changeMode, help, setHelp, theater, setTheater }
}
