import type {
  ApiErrorBody,
  ChatHistoryResponse,
  ChatCommand,
  DelegationCommand,
  DelegationView,
  CinemaCommand,
  CinemaView,
  CloseRoomResult,
  JoinResult,
  KickResult,
  LeaveResult,
  MuteResult,
  RejoinResult,
  RoomInfo,
  RoomMode,
  RoomPreview,
  SendMessageResult,
  StartStreamRequest,
  StartStreamResult,
  StopStreamResult,
  ValidateAdminTokenResult,
} from '../types'

interface RequestOptions {
  method?: 'GET' | 'POST'
  body?: unknown
  signal?: AbortSignal
}

export interface ChatHistoryParams {
  limit?: number
  before?: string
}

function buildInit(options: RequestOptions): RequestInit {
  const init: RequestInit = { method: options.method ?? 'GET' }
  if (options.signal) init.signal = options.signal
  if (options.body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' }
    init.body = JSON.stringify(options.body)
  }
  return init
}

// ApiError carries the HTTP status and the stable error envelope code so
// callers can distinguish terminal responses from a full room (409)
// without parsing the message text.
export class ApiError extends Error {
  readonly status: number
  readonly code?: string

  constructor(message: string, status: number, code?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

// errorDetails extracts the stable error envelope message and code, falling
// back to the HTTP status text when the body is not the documented JSON envelope.
async function errorDetails(response: Response): Promise<{ message: string; code?: string }> {
  try {
    const body = (await response.json()) as ApiErrorBody
    const message = body?.error?.message
    if (message) return { message, code: body.error?.code }
  } catch {
    // Body is not JSON — fall back to the status text below.
  }
  return { message: response.statusText }
}

async function request<T>(label: string, url: string, options: RequestOptions = {}): Promise<T> {
  const response = await fetch(url, buildInit(options))
  if (!response.ok) {
    const { message, code } = await errorDetails(response)
    throw new ApiError(`${label} failed: ${message}`, response.status, code)
  }
  return (await response.json()) as T
}

export const api = {
  delegation(roomId: string, command: DelegationCommand, signal?: AbortSignal): Promise<DelegationView> {
    return request<DelegationView>(
      'Broadcast permissions',
      `/api/v1/rooms/${encodeURIComponent(roomId)}/stream/delegation`,
      { method: 'POST', body: command, signal }
    )
  },
  cinema(roomId: string, command: CinemaCommand, signal?: AbortSignal): Promise<CinemaView> {
    return request<CinemaView>('Cinema', `/api/v1/rooms/${encodeURIComponent(roomId)}/cinema`, {
      method: 'POST',
      body: command,
      signal,
    })
  },

  validateAdminToken(adminToken: string): Promise<ValidateAdminTokenResult> {
    return request<ValidateAdminTokenResult>('Validate admin token', '/api/v1/auth/validate-admin-token', {
      method: 'POST',
      body: { admin_token: adminToken },
    })
  },

  createRoom(
    displayName: string,
    adminToken: string,
    details?: { name: string; mode: RoomMode }
  ): Promise<RoomInfo> {
    return request<RoomInfo>('Create room', '/api/v1/rooms', {
      method: 'POST',
      body: { owner_display_name: displayName, admin_token: adminToken, ...details },
    })
  },

  previewRoom(inviteToken: string): Promise<RoomPreview> {
    return request<RoomPreview>('Preview', '/api/v1/rooms/preview', {
      method: 'POST',
      body: { invite_token: inviteToken },
    })
  },

  joinRoom(inviteToken: string, displayName: string): Promise<JoinResult> {
    return request<JoinResult>('Join room', '/api/v1/rooms/join', {
      method: 'POST',
      body: { invite_token: inviteToken, display_name: displayName },
    })
  },

  rejoinRoom(participantSessionId: string): Promise<RejoinResult> {
    return request<RejoinResult>('Rejoin room', '/api/v1/rooms/rejoin', {
      signal: AbortSignal.timeout(15000),
      method: 'POST',
      body: { participant_session_id: participantSessionId },
    })
  },

  leaveRoom(roomId: string, participantSessionId: string): Promise<LeaveResult> {
    return request<LeaveResult>('Leave room', `/api/v1/rooms/${encodeURIComponent(roomId)}/leave`, {
      signal: AbortSignal.timeout(15000),
      method: 'POST',
      body: { participant_session_id: participantSessionId },
    })
  },

  closeRoom(roomId: string, participantSessionId: string): Promise<CloseRoomResult> {
    return request<CloseRoomResult>('Close room', `/api/v1/rooms/${roomId}/close`, {
      method: 'POST',
      body: { participant_session_id: participantSessionId },
    })
  },

  async streamSlot(roomId: string): Promise<boolean> {
    const info = await request<{ active_stream: boolean }>(
      'Check broadcast',
      `/api/v1/rooms/${encodeURIComponent(roomId)}`
    )
    if (typeof info.active_stream !== 'boolean') throw new Error('Invalid slot response')
    return info.active_stream
  },

  startStream(roomId: string, participantSessionId: string, version?: number): Promise<StartStreamResult> {
    return request<StartStreamResult>('Start stream', `/api/v1/rooms/${roomId}/stream/start`, {
      method: 'POST',
      body: { participant_session_id: participantSessionId, version } satisfies StartStreamRequest,
    })
  },

  stopStream(roomId: string, participantSessionId: string, streamSessionId: string): Promise<StopStreamResult> {
    return request<StopStreamResult>('Stop stream', `/api/v1/rooms/${roomId}/stream/stop`, {
      signal: AbortSignal.timeout(15000),
      method: 'POST',
      body: {
        participant_session_id: participantSessionId,
        stream_session_id: streamSessionId,
      },
    })
  },

  sendChatMessage(
    roomId: string,
    participantSessionId: string,
    clientMessageId: string,
    text: string,
    references?: { reply_to?: string; mention_id?: string }
  ): Promise<SendMessageResult> {
    return request<SendMessageResult>('Send message', `/api/v1/rooms/${roomId}/messages`, {
      method: 'POST',
      body: {
        participant_session_id: participantSessionId,
        client_message_id: clientMessageId,
        text,
        ...references,
      },
    })
  },

  // History cursors are message IDs. The server resolves their immutable sequence.
  chat(roomId: string, body: ChatCommand) {
    return request<ChatHistoryResponse>('Chat', `/api/v1/rooms/${roomId}/chat`, { method: 'POST', body })
  },

  getChatHistory(roomId: string, params: ChatHistoryParams, session: string) {
    return api.chat(roomId, { participant_session_id: session, action: 'history', ...params })
  },

  muteParticipant(
    roomId: string,
    targetPublicId: string,
    muted: boolean,
    requesterSessionId: string
  ): Promise<MuteResult> {
    return request<MuteResult>('Mute participant', `/api/v1/rooms/${roomId}/participants/${targetPublicId}/mute`, {
      method: 'POST',
      body: { participant_session_id: requesterSessionId, muted },
    })
  },

  kickParticipant(roomId: string, targetPublicId: string, requesterSessionId: string): Promise<KickResult> {
    return request<KickResult>('Kick participant', `/api/v1/rooms/${roomId}/participants/${targetPublicId}/kick`, {
      method: 'POST',
      body: { participant_session_id: requesterSessionId },
    })
  },
}
