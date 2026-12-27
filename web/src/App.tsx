import { useState, useCallback, useEffect, useRef } from 'react'

import { useShortcuts } from './hooks/useShortcuts'
import { HoldToTalk, Shortcuts } from './components/Shortcuts'
import { useLiveKitRoom } from './hooks/useLiveKitRoom'
import { useVoiceChat } from './hooks/useVoiceChat'
import { useChatSync } from './hooks/useChatSync'
import { useChat } from './hooks/useChat'
import { useAudioDevices } from './hooks/useAudioDevices'
import { useSessionRestore } from './hooks/useSessionRestore'
import { useSessionActions } from './hooks/useSessionActions'
import { DelegationContext, useDelegation } from './hooks/useDelegation'
import { useStreamActions } from './hooks/useStreamActions'
import { useChatActions } from './hooks/useChatActions'
import { useListening } from './stores/listening'
import { usePreferences, useText } from './stores/preferences'
import { RoomDeck } from './components/RoomDeck'
import { Choice, Dialog, Failure } from './components/Common'
import { bindSpeech } from './services/speech'
import { Speaking } from './components/SpeechControls'
import { AudioSettings } from './components/AudioSettings'
import { Mixer } from './components/Mixer'
import type { LiveKitParams } from './types'
import { useRoomStore } from './stores/roomStore'
import { useStreamStore } from './stores/streamStore'
import { LandingScreen } from './components/LandingScreen'
import { VideoPanel } from './components/VideoPanel'
import { StatusBar } from './components/StatusBar'
import { DeafenButton, VoiceControls } from './components/VoiceControls'
import { BroadcastControls } from './components/BroadcastControls'
import { InviteBar } from './components/InviteBar'
import { Cinema } from './components/Cinema'
import { RoomActionsRow } from './components/RoomActionsRow'

