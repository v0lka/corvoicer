import { create } from 'zustand'
import type { ChatMessage } from '../types'

interface ChatStore {
  messages: ChatMessage[]
  historyLoaded: boolean
  hasMoreHistory: boolean
  addMessage: (msg: ChatMessage) => void
  loadMessages: (msgs: ChatMessage[], hasMore?: boolean) => void
  prependMessages: (msgs: ChatMessage[], hasMore?: boolean) => void
  markPersisted: (clientMessageId: string) => void
  reset: () => void
}

// isSameMessage matches on both identifiers so the same message arriving from
// two sources (history page, real-time echo, optimistic insert) is stored once.
function isSameMessage(a: ChatMessage, b: ChatMessage): boolean {
  return a.message_id === b.message_id || a.client_message_id === b.client_message_id
}

// dedupe keeps the first occurrence of every message and drops candidates that
// duplicate an already-known message or an earlier candidate of the same batch.
function dedupe(candidates: ChatMessage[], existing: ChatMessage[]): ChatMessage[] {
  const kept: ChatMessage[] = []
  for (const candidate of candidates) {
    if (existing.some((m) => isSameMessage(m, candidate))) continue
    if (kept.some((m) => isSameMessage(m, candidate))) continue
    kept.push(candidate)
  }
  return kept
}

export const useChatStore = create<ChatStore>((set) => ({
  messages: [],
  historyLoaded: false,
  hasMoreHistory: false,
  addMessage: (msg) =>
    set((state) => {
      if (state.messages.some((m) => isSameMessage(m, msg))) {
        return state
      }
      return { messages: [...state.messages, msg] }
    }),
  loadMessages: (msgs, hasMore = false) =>
    set({
      messages: msgs.slice().reverse(), // API returns DESC, we need ASC
      historyLoaded: true,
      hasMoreHistory: hasMore,
    }),
  prependMessages: (msgs, hasMore = false) =>
    set((state) => {
      // A history page arrives newest-first (DESC); reverse it to ASC and put
      // it in front of the messages already rendered.
      const older = dedupe(msgs.slice().reverse(), state.messages)
      return {
        messages: [...older, ...state.messages],
        hasMoreHistory: hasMore,
      }
    }),
  markPersisted: (clientMessageId) =>
    set((state) => ({
      messages: state.messages.map((m) =>
        m.client_message_id === clientMessageId ? { ...m, not_persisted: false } : m
      ),
    })),
  reset: () => set({ messages: [], historyLoaded: false, hasMoreHistory: false }),
}))
