import type {
  ApiErrorBody,
  ChatHistoryResponse,
  CloseRoomResult,
  JoinResult,
  KickResult,
  LeaveResult,
  MuteResult,
  RejoinResult,
  RoomInfo,
  SendMessageResult,
  StartStreamResult,
  StopStreamResult,
  ValidateAdminTokenResult
} from '../types'

interface RequestOptions {
  method?: 'GET' | 'POST'
  body?: unknown
}

// ChatHistoryParams are the optional history page parameters accepted by the
// server as ?limit and ?before (no server contract change: both already exist).
export interface ChatHistoryParams {
  limit?: number
  before?: string
}

function buildInit(options: RequestOptions): RequestInit {
  const init: RequestInit = { method: options.method ?? 'GET' }
  if (options.body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' }
    init.body = JSON.stringify(options.body)
  }
  return init
}

// ApiError carries the HTTP status and the stable error envelope code so
// callers can branch on terminal responses (e.g. rejoin 404/409/410) instead
// of parsing the message text.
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
  validateAdminToken(adminToken: string): Promise<ValidateAdminTokenResult> {
    return request<ValidateAdminTokenResult>('Validate admin token', '/api/v1/auth/validate-admin-token', {
      method: 'POST',
      body: { admin_token: adminToken }
    })
  },

  createRoom(displayName: string, adminToken: string): Promise<RoomInfo> {
    return request<RoomInfo>('Create room', '/api/v1/rooms', {
      method: 'POST',
      body: { owner_display_name: displayName, admin_token: adminToken }
    })
  },

  joinRoom(inviteToken: string, displayName: string): Promise<JoinResult> {
    return request<JoinResult>('Join room', '/api/v1/rooms/join', {
      method: 'POST',
      body: { invite_token: inviteToken, display_name: displayName }
    })
  },

  rejoinRoom(participantSessionId: string): Promise<RejoinResult> {
    return request<RejoinResult>('Rejoin room', '/api/v1/rooms/rejoin', {
      method: 'POST',
      body: { participant_session_id: participantSessionId }
    })
  },

  leaveRoom(roomId: string, participantSessionId: string): Promise<LeaveResult> {
    return request<LeaveResult>('Leave room', `/api/v1/rooms/${roomId}/leave`, {
      method: 'POST',
      body: { participant_session_id: participantSessionId }
    })
  },

  closeRoom(roomId: string, participantSessionId: string): Promise<CloseRoomResult> {
    return request<CloseRoomResult>('Close room', `/api/v1/rooms/${roomId}/close`, {
      method: 'POST',
      body: { participant_session_id: participantSessionId }
    })
  },

  startStream(roomId: string, participantSessionId: string): Promise<StartStreamResult> {
    return request<StartStreamResult>('Start stream', `/api/v1/rooms/${roomId}/stream/start`, {
      method: 'POST',
      body: { participant_session_id: participantSessionId }
    })
  },

  stopStream(roomId: string, participantSessionId: string, streamSessionId: string): Promise<StopStreamResult> {
    return request<StopStreamResult>('Stop stream', `/api/v1/rooms/${roomId}/stream/stop`, {
      method: 'POST',
      body: {
        participant_session_id: participantSessionId,
        stream_session_id: streamSessionId
      }
    })
  },

  sendChatMessage(
    roomId: string,
    participantSessionId: string,
    clientMessageId: string,
    text: string
  ): Promise<SendMessageResult> {
    return request<SendMessageResult>('Send message', `/api/v1/rooms/${roomId}/messages`, {
      method: 'POST',
      body: {
        participant_session_id: participantSessionId,
        client_message_id: clientMessageId,
        text
      }
    })
  },

  getChatHistory(roomId: string, params?: ChatHistoryParams): Promise<ChatHistoryResponse> {
    const query = new URLSearchParams()
    if (params?.limit !== undefined) query.set('limit', String(params.limit))
    if (params?.before) query.set('before', params.before)
    const search = query.toString()
    return request<ChatHistoryResponse>(
      'Get chat history',
      `/api/v1/rooms/${roomId}/messages${search ? `?${search}` : ''}`
    )
  },

  muteParticipant(
    roomId: string,
    targetSessionId: string,
    muted: boolean,
    requesterSessionId: string
  ): Promise<MuteResult> {
    return request<MuteResult>('Mute participant', `/api/v1/rooms/${roomId}/participants/${targetSessionId}/mute`, {
      method: 'POST',
      body: { participant_session_id: requesterSessionId, muted }
    })
  },

  kickParticipant(
    roomId: string,
    targetSessionId: string,
    requesterSessionId: string
  ): Promise<KickResult> {
    return request<KickResult>('Kick participant', `/api/v1/rooms/${roomId}/participants/${targetSessionId}/kick`, {
      method: 'POST',
      body: { participant_session_id: requesterSessionId }
    })
  }
}
