import { RoomEvent, type RemoteParticipant, type Room } from 'livekit-client'
import { useEffect, useRef, useState } from 'react'

import { useText } from '../stores/preferences'
import { STREAM_IDENTITY_PREFIX } from '../types'

const topic = 'corvoicer.cinema.reaction.v1'
const symbols = ['❤️', '😂', '😮', '👏']
interface Group {
  symbol: string
  count: number
  until: number
}

// Throttle both ends. Only the authenticated sender supplied by LiveKit counts.
interface Props {
  room: Room | null
  hidden: boolean
  setHidden: (next: boolean) => void
}
export function FilmReactions({ room, hidden, setHidden }: Props) {
  const t = useText()
  const [groups, setGroups] = useState<Group[]>([])
  const [blocked, setBlocked] = useState(false)
  const [failed, setFailed] = useState(false)
  const last = useRef(new Map<string, number>())
  const timer = useRef<number>()
  function show(id: string, index: number) {
    const now = performance.now()
    if (!symbols[index] || now - (last.current.get(id) ?? -Infinity) < 2000) return false
    last.current.set(id, now)
    setGroups((old) => {
      const live = old.filter((g) => g.until > now)
      const symbol = symbols[index]
      if (live.some((g) => g.symbol === symbol))
        return live.map((g) => (g.symbol === symbol ? { ...g, count: g.count + 1 } : g))
      return [...live, { symbol, count: 1, until: now + 3000 }]
    })
    return true
  }
  useEffect(() => {
    if (!groups.length) return
    const expiry = window.setTimeout(
      () => setGroups((old) => old.filter((g) => g.until > performance.now())),
      Math.max(1, groups[0].until - performance.now())
    )
    return () => clearTimeout(expiry)
  }, [groups])
  useEffect(() => {
    if (!room) return
    const receive = (bytes: Uint8Array, p?: RemoteParticipant, _kind?: unknown, channel?: string) => {
      if (
        hidden ||
        channel !== topic ||
        bytes.length !== 1 ||
        !p ||
        p.identity.startsWith(STREAM_IDENTITY_PREFIX) ||
        room.remoteParticipants.get(p.identity) !== p
      )
        return
      show(p.identity, bytes[0])
    }
    const remove = (p: RemoteParticipant) => {
      last.current.delete(p.identity)
    }
    room.on(RoomEvent.DataReceived, receive)
    room.on(RoomEvent.ParticipantDisconnected, remove)
    return () => {
      room.off(RoomEvent.DataReceived, receive)
      room.off(RoomEvent.ParticipantDisconnected, remove)
    }
  }, [room, hidden])
  useEffect(() => () => clearTimeout(timer.current), [])
  async function react(index: number) {
    if (!room || !show(room.localParticipant.identity, index)) return
    setFailed(false)
    setBlocked(true)
    timer.current = window.setTimeout(() => setBlocked(false), 2000)
    try {
      await room.localParticipant.publishData(Uint8Array.of(index), { topic, reliable: false })
    } catch {
      setFailed(true)
    }
  }
  const labels = [
    t('Love', 'Нравится'),
    t('Funny', 'Смешно'),
    t('Surprised', 'Удивление'),
    t('Applause', 'Аплодисменты'),
  ]
  return (
    <>
      {!hidden &&
        symbols.map((symbol, i) => (
          <button
            key={symbol}
            className="btn px-2"
            aria-label={labels[i]}
            disabled={blocked || !room}
            onClick={() => void react(i)}
          >
            {symbol}
          </button>
        ))}
      <button
        className="btn"
        onClick={() => {
          setGroups([])
          setHidden(!hidden)
        }}
      >
        {hidden ? t('Show reactions', 'Показать реакции') : t('Hide reactions', 'Скрыть реакции')}
      </button>
      {failed && <span role="alert">{t('Reaction failed', 'Реакция не отправлена')}</span>}
      {groups.length > 0 && (
        <div
          aria-hidden
          className="cinema-reactions pointer-events-none flex gap-2 absolute right-3 z-10 rounded-xl bg-mocha-crust/95 px-2 py-1"
        >
          {groups.map((g) => (
            <span key={g.symbol}>
              {g.symbol} × {g.count}
            </span>
          ))}
        </div>
      )}
    </>
  )
}
