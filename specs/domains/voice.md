# Voice

## Purpose

Provides voice chat for every participant in a room: microphone capture and mute control, audio processing options, input device selection, and enforcement of owner-initiated muting.

## Key Files

- `web/src/components/AudioSettings.tsx` — microphone selection, noise and echo processing, local level meter, output selection and test
- `web/src/services/output.ts` — sink selection and device fallback
- `web/src/hooks/useShortcuts.ts` — focused-tab shortcuts and push-to-talk
- `web/src/components/Shortcuts.tsx` — remapping, conflicts and pointer hold

- `web/src/hooks/useVoiceChat.ts` — mic toggle, audio options, owner-mute enforcement
- `web/src/hooks/useAudioDevices.ts` — device enumeration, permission query/request
- `web/src/hooks/useLiveKitRoom.ts` — LiveKit audio capture defaults, remote audio attachment, active speakers
- `web/src/components/VoiceControls.tsx` — toolbar microphone and deafen controls, toggle states and localized hints
- `web/src/App.tsx` — wires audio processing state and first-unmute permission request
- `server/internal/livekit/roomservice.go` — server-side track mute (`MutePublishedTrack`)
- `web/src/stores/participantStore.ts` — speaking indicator state
- `web/src/stores/listening.ts` — local gains, deafen and ducking eligibility
- `web/src/stores/preferences.ts` — per-mode mix, cues and bindings
- `web/src/components/VideoPanel.tsx` — broadcast volume and attenuation

## Core Types

- `AudioProcessingOptions` — `web/src/hooks/useLiveKitRoom.ts`.
- `AudioDevice` — `web/src/hooks/useAudioDevices.ts`.
- `VoiceChatOptions` — `web/src/hooks/useVoiceChat.ts`.

## Flow

```
Room connected (mic OFF by default)
  │
  ├─ user activates the microphone icon or shortcut
  │     ├─ if microphone permission is not yet granted: useAudioDevices.requestPermission()
  │     │       -> getUserMedia({audio:true}) -> stop tracks -> enumerateDevices()
  │     └─ useVoiceChat.setMic -> room.localParticipant.setMicrophoneEnabled(true)
  │           -> publishes only the MICROPHONE audio track
  │
  ├─ remote participant audio (source=MICROPHONE, identity not stream:*)
  │     -> track.attach() into an HTMLAudioElement
  │
  ├─ ActiveSpeakersChanged -> participantStore.updateSpeaking(identities)
  │
  ├─ audio options changed -> room.options.audioCaptureDefaults updated;
  │     if mic track live and not muted -> track.restartTrack(defaults)
  │
  ├─ device selection changed while mic enabled -> switchActiveDevice('audioinput', id)
  │
  └─ owner mutes participant -> metadata {muted_by_owner:true}
        -> useVoiceChat forces setMicrophoneEnabled(false) and blocks toggleMic
```

## Invariants

- Local playback pause and picture-in-picture never add an audio sink or change microphone, voice or speech consent. The fullscreen room keeps the mixer, speech skip and microphone controls available. After three seconds of inactivity an open microphone triggers a warning before controls hide.

- The mixer sets element volume without restarting tracks. Voice gain is the mode level times the participant level. A local mute or deafen sets it to zero. Deafen also turns off the local microphone and undoing it leaves the microphone off.
- In Watching, audible remote speech attenuates only the broadcast (40% by default over 150 ms, return over 600 ms). Multiple speakers count once. Self, OBS, owner-muted and locally silent voices never trigger ducking. Cinema defaults to no ducking and silent cues.
- Stream and Cinema have separate persisted audio profiles. Device selection is separate from those profiles. Join, leave, chat and mention cues have individual switches. Playing suppresses ordinary chat cues. Participant overrides live in memory only.

- The microphone is off by default after joining. The toolbar toggle reflects the confirmed state through `aria-pressed` and a slashed or solid microphone icon. In push-to-talk mode it still shows the live state while the separate hold control handles activation.
- Audio settings allow device switching while live. Noise suppression and echo cancellation require a muted microphone.
- Competing audio: the client attaches remote microphone tracks only; the stream ingress audio is handled separately by the video panel.
- The client never requests camera access and never publishes video.
- Microphone access requires an explicit unmute, push-to-talk press or microphone test. The meter uses a local analyser only and stops capture on close even after a late grant. The output tone requires no input.
- If disabling the microphone fails, stop the local microphone track. Hold mode releases on key or pointer up, blur, hidden tab, disconnect, deafen and owner mute. Recheck pending permission and SDK activation. Shortcuts are remappable, avoid editing and navigation, and require browser focus.
- Apply `setSinkId` to existing and new microphone and broadcast playback elements where supported. Warn and fall back to system output on removal or denial. [Local speech](chat.md) uses system output and its own level times personal gain. Active synthesized speech can also trigger broadcast attenuation.
- Only the microphone audio track is published by participants.
- Audio capture defaults are `noiseSuppression: true`, `echoCancellation: true`, `autoGainControl: true`; the room uses `adaptiveStream: true` and `dynacast: true`.
- An owner restriction disables the microphone button and replaces the normal icon with a microphone and lock. Its accessible name and hint explain the restriction.
- Processing toggles are disabled while transmitting. Constraints are browser-dependent.

## Configuration

| Parameter | Source | Default | Notes |
| --- | --- | --- | --- |
| `noiseSuppression` | `web/src/hooks/useVoiceChat.ts` (`audioOptions` state), passed through `web/src/App.tsx` to `web/src/hooks/useLiveKitRoom.ts` | `true` | Browser capture constraint; applied via `restartTrack` |
| `echoCancellation` | `web/src/hooks/useVoiceChat.ts` (`audioOptions` state), passed through `web/src/App.tsx` | `true` | Same as above |
| `autoGainControl` | `new Room({audioCaptureDefaults})` | `true` | Fixed |
| `adaptiveStream` / `dynacast` | `new Room(...)` | `true` | Fixed room options |

## Extension Points

- Add audio processing options by extending `AudioProcessingOptions` and the checkbox list in `AudioSettings`.
- Route additional remote media elements through `followOutput` and release the binding on detach.
- Server-side voice moderation extends `RoomService.MuteParticipant` (see [moderation](participants/moderation.md)).

## Related Specs

- [Participants](participants/README.md) — roles and identity
- [Moderation](participants/moderation.md) — owner mute flow
- [LiveKit Contract](../contracts/livekit.md) — track sources and metadata
- [Product Scope](../architecture/product-scope.md) — publish constraints and exclusions
