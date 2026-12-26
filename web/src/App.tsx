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
import { InviteBar } from './components/InviteBar'
import { RoomActionsRow } from './components/RoomActionsRow'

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
        <RoomActionsRow isOwner={role === 'owner'} onCloseRoom={closeRoom} onLeave={leaveRoom} />
        {storedInviteToken && (
          <InviteBar
            inviteToken={storedInviteToken}
            copied={copied}
            copiedLink={copiedLink}
            onCopyInvite={copyInvite}
            onCopyInviteLink={copyInviteLink}
          />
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
