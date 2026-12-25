import { useState, useCallback, useEffect } from 'react'
import { useLiveKitRoom } from './hooks/useLiveKitRoom'
import { useVoiceChat } from './hooks/useVoiceChat'
import { useChat } from './hooks/useChat'
import { useAudioDevices } from './hooks/useAudioDevices'
import { useSessionRestore } from './hooks/useSessionRestore'
import { useSessionActions } from './hooks/useSessionActions'
import { useStreamActions } from './hooks/useStreamActions'
import { useChatActions } from './hooks/useChatActions'
import type { LiveKitParams } from './types'
import { useRoomStore } from './stores/roomStore'
import { useStreamStore } from './stores/streamStore'
import { LandingScreen } from './components/LandingScreen'
import { VideoPanel } from './components/VideoPanel'
import { StatusBar } from './components/StatusBar'
import { VoiceControls } from './components/VoiceControls'
import { ChatPanel } from './components/ChatPanel'
import { BroadcastControls } from './components/BroadcastControls'
import { Participants } from './components/Participants'

function App() {
  const roomState = useRoomStore((s) => s.state)
  const role = useRoomStore((s) => s.role)
  const storedInviteToken = useRoomStore((s) => s.inviteToken)
  const streamState = useStreamStore((s) => s.state)
  const whipInfo = useStreamStore((s) => s.whipInfo)

  const [lkParams, setLkParams] = useState<LiveKitParams | null>(null)
  const [audioProcessing, setAudioProcessing] = useState<{ noiseSuppression: boolean; echoCancellation: boolean }>({ noiseSuppression: true, echoCancellation: true })

  // Session orchestration: landing form, create/join/leave/close/admin, stream and chat actions.
  // Declared before useLiveKitRoom so the LiveKit layer can call back into
  // handleRemoved when the server removes this client (room closed).
  const session = useSessionActions(setLkParams)
  const { copied, copyInvite, copiedLink, copyInviteLink, leaveRoom, closeRoom, handleRemoved, handleAutoRejoin } = session
  const { startStream, stopStream } = useStreamActions()

  const { room, streamTrack, streamAudioTrack } = useLiveKitRoom(lkParams, audioProcessing, handleRemoved, handleAutoRejoin)

  // Audio device management
  const {
    inputDevices,
    selectedDeviceId,
    permissionState,
    isLoading: devicesLoading,
    selectDevice,
    requestPermission,
  } = useAudioDevices()

  const {
    micEnabled,
    isMutedByOwner,
    toggleMic,
    noiseSuppression,
    echoCancellation,
    setNoiseSuppression,
    setEchoCancellation,
  } = useVoiceChat(room, audioProcessing, selectedDeviceId)
  const { sendMessage, loadHistory, loadingHistory, loadOlder, loadingOlder } = useChat(room)
  const { sendChat } = useChatActions(sendMessage)

  const { isRestoringSession } = useSessionRestore(setLkParams, session.setDisplayName)

  // Request microphone permission when user first tries to unmute
  const handleToggleMic = useCallback(async () => {
    // If microphone permission has not been granted yet, request it first
    if (!micEnabled && permissionState !== 'granted' && permissionState !== 'denied') {
      await requestPermission()
    }
    toggleMic()
  }, [micEnabled, permissionState, requestPermission, toggleMic])

  // Sync audio processing options between hook and room
  useEffect(() => {
    setAudioProcessing({ noiseSuppression, echoCancellation })
  }, [noiseSuppression, echoCancellation])

  // Load chat history when connected to room
  useEffect(() => {
    if (roomState === 'CONNECTED' && lkParams) {
      loadHistory()
    }
  }, [roomState, lkParams, loadHistory])

  const isConnected = roomState === 'CONNECTED'

  if (roomState === 'NOT_CONNECTED' || isRestoringSession) {
    return <LandingScreen {...session} isRestoringSession={isRestoringSession} />
  }

  return (
    <div className="flex h-screen bg-[#1b2636] text-slate-200">
      <div className="flex-1 flex flex-col min-h-0">
        <VideoPanel streamTrack={streamTrack} streamAudioTrack={streamAudioTrack} />
        <VoiceControls
          micEnabled={micEnabled}
          onToggleMic={handleToggleMic}
          disabled={!isConnected}
          noiseSuppression={noiseSuppression}
          echoCancellation={echoCancellation}
          onNoiseSuppressionChange={setNoiseSuppression}
          onEchoCancellationChange={setEchoCancellation}
          audioDevices={inputDevices}
          selectedDeviceId={selectedDeviceId}
          onDeviceChange={selectDevice}
          devicesLoading={devicesLoading}
          isMutedByOwner={isMutedByOwner}
        />
        <StatusBar />
      </div>
      <div className="w-80 border-l border-slate-700/50 flex flex-col">
        <div className="flex items-center justify-between px-3 py-2 border-b border-slate-700/50 gap-2">
          <Participants />
          {role === 'owner' ? (
            <button
              onClick={closeRoom}
              className="px-2 py-1 bg-red-600/20 hover:bg-red-600/40 text-red-400 text-xs rounded"
              title="Close the room for everyone and return to the landing screen"
            >
              Close Room
            </button>
          ) : null}
          <button
            onClick={leaveRoom}
            className="px-2 py-1 bg-red-600/20 hover:bg-red-600/40 text-red-400 text-xs rounded"
          >
            Leave
          </button>
        </div>
        {storedInviteToken && (
          <div className="px-3 py-2 border-b border-slate-700/50 space-y-2">
            <div className="flex items-center gap-2">
              <span className="text-xs text-slate-400 shrink-0">Invite:</span>
              <span className="text-xs font-mono text-slate-300 truncate flex-1" title={storedInviteToken}>
                {storedInviteToken}
              </span>
              <button
                onClick={copyInvite}
                className="px-2 py-0.5 bg-slate-700 hover:bg-slate-600 text-slate-300 text-xs rounded shrink-0"
              >
                {copied ? 'Copied!' : 'Copy'}
              </button>
            </div>
            <button
              onClick={copyInviteLink}
              className="w-full px-2 py-0.5 bg-slate-700 hover:bg-slate-600 text-slate-300 text-xs rounded"
              title="Copy a shareable link that fills in the invite token automatically"
            >
              {copiedLink ? 'Copied!' : 'Copy invite link'}
            </button>
          </div>
        )}
        <ChatPanel
          onSend={sendChat}
          disabled={!isConnected}
          loadingHistory={loadingHistory}
          onLoadOlder={loadOlder}
          loadingOlder={loadingOlder}
        />
        <div className="shrink-0">
          <BroadcastControls
            streamState={streamState}
            whipInfo={whipInfo}
            onStartStream={startStream}
            onStopStream={stopStream}
            disabled={!isConnected}
            isOwner={role === 'owner'}
          />
        </div>
      </div>
    </div>
  )
}

export default App
