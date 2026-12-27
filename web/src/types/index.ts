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

export type RoomMode = 'stream' | 'cinema'
export interface RoomPreview {
  name: string
  mode: RoomMode
  participant_count: number
  capacity: number
  active_stream: boolean
}

export interface RoomInfo {
  name?: string
  mode?: RoomMode
  expires_at?: string
  room_id: string
  invite_token: string
  invite_url: string
  owner_session_id: string
  livekit_token: string
  livekit_url: string
}

export interface JoinResult {
  name?: string
  mode?: RoomMode
  expires_at?: string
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
  name?: string
  mode?: RoomMode
  expires_at?: string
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
  sequence?: number
  message_id: string
  author_id: string
  reply_to?: string
  quote?: string
  mention_id?: string
  edited?: boolean
  deleted?: boolean
  reactions?: Reaction[]
  revision?: number
  client_message_id: string
  text: string
  created_at: string
  not_persisted?: boolean
  display_name?: string
}

export interface ValidateAdminTokenResult {
  valid: boolean
}

export interface DelegationCommand {
  action: 'sync' | 'offer' | 'accept' | 'decline' | 'revoke'
  participant_session_id: string
  target_id?: string
  version?: number
}

export interface DelegationView {
  state: 'owner' | 'pending' | 'accepted' | 'revoking'
  version: number
  target_id: string
  target_name: string
  selected: boolean
  can_broadcast: boolean
  occupied: boolean
  own_stream_id: string
}

export interface StartStreamRequest {
  participant_session_id: string
  version?: number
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

export interface ChatCommand {
  participant_session_id: string
  action: 'history' | 'context' | 'search' | 'edit' | 'delete' | 'react' | 'pin' | 'sync'
  after?: number
  before?: string
  limit?: number
  message_id?: string
  text?: string
  emoji?: string
  enabled?: boolean
}

export interface Reaction {
  emoji: string
  count: number
  mine: boolean
}

export interface ChatHistoryResponse {
  revision?: number
  pin?: ChatMessage | null
  more?: boolean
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

export type CinemaPhase = 'lobby' | 'checking' | 'countdown' | 'watching' | 'break' | 'waiting' | 'ended'
export type CinemaAction =
  | 'sync'
  | 'title'
  | 'collect'
  | 'status'
  | 'countdown'
  | 'cancel'
  | 'request'
  | 'withdraw'
  | 'later'
  | 'break'
  | 'extend'
  | 'return'
  | 'finish'
  | 'issue'
  | 'poll'
  | 'vote'
  | 'close_poll'
  | 'decide'

export interface CinemaCommand {
  participant_session_id: string
  action: CinemaAction
  version?: number
  value?: string
  minutes?: number
  confirm?: boolean
  options?: string[]
  choice?: number
}

export interface CinemaPerson {
  name: string
  self: boolean
  host: boolean
  status: '' | 'ready' | 'minute' | 'silent' | 'watching' | 'away' | 'returned'
  request: '' | 'asked' | 'later'
  issue: '' | 'audio' | 'video' | 'stutter'
}

export interface CinemaPoll {
  question: string
  options: string[]
  choice: number
  totals?: number[]
  winner: number
}

export interface CinemaView {
  context_version: number
  version: number
  phase: CinemaPhase
  title: string
  reason: string
  server_time: string
  deadline: string | null
  people: CinemaPerson[]
  poll: CinemaPoll | null
}
