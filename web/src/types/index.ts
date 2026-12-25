export type RoomState = 'NOT_CONNECTED' | 'CONNECTING' | 'CONNECTED' | 'DISCONNECTED'
export type StreamState = 'IDLE' | 'PROVISIONING' | 'AWAITING_STREAM' | 'LIVE' | 'STOPPING' | 'FAILED'

// STREAM_IDENTITY_PREFIX prefixes the LiveKit participant identity of the
// stream ingress participant; the full identity is the prefix + room ID. It
// mirrors livekit.StreamIdentityPrefix on the server.
export const STREAM_IDENTITY_PREFIX = 'stream:'

export interface WhipInfo {
  whip_url: string
  whip_bearer_token: string
}

export interface RoomInfo {
  room_id: string
  invite_token: string
  invite_url: string
  owner_session_id: string
  livekit_token: string
  livekit_url: string
}

export interface JoinResult {
  room_id: string
  participant_session_id: string
  livekit_token: string
  livekit_url: string
  role: string
  muted_by_owner: boolean
  active_stream?: {
    stream_session_id: string
    state: string
  }
}

export interface RejoinResult {
  room_id: string
  participant_session_id: string
  livekit_token: string
  livekit_url: string
  role: string
  display_name: string
  muted_by_owner: boolean
  active_stream?: {
    stream_session_id: string
    state: string
  }
}

export interface ChatMessage {
  message_id: string
  participant_session_id: string
  client_message_id: string
  text: string
  created_at: string
  not_persisted?: boolean
  display_name?: string
}

export interface ValidateAdminTokenResult {
  valid: boolean
}

export interface StartStreamResult {
  stream_session_id: string
  whip_url: string
  whip_bearer_token: string
  ingress_id: string
  ingress_participant_identity: string
}

export interface StopStreamResult {
  stopped: boolean
}

export interface LeaveResult {
  left: boolean
}

export interface CloseRoomResult {
  closed: boolean
}

export interface MuteResult {
  ok: boolean
}

export interface KickResult {
  kicked: boolean
}

export interface SendMessageResult {
  message_id: string
  persisted_at: string
}

export interface ChatHistoryResponse {
  messages: ChatMessage[]
}

export interface ApiErrorBody {
  error?: {
    code?: string
    message?: string
  }
}

// LiveKitParams is the client-side connection tuple held by App and passed to
// the LiveKit and session hooks (not part of the server wire contract).
export interface LiveKitParams {
  url: string
  token: string
  room_id: string
}
