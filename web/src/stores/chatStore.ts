import { create } from 'zustand'
import { visibleText } from '../utils/chatText'

import type { ChatHistoryResponse, ChatMessage } from '../types'

type Progress = 'pending' | 'done' | 'failed'
export interface ChatEntry extends ChatMessage {
  delivery?: Progress
  storage?: Progress
  requested?: boolean
  incoming?: boolean
}

export const messageKey = (m: ChatMessage) => JSON.stringify([m.author_id, m.client_message_id])

interface ChatStore {
  cursor: number | null
  version: number
  pin: ChatMessage | null
  changes: Map<string, ChatMessage>
  reply: ChatMessage | null
  typing: string[]
  apply: (page: ChatHistoryResponse, source: 'initial' | 'sync' | 'command') => void
  unread: number
  markRead: () => void
  recent: Array<{ msg: ChatEntry; at: number }>
  messages: ChatEntry[]
  historyLoaded: boolean
  hasMoreHistory: boolean
  addMessage: (msg: ChatEntry) => void
  receive: (msg: ChatEntry) => boolean
  loadMessages: (msgs: ChatMessage[], hasMore?: boolean) => void
  prependMessages: (msgs: ChatMessage[], hasMore?: boolean) => void
  patch: (msg: ChatMessage, changes: Partial<ChatEntry>) => void
  reset: () => void
}

function same(a: ChatEntry, b: ChatEntry) {
  return (
    a.author_id === b.author_id &&
    (a.client_message_id === b.client_message_id ||
      (!a.not_persisted && !b.not_persisted && a.message_id === b.message_id))
  )
}

// A late page must not erase a newer live row. Only server data can replace a
// temporary ID. Preserve delivery and speech state regardless of arrival order.
function ordered(rows: ChatEntry[]) {
  // Pending LiveKit messages have no server position yet.
  return rows.sort((a, b) => (a.sequence ?? Infinity) - (b.sequence ?? Infinity))
}

function merge(existing: ChatEntry[], page: ChatMessage[], latest = false) {
  const rows: ChatEntry[] = []
  const matched = new Set<ChatEntry>()
  for (const m of page.slice().reverse()) {
    if (rows.some((row) => same(row, m))) continue
    const row = existing.find((row) => same(row, m))
    if (row) matched.add(row)
    if (row && (row.revision ?? 0) > (m.revision ?? 0)) rows.push(row)
    else rows.push(row ? { ...row, ...m, not_persisted: false, storage: 'done' } : m)
  }
  // An older page may overlap the current first row. A refresh also retains
  // earlier pages, and live messages outside the response stay at the tail.
  const remaining = existing.filter((row) => !matched.has(row))
  if (!latest) return ordered([...rows, ...remaining])
  const first = existing.findIndex((row) => matched.has(row))
  const boundary = first < 0 ? existing.length : first
  const older = existing.slice(0, boundary).filter((row) => !row.not_persisted)
  const kept = new Set(older)
  return ordered([...older, ...rows, ...remaining.filter((row) => !kept.has(row))])
}

export function currentMessage(row: ChatEntry, changes: Map<string, ChatMessage>): ChatEntry {
  const next = changes.get(row.message_id)
  const item = next && !row.not_persisted && (row.revision ?? 0) < (next.revision ?? 0) ? { ...row, ...next } : row
  const source = item.reply_to && changes.get(item.reply_to)
  return source ? { ...item, quote: visibleText(source.text) } : item
}

const initial = {
  cursor: null,
  version: 0,
  pin: null,
  reply: null,
  typing: [],
  changes: new Map<string, ChatMessage>(),
  unread: 0,
  recent: [],
  messages: [],
  historyLoaded: false,
  hasMoreHistory: false,
}

export const useChatStore = create<ChatStore>((set, get) => ({
  ...initial,
  apply: (page, source) =>
    set((s) => {
      if (page.revision === undefined) return s
      const version = page.revision
      const cursor = source === 'sync' || (source === 'initial' && s.cursor === null) ? version : s.cursor
      const pin = version >= s.version ? (page.pin ?? null) : s.pin
      const meta = { cursor, pin, version: Math.max(version, s.version) }
      if (source === 'initial' || !page.messages.length) return meta
      const changes = new Map(s.changes)
      const messages = s.messages.slice()
      for (const m of page.messages) {
        if ((changes.get(m.message_id)?.revision ?? -1) >= (m.revision ?? 0)) continue
        changes.set(m.message_id, m)
        const index = messages.findIndex((row) => same(row, m))
        const row = messages[index]
        if (row) {
          if ((row.revision ?? 0) <= (m.revision ?? 0))
            messages[index] = { ...row, ...m, not_persisted: false, storage: 'done' }
        } else if (!messages.length || !s.hasMoreHistory || (m.sequence !== undefined && messages[0].sequence !== undefined
          ? m.sequence >= messages[0].sequence
          : m.created_at >= messages[0].created_at)) {
          const pos = messages.findIndex((row) => row.created_at > m.created_at)
          messages.splice(pos < 0 ? messages.length : pos, 0, m)
        }
      }
      const recent = s.recent.flatMap(({ msg, at }) => {
        const row = messages.find((m) => same(m, msg)) ?? msg
        return row.deleted ? [] : [{ msg: row, at }]
      })
      return {
        ...meta,
        changes,
        recent,
        messages: ordered(messages.map((m) => currentMessage(m, changes))),
        reply: s.reply && currentMessage(s.reply, changes),
      }
    }),
  markRead: () => set((s) => (s.unread ? { unread: 0 } : s)),
  addMessage: (msg) =>
    set((s) => (s.messages.some((row) => same(row, msg)) ? s : { messages: [...s.messages, msg] })),
  receive: (msg) => {
    const old = get().messages.find((row) => same(row, msg))
    if (old?.deleted || old?.edited || old?.incoming || old?.delivery || (old && old.text !== msg.text)) return false
    const live = { incoming: true, requested: msg.requested }
    const entry = { ...msg, ...live, not_persisted: true }
    set((s) => ({
      messages: old ? s.messages.map((m) => (m === old ? { ...m, ...live } : m)) : [...s.messages, entry],
      unread: s.unread + 1,
      recent: [...s.recent.slice(-2), { msg: entry, at: Date.now() }],
    }))
    return true
  },
  loadMessages: (page, hasMore = false) =>
    set((s) => ({
      messages: merge(
        s.messages,
        page.map((m) => currentMessage(m, s.changes)),
        s.historyLoaded
      ),
      historyLoaded: true,
      hasMoreHistory: s.historyLoaded ? s.hasMoreHistory : hasMore,
    })),
  prependMessages: (page, hasMore = false) =>
    set((s) => ({
      messages: merge(
        s.messages,
        page.map((m) => currentMessage(m, s.changes))
      ),
      hasMoreHistory: hasMore,
    })),
  patch: (msg, changes) =>
    set((s) => ({
      messages: s.messages.map((row) => (same(row, msg) ? { ...row, ...changes } : row)),
    })),
  reset: () => set(initial),
}))
