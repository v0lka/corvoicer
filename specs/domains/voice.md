# Voice

## Purpose

Provides voice chat for every participant in a room: microphone capture and mute control, audio processing options, input device selection, and enforcement of owner-initiated muting.

## Key Files

- `web/src/hooks/useVoiceChat.ts` — mic toggle, audio options, owner-mute enforcement
- `web/src/hooks/useAudioDevices.ts` — device enumeration, permission query/request
- `web/src/hooks/useLiveKitRoom.ts` — LiveKit audio capture defaults, remote audio attachment, active speakers
- `web/src/components/VoiceControls.tsx` — mic button, device selector, noise/echo checkboxes
- `web/src/App.tsx` — wires audio processing state and first-unmute permission request
- `server/internal/livekit/roomservice.go` — server-side track mute (`MutePublishedTrack`)
- `web/src/stores/participantStore.ts` — speaking indicator state

## Core Types

- `AudioProcessingOptions` — `web/src/hooks/useLiveKitRoom.ts`.
- `AudioDevice` — `web/src/hooks/useAudioDevices.ts`.
- `VoiceChatOptions` — `web/src/hooks/useVoiceChat.ts`.

## Flow

```
Room connected (mic OFF by default)
  │
  ├─ user clicks "Unmute"
  │     ├─ if microphone permission is not yet granted (and not denied): useAudioDevices.requestPermission()
  │     │       -> getUserMedia({audio:true}) -> stop tracks -> enumerateDevices()
  │     └─ useVoiceChat.toggleMic -> room.localParticipant.setMicrophoneEnabled(true)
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

- The microphone is off by default after joining.
- Competing audio: the client attaches remote microphone tracks only; the stream ingress audio is handled separately by the video panel.
- The client never requests camera access and never publishes video.
- Microphone permission is requested only when the user first attempts to unmute.
- Only the microphone audio track is published by participants.
- Audio capture defaults are `noiseSuppression: true`, `echoCancellation: true`, `autoGainControl: true`; the room uses `adaptiveStream: true` and `dynacast: true`.
- A participant muted by the owner stays muted: the mic button is disabled and shows "Muted by host".
- Changing audio processing options while the mic is live restarts the track with the new constraints.

## Configuration

| Parameter | Source | Default | Notes |
| --- | --- | --- | --- |
| `noiseSuppression` | `web/src/hooks/useVoiceChat.ts` (`audioOptions` state), passed through `web/src/App.tsx` to `web/src/hooks/useLiveKitRoom.ts` | `true` | Browser capture constraint; applied via `restartTrack` |
| `echoCancellation` | `web/src/hooks/useVoiceChat.ts` (`audioOptions` state), passed through `web/src/App.tsx` | `true` | Same as above |
| `autoGainControl` | `new Room({audioCaptureDefaults})` | `true` | Fixed |
| `adaptiveStream` / `dynacast` | `new Room(...)` | `true` | Fixed room options |

## Extension Points

- Add audio processing options by extending `AudioProcessingOptions` and the checkbox list in `VoiceControls`.
- Add output device selection via `useAudioDevices` (currently only `audioinput` is listed).
- Server-side voice moderation extends `RoomService.MuteParticipant` (see [moderation](participants/moderation.md)).

## Related Specs

- [Participants](participants/README.md) — roles and identity
- [Moderation](participants/moderation.md) — owner mute flow
- [LiveKit Contract](../contracts/livekit.md) — track sources and metadata
- [Product Scope](../architecture/product-scope.md) — publish constraints and exclusions