function App() {
  useEffect(bindSpeech, [])
  const t = useText()
  const language = usePreferences((s) => s.language)
  useEffect(() => {
    document.documentElement.lang = language
  }, [language])
  const { mode, playing, deaf } = useListening()
  const [watch, setWatch] = useState(false)
  const startWatching = (streamMuted: boolean) => {
    useStreamStore.setState({ previewOff: false, paused: false })
    useListening.setState({ playing: false, streamMuted })
    setWatch(false)
  }
  const roomState = useRoomStore((s) => s.state)
  const cinemaSession = useRoomStore((s) => s.participantId)
  const role = useRoomStore((s) => s.role)
  const storedInviteToken = useRoomStore((s) => s.inviteToken)
  const [phraseTarget, setPhraseTarget] = useState<HTMLDivElement | null>(null)

  const [lkParams, setLkParams] = useState<LiveKitParams | null>(null)
  const [audioProcessing, setAudioProcessing] = useState<{ noiseSuppression: boolean; echoCancellation: boolean }>({
    noiseSuppression: true,
    echoCancellation: true,
  })

  // Session orchestration: landing form, create/join/leave/close/admin, stream and chat actions.
  // Declared before useLiveKitRoom so the LiveKit layer can call back into
  // handleRemoved when the server removes this client (room closed).
  const session = useSessionActions(setLkParams)
  const { copied, copyInvite, copiedLink, copyInviteLink, leaveRoom, closeRoom, handleRemoved, handleAutoRejoin } =
    session
  const delegation = useDelegation()
  const version = delegation.view?.can_broadcast ? delegation.view.version : null
  const { startStream, stopStream, checkStream } = useStreamActions(version, delegation.view !== undefined)

  const { room, streamTrack, streamAudioTrack } = useLiveKitRoom(
    lkParams,
    audioProcessing,
    handleRemoved,
    handleAutoRejoin
  )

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
    micError,
    isMutedByOwner,
    setMic,
    noiseSuppression,
    echoCancellation,
    setNoiseSuppression,
    setEchoCancellation,
  } = useVoiceChat(room, audioProcessing, selectedDeviceId)
  const { announcement, sendMessage, loadingHistory, loadOlder, loadingOlder, retryHistory } = useChat(room)
  const chatControls = useChatSync(room)
  const { sendChat, retry } = useChatActions(sendMessage, chatControls.changed)

  const { isRestoringSession, recovery } = useSessionRestore(
    setLkParams,
    session.setDisplayName,
    session.hasInvite,
    session.reportFailure,
    session.clearError
  )

  const [accessFailed, setAccessFailed] = useState(false)
  const micRequest = useRef(0)
  useEffect(() => {
    setAccessFailed(false)
    micRequest.current++
  }, [deaf, isMutedByOwner, room])

  const live = useRoomStore((s) => s.liveConnected && !s.reconnecting)
  const isConnected = roomState === 'CONNECTED' && live
  const handleMic = useCallback(
    async (enabled: boolean) => {
      const request = ++micRequest.current
      if (!enabled) {
        if (room) await setMic(false)
        return
      }
      if (!live || isMutedByOwner || deaf || useListening.getState().ownerMuted) return
      setAccessFailed(false)
      if (permissionState !== 'granted' && !(await requestPermission())) {
        if (request === micRequest.current) setAccessFailed(true)
        return
      }
      const state = useRoomStore.getState()
      if (
        request === micRequest.current &&
        !useListening.getState().ownerMuted &&
        !useListening.getState().deaf &&
        state.liveConnected &&
        !state.reconnecting
      )
        await setMic(true)
    },
    [room, setMic, live, isMutedByOwner, deaf, permissionState, requestPermission]
  )
  const handleToggleMic = useCallback(() => void handleMic(!micEnabled), [handleMic, micEnabled])
  const controls = useShortcuts(isConnected, deaf || isMutedByOwner, handleToggleMic, handleMic)

  // Sync audio processing options between hook and room
  useEffect(() => {
    setAudioProcessing({ noiseSuppression, echoCancellation })
  }, [noiseSuppression, echoCancellation])

  useEffect(() => {
    if (!isConnected) setWatch(false)
  }, [isConnected])

  if (roomState === 'NOT_CONNECTED' || roomState === 'CONNECTING' || isRestoringSession) {
    return <LandingScreen {...session} isRestoringSession={isRestoringSession} recovery={recovery} />
  }

  return (
    <DelegationContext.Provider value={delegation}>
      <RoomDeck
        theater={controls.theater}
        toggleTheater={playing ? undefined : () => controls.setTheater(!controls.theater)}
        mic={micEnabled}
        header={
          <>
            {mode === 'stream' && (
              <Choice
                className="tool-group"
                label={t('My view', 'Мой вид')}
                options={[t('Playing', 'Играю'), t('Watching', 'Смотрю')]}
                value={playing}
                change={(next) => {
                  if (next) useListening.setState({ playing: true })
                  else if (playing) setWatch(true)
                }}
              />
            )}
            {watch && (
              <Dialog title={t('Open broadcast', 'Открыть эфир')} close={() => setWatch(false)}>
                <div className="flex flex-wrap gap-3">
                  <button className="btn" onClick={() => startWatching(true)}>
                    {t('Video only', 'Только видео')}
                  </button>
                  <button className="primary" onClick={() => startWatching(false)}>
                    {t('Video with sound', 'Видео со звуком')}
                  </button>
                </div>
              </Dialog>
            )}
            {storedInviteToken && (
              <InviteBar
                inviteToken={storedInviteToken}
                copyFailed={session.copyFailed}
                copied={copied}
                copiedLink={copiedLink}
                onCopyInvite={copyInvite}
                onCopyInviteLink={copyInviteLink}
              />
            )}
          </>
        }
        actions={
          <RoomActionsRow
            isOwner={role === 'owner'}
            onCloseRoom={closeRoom}
            onLeave={() => {
              void handleMic(false)
              void leaveRoom(!!delegation.view?.selected && delegation.view.can_broadcast)
            }}
          />
        }
        chat={{
          controls: chatControls,
          announcement,
          onSend: sendChat,
          onRetry: retry,
          retryHistory,
          disabled: !isConnected,
          loadingHistory,
          onLoadOlder: loadOlder,
          loadingOlder,
          phraseTarget,
        }}
        tools={
          <>
            <div className="tool-group" role="group" aria-label={t('Voice chat', 'Разговор')}>
              <VoiceControls
                micEnabled={micEnabled}
                onToggleMic={handleToggleMic}
                disabled={!isConnected}
                deaf={deaf}
                hold={controls.hold}
                isMutedByOwner={isMutedByOwner}
              />
              <DeafenButton />
              <HoldToTalk controls={controls} disabled={!isConnected || deaf || isMutedByOwner} />
            </div>
            <div className="tool-group" role="group" aria-label={t('Audio settings', 'Настройки звука')}>
              <Mixer />
              <AudioSettings
                micEnabled={micEnabled}
                disabled={!isConnected || deaf}
                noiseSuppression={noiseSuppression}
                echoCancellation={echoCancellation}
                onNoiseSuppressionChange={setNoiseSuppression}
                onEchoCancellationChange={setEchoCancellation}
                inputDevices={inputDevices}
                deviceId={selectedDeviceId}
                onDeviceChange={selectDevice}
                devicesLoading={devicesLoading}
              />
            </div>
            <div
              className="tool-group mr-auto"
              role="group"
              aria-label={t('Shortcuts and connection', 'Клавиши и связь')}
            >
              <Shortcuts controls={controls} />
              <StatusBar video={streamTrack} audio={streamAudioTrack} room={room} />
            </div>
            <Speaking />
            {(micError || accessFailed) && (
              <p role="alert">
                {t('Check microphone access and retry.', 'Проверьте доступ к микрофону и повторите.')}
              </p>
            )}
            <BroadcastControls
              video={streamTrack}
              audio={streamAudioTrack}
              canBroadcast={version !== null}
              disabled={!isConnected}
              onStartStream={startStream}
              onStopStream={stopStream}
              onCheck={checkStream}
            />
          </>
        }
      >
        {session.sessionError && <Failure code={session.failureCode} message={session.sessionError} />}
        {mode === 'cinema' && (
          <Cinema key={cinemaSession} room={room} setTheater={controls.setTheater} />
        )}
        <VideoPanel streamTrack={streamTrack} streamAudioTrack={streamAudioTrack} phrases={setPhraseTarget} />
      </RoomDeck>
    </DelegationContext.Provider>
  )
}
export default App
