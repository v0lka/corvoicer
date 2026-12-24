import type {
  ApiErrorBody,
  ChatHistoryResponse,
  JoinResult,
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

function buildInit(options: RequestOptions): RequestInit {
  const init: RequestInit = { method: options.method ?? 'GET' }
  if (options.body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' }
    init.body = JSON.stringify(options.body)
  }
  return init
}

// errorMessage extracts the stable error envelope message, falling back to the
// HTTP status text when the body is not the documented JSON envelope.
async function errorMessage(response: Response): Promise<string> {
  try {
    const body = (await response.json()) as ApiErrorBody
    const message = body?.error?.message
    if (message) return message
  } catch {
    // Body is not JSON — fall back to the status text below.
  }
  return response.statusText
}

async function request<T>(label: string, url: string, options: RequestOptions = {}): Promise<T> {
  const response = await fetch(url, buildInit(options))
  if (!response.ok) {
    throw new Error(`${label} failed: ${await errorMessage(response)}`)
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

  getChatHistory(roomId: string): Promise<ChatHistoryResponse> {
    return request<ChatHistoryResponse>('Get chat history', `/api/v1/rooms/${roomId}/messages`)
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
  }
}
