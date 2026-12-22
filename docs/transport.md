# isola transport

isola streams the browser like this: offscreen Chromium paints → H.264 → WebSocket → WebCodecs on a canvas. There is no VNC, no WebRTC, no X11 desktop and no peer-to-peer connection. The container encodes, the isola process relays, and the viewer decodes in the same page that talks to the API.

A throwaway sandbox only needs a picture, a way to click, and a way to shut it down. It does not need a desktop protocol or a video-call stack. This page explains how the stream works.

Input messages are listed in [Automation → Session WebSocket](automation.md#session-websocket-custom-clients). Fixing a frozen picture is covered in [Troubleshooting](troubleshooting.md#the-stream-is-blank-or-frozen).

## Why not VNC or WebRTC

| Stack | What it brings | Why isola does not use it |
| :--- | :--- | :--- |
| VNC / RFB | A framebuffer of a real X session, x11vnc, extra hops, outdated DES-based auth, no hardware decoding in the viewer. | There is no desktop. Electron paints offscreen, and isola never runs an X display. |
| WebRTC | ICE, STUN/TURN, DTLS-SRTP, SDP, peer connections, and a media stack built for calls. | The viewer and the encoder already talk through the same server, so NAT traversal is not needed. isola sends one encoded stream to every viewer; WebRTC would encode once per viewer. |

isola keeps what a hosted Chromium needs: capture of only the changed areas, one H.264 encode, a small binary packet format, and JSON input on a second socket so video never delays a click.

In practice this means:

- **One origin for the UI, API and video.** Video is `/ws/{sessionId}` on port 8080. No extra media port, no TURN credentials, no VNC password.
- **One encoder per quality level, not per viewer.** A share-link viewer joins the encoder that is already running, and a session runs at most two encoders, so any number of viewers cost at most two encoders.
- **Decoding in the browser.** Annex-B frames go to `VideoDecoder` and are drawn on a canvas. MSE with fMP4 is only a fallback.
- **Clicks land in the frame that drew the pixels**, including cross-origin embeds such as a video player inside another page, because input is sent through CDP to the iframe itself instead of as a fake click on the window.

## Path

```
Electron offscreen paint
        │  ISOL frames on a Unix socket
        ▼
isola-streamer  ── ffmpeg H.264 ──► shared encoder run
        │
        │  WebSocket :5900 (loopback)
        ▼
isola process (relay)
        │
        │  /ws/{sessionId}
        ▼
viewer  ── WebCodecs (Annex-B) or MSE (fMP4)
```

One container serves one session. `isola-streamer` runs one ffmpeg process per combination of bitrate, scale and decode mode, and sends its output to every viewer using that combination. A share-link viewer therefore does not start a second encoder.

At most two encoder runs are active per session (`maxConcurrentRuns` in `stream_hub.go`). The adaptive bitrate (ABR) ladder has four levels, so three viewers on different levels used to mean three libx264 processes in a three-CPU container. That tripled the encoding cost on top of capture and muxing, starved the frame loop, and turned a quality change into a stall. Two runs cover the owner and one share viewer on different levels; a third viewer joins one of the running encoders. Runs are never shared between decode modes or capture sizes. A viewer whose format or size matches no running encoder gets its own, even above the limit, because otherwise it would get a picture it cannot decode.

The captured pixels never leave the container. Electron writes changed rectangles to `/run/isola/frame.sock` (with an `ISOL` magic header). The streamer combines them and feeds them to ffmpeg. The socket cannot be reached from the host or the viewer. The streamer's port `5900` is published on loopback only, and the relay is its only client.

### Capture (`ISOL`)

The browser does not send the whole screen on every tick. Each frame is a 32-byte header (the `ISOL` magic, surface size and stride, the number of changed rectangles, and a `ts_ns` timestamp) followed by the changed rectangles and their pixels. A blinking cursor costs a few kilobytes; a full 1440p frame would be about 15 MB. One rectangle that covers the whole surface is a full refresh. The runner sends a full refresh first after a navigation, tab switch or resize. After that it compares each paint with what the streamer already has and sends only the band of rows that differ, so an unchanged repaint sends nothing. Because each frame depends on the ones before it, the streamer never drops one: if it falls behind, the producer waits.

`ts_ns` is the wall-clock time in UTC nanoseconds (`CLOCK_REALTIME`), so a reader can subtract its own clock to measure delay. The streamer reads it, but nothing after it uses it: ffmpeg is fed `-f rawvideo`, which has no timestamps, so ffmpeg produces a constant frame rate from the capture rate.

The streamer does not trust this socket:

- the surface is limited to 8192 pixels per side
- the stride must be between `width*4` and `8192*4`
- the changed area cannot be larger than the surface
- a frame that starts but stops arriving is dropped after 5 seconds (a producer that sends nothing at all stays connected)

The encoder skips ticks while nothing changes, but never for longer than `ISOLA_STATIC_KEEPALIVE_MS` (default 2 seconds; `0` turns this off). Idle pages stay cheap without looking frozen. With MSE, a single change also gets a follow-up frame 40 ms later so the fMP4 muxer can finish the fragment; otherwise the change would wait until the next keepalive.

Only the active tab of a connected viewer is drawn at the full capture rate. Other tabs, and every tab while no viewer is connected, run at `ISOLA_BACKGROUND_FPS` (default `1`; `0` or less uses the capture rate). An offscreen window is drawn whether anyone sees it or not, and without a GPU a background tab drawing WebGL at full rate takes CPU from the tab on screen.

When a page loads, isola also schedules full-screen `capturePage()` reads after the load, because offscreen painting misses images on GPU layers (large header and background images). Once a page has sent a full frame, only the later read runs (`ISOLA_LOAD_CAPTURE_DELAYS_MS`, default `1200,5000`).

### Encode

A change goes to ffmpeg as soon as the frame rate allows, instead of waiting for the next tick. The pace is kept on average (`feedPacer` in `stream_hub.go`), so a frame that arrives a few milliseconds early or late is not lost.

For WebCodecs viewers ffmpeg writes AVI to its output pipe. The container is used only because it states the length of each picture; the streamer takes the unchanged Annex-B bytes out (`avi_reader.go`) and sends each picture the moment it is complete. Raw H.264 has no lengths, so the end of a picture would show only when the next one starts, one frame later.

ffmpeg reads the combined BGRA image, converts it, and produces H.264 High profile (`avc1.6400LL`). The level depends on the capture size, from 3.0 at 720p up to 5.1 at 4K. High profile is about 15% more efficient than Constrained Baseline at the same bitrate, which matters most for pages with a lot of text.

Hardware encoding is used when the container has access to it (QSV or VAAPI on `/dev/dri`, or NVENC when the NVIDIA encoder is present). Otherwise libx264 is used. Bitrate scales with the number of pixels (6 Mbps at 720p, at least 2 Mbps), so large captures keep their quality.

One slow viewer never holds up the others. Each viewer has a small queue. If a viewer falls behind, its packets are dropped until the next keyframe, instead of slowing down the shared encoder. A viewer that just joined (or whose queue overflowed) skips frames until a keyframe arrives, because it cannot decode frames that depend on ones it never received. libx264 cannot produce a keyframe on demand in a running pipe, so `request_keyframe` restarts the encoder.

Control messages and video share the same queue, so a `stream_reset` can never arrive before the last frame of the old stream or after the first frame of the new one.

## Two sockets

`/ws/{sessionId}` is a WebSocket. A query parameter selects the channel, so there is no second port:

| Socket | Query | Carries |
| :--- | :--- | :--- |
| Video | `channel=isola` (default) | Binary video and audio, plus JSON control (`stream_init`, metrics, pong). |
| Input | `channel=input` | JSON mouse, keyboard, clipboard and tab messages. |

While a person solves a captcha for an agent ([`kind: check`](automation.md#handing-the-browser-to-a-person)), the relay opens the input socket with `/input?guard=password`. The streamer confirms with the response header `X-Isola-Guard: password`, drops `type`, `chord`, `clipboard_set` and `clipboard_sync` while a password, card or one-time-code field has the focus, and answers `{"type":"input_refused","reason":"password"}`. The relay refuses an image that does not confirm, and forwards only `ping` and `request_keyframe` on the video socket.

They are separate so a large video message never delays a click. Authentication and the `host=1` flag are covered in [API → WebSocket](api.md#websocket).

### Relay lifecycle and limits

The Go relay is the only step between a viewer and a container, and it is responsible for closing both sockets. These limits are set in `backend/pkg/wsproxy/duplex.go`:

| Limit | Value | Why |
| :--- | :--- | :--- |
| Write timeout, both directions | 30 s per message | A viewer or container that stops reading must not tie up the relay (and the other socket) forever. The streamer already uses 10 s per write. |
| Container read timeout | 90 s between messages | A container that stops sending frames is disconnected instead of keeping the viewer open. |
| Client message size | 12 MiB | Input and control messages are small JSON. Unlimited client messages would allow denial of service. |
| Container message size | 32 MiB | The streamer sends one message per packet, so the largest real message is one keyframe (well under 1 MiB at 1080p). 32 MiB leaves plenty of room; a smaller limit would break video and a larger one would not protect anything. |
| Container text (control) message size | 1 MiB | Control and status JSON does not grow with the picture, so it gets its own, smaller limit. |
| Client read timeout | none | An idle viewer can send nothing for minutes. A ping every 30 seconds (with its own 10 s write timeout) checks the connection. |

When any of the three relay goroutines stops (the viewer leaves, the container goes away, or a keepalive write fails), it closes both sockets and the `done` channel exactly once. `wg.Wait` therefore never returns with a socket still open, and a disconnected viewer never leaves a container subscription behind. Closing in the middle of a frame is safe: the write in progress returns an error instead of crashing.

### Analysis messages (server → client)

The input socket also carries the analysis data, so the viewer can show traffic without another connection. Clients must ignore `type` values they do not know, because new ones are added over time.

| `type` | Payload |
| :--- | :--- |
| `net_init` | `{ entries: [...] }`: the recorded requests, sent when a viewer connects. |
| `net` | `{ e: {...} }`: one request. The same request is sent several times as it progresses, so merge by `e.id`. |
| `headers` | `{ e: { id, url, s, tb, hd, pst, tls } }`: a page's response headers, its header grade and its certificate summary. `tls.security_state` is CDP's verdict (`secure`, `neutral`, `insecure`, …), and `pst.tls_state` / `pst.note` repeat it alongside the grade it capped. Sent separately from `net` so other requests stay small. |
| `console` | `{ l, t, tb, ts }`: one console line. |
| `cookie` | `{ d, n, v, h, s, fp? }`: one parsed `Set-Cookie`. `fp` names the product when the cookie name matches a known fingerprint. |
| `tabs` | `{ tabs: [...] }`: the tabs open in the container. |

These messages only describe what happened. Raw CDP, response bodies and `Set-Cookie` header maps are never sent (cookie data goes through the `cookie` messages).

```
ws://localhost:8080/ws/<SESSION_ID>?channel=isola&mode=webcodecs&session_token=<TOKEN>
ws://localhost:8080/ws/<SESSION_ID>?channel=input&host=1&session_token=<TOKEN>
```

`mode=webcodecs` is set in the connection URL, not in a first message. The built-in viewer sets it when `VideoDecoder` exists; otherwise the streamer sends fMP4 for MSE. Choosing the mode in a message caused race conditions on slow connections and broke the session.

## Binary packets (`channel=isola`)

Each media frame is one binary WebSocket message: a 10-byte little-endian header followed by the payload.

| Offset | Size | Field |
| :--- | :--- | :--- |
| 0 | 1 | Marker: `0x01` fMP4 segment, `0x02` Annex-B access unit, `0x03` Opus packet |
| 1 | 1 | Flags: bit 0 set = keyframe (video only) |
| 2–5 | 4 | Sequence number (uint32 LE) |
| 6–9 | 4 | Payload length (uint32 LE) |
| 10+ | *n* | Payload |

Set `binaryType = 'arraybuffer'` on the socket, and ignore markers you do not know.

**WebCodecs (`0x02`).** The payload is one H.264 access unit in Annex-B format (`avc1.6400LL`, High profile in current builds). SPS and PPS are sent before each keyframe. Pass it to `EncodedVideoChunk` with `type: 'key'` when flag bit 0 is set, and draw the result on a canvas.

`VideoDecoder.decode()` does not wait, so frames waiting to be decoded add delay. After a burst, or when the browser tab was throttled, every frame is still decoded in order and the viewer shows the past. The built-in viewer limits this backlog to 250 ms of video (`MAX_DECODE_BACKLOG_MS`). When it is exceeded, it drops the queued frames, asks for a keyframe, and continues from the next keyframe, which is the current picture. It refuses other frames until then. The viewer reports this once per second in its metrics (`decodeBacklogMs`, `decodeDroppedFrames` and `decodeCatchUps` in `IsolaStreamMetrics`).

Two rules come from WebCodecs itself:

- `VideoDecoder.reset()` leaves the decoder unconfigured. A client that resets on `stream_reset` must call `configure()` again, or every later `decode()` throws an error.
- When `stream_reset` and `stream_init` arrive with the same codec string, you do not need a new decoder or canvas. Resize the canvas in place, so a quality change does not allocate a decoder or blank the picture.

**MSE (`0x01`).** The payload is an fMP4 fragment. The first segment after `stream_init` is an init segment; later ones are media segments. Only use this when WebCodecs is not available.

**Audio (`0x03`).** Raw Opus packets of 20 ms, sent only while audio is on for the session (`POST /api/sessions/{id}/audio`) and a viewer is connected. The streamer starts the audio encoder when audio is first turned on, keeps it running while at least one viewer is connected, and stops it a few seconds after audio is turned off or the last viewer leaves, so an unwatched session does not encode audio. Decode it with `AudioDecoder` into an `AudioContext`. Audio uses the video socket; there is no third socket.

## JSON on the video socket

Text messages are JSON objects with a `type` field. Unknown types are ignored.

### `stream_init` (server → client)

The first message after connecting, and again after every encoder restart:

```json
{
  "type": "stream_init",
  "codec": "avc1.64001E",
  "width": 1280,
  "height": 720,
  "capture_width": 1280,
  "capture_height": 720,
  "encode_fps": 25,
  "bitrate_kbps": 6000,
  "base_bitrate": 6000,
  "mode": "webcodecs"
}
```

- `width` and `height` are the size of the encoded video. ABR can make it smaller.
- `capture_width` and `capture_height` are the page size. Convert pointer positions to this size, not to the video size.
- `mode` is only included for Annex-B clients.
- `base_bitrate` is the session's maximum. ABR must not ask for more.
- `codec` is `avc1.6400` plus the H.264 level byte for the capture size (for example `1E` at 720p and `28` at 1080p).

### `stream_reset` (server → client)

Sent right before a new `stream_init` when the encoder is replaced (bitrate change, keyframe request or resize). Close your `VideoDecoder` or `SourceBuffer` and wait for the next `stream_init`.

A `stream_reset` is always followed by a `stream_init`.

### Streamer endpoints that change state

These are on the streamer's local port and are called by the backend. Like `/navigate`, they only accept `POST` and return `405` for anything else, so a stray `GET` (a prefetch, a link preview, an `<img>` tag) cannot change the session.

**`POST /resize?width=&height=`** is called for `POST /api/sessions/{id}/resize`. It restarts every viewer's encoder.

**`POST /identity`** sets what a running page sees: `{timezone, locale, theme}`. Any of them can be empty to go back to Chromium's default. The streamer applies `Emulation.setUserAgentOverride` (with the locale's `Accept-Language`), `Emulation.setTimezoneOverride`, `Emulation.setLocaleOverride` and `Emulation.setEmulatedMedia` (`prefers-color-scheme` for `theme`, `light` or `dark`) to every open tab and to every tab opened later, and returns `{"timezone","locale","theme","targets"}`. The backend calls it after taking a warm container and before the first page load, because the container's environment is only read at startup. It returns `400` for an invalid value, `502` when CDP rejects the change, and `503` while the identity connection is down.

**`POST /fill`** sets form fields for the MCP tool `fill_form`: `{"fields":[{"ref","value"}]}`. Text, checkboxes and radio buttons go through real input; selects and date-like fields are set by script. **`POST /hover`** and **`POST /click`** take `{"ref"}` or `{"x","y"}`. All three, and `POST /key`, answer with `{"changed","appeared","opened","blocked","events"}`, where `events` lists script dialogs and downloads. **`POST /secret`** (`{"ref","value","sites"}`) fills a named secret into a password field, only when the page is on one of the sites over https and the sandbox checks certificates; it answers `ok` and never the value. **`GET /text`** returns the page's readable text (`whole`, `find`, `offset`, `limit`).

**`GET /limits`** changes nothing: it returns `{"strict_certs","allowed_sites"}`, the restricted-mode limits the container was started with. The backend reads it before it reports a restricted session as running and refuses the session when they differ from the request, which is how an image too old to enforce them is caught.

**`POST /seed`** is called for `POST /api/sessions/{id}/seed`. It takes a JSON body with `cookies`, `headers`, `storage` and `reload` and applies it to the running page over CDP.

- Cookies are set through a short-lived browser-level connection (`Storage.setCookies`). They apply to the whole cookie jar, so tabs opened later get them too.
- Headers and storage are set on the page. For headers, the streamer turns on the `Network` domain for that page when needed, because Chromium only applies extra headers through it.
- It returns `200` with counts, `400` for an invalid body (including `__Host-` and `__Secure-` cookie names and duplicate header names), `409` when a storage entry is for a different origin than the page, and `503` while CDP is disconnected, including when it disconnects during the call.
- Every response has `Cache-Control: no-store`. The viewer's input messages are not affected.

### `stream_error` (server → client)

The last message on the socket when the streamer could not start an encoder for this viewer at all, for example because ffmpeg is missing from the image, a process or memory limit was hit, or the container has no free slots:

```json
{ "type": "stream_error", "reason": "encoder_error", "retryable": true }
```

This is not a `stream_reset`. No `stream_init` follows, no video arrives on this socket, and the streamer closes it straight away with close code `4001`. The difference matters: a client that waits for a `stream_init` after every reset would wait forever, and a plain TCP close looks the same as a network drop.

What to do: stop decoding, show an error, and reconnect the socket with increasing delays (a few attempts, seconds apart, never in a tight loop). `retryable: true` means the encoder failed, not the session, so reconnecting can work once the problem clears. If every attempt fails, the session cannot be used and needs to be replaced.

The relay copies messages but not close frames, so behind the relay the close code is lost. Check for `stream_error`, not the close code. A connection that fails with HTTP `502` means the container cannot be reached; handle it the same way as a dropped socket, and stop once the session's status is no longer `running`.

### `metrics` (server → client)

Sent regularly with the state of capture, encoding and the renderer. The built-in debug overlay shows it; your own client can ignore it. Useful fields when the picture is frozen: `changes_per_sec`, `damaged_pct`, `capture_empty_window`, `capture_fallback`, `renderer_stalled`, `cdp_probe_fail_streak`.

Three counters show what this viewer could not use. They are counted per viewer, so a rising counter points at that viewer, not at the encoder:

| Field | Meaning | What it tells you |
| :--- | :--- | :--- |
| `drop_overflow` | Packets dropped because this viewer's queue was full. | The viewer, or the connection to it, is too slow to keep up. Nothing can be decoded until the next keyframe. |
| `drop_awaiting_key` | Packets dropped because the viewer had no picture yet and they depended on frames it never received (right after joining, or after a resync). | Normal for the first second or so after joining, and stops when the first keyframe arrives. If it keeps rising, no keyframe is arriving. |
| `dropped` | `drop_overflow + drop_awaiting_key`. | The total, kept for older clients that only read one number. |

If `dropped` rises while `encode_fps` looks normal, this viewer is falling behind. Check which counter moved before blaming the network: `drop_awaiting_key` on a viewer that just joined is normal, while `drop_overflow` on a long-running one points at the connection. Older streamers do not send these fields, so clients must handle them being missing. New fields may be added; ignore the ones you do not know.

### Packet sequence and loss

Each binary packet has a `seq` number (uint32 LE at header offset 2) that starts at 0 for every encoder run. The connection is TCP, so a gap is not network loss: it means the streamer dropped packets for this viewer, and nothing can be decoded until the next keyframe.

The client counts `seq > last + 1` as missing packets, treats a lower or repeated `seq` as a new encoder run (start counting again, count nothing), and ignores the sequence across `stream_init` and `stream_reset`. One or two missing packets fix themselves with the next frame and are not worth a restart. A burst of 5 missing packets is: the viewer then sends `request_keyframe` (once per burst, within its normal keyframe limit), the same as after a decode error.

### Client → server (video socket)

| Message | Effect |
| :--- | :--- |
| `{"type":"ping","ts":…}` | Answered with `{"type":"pong","ts":…}` to measure round-trip time. `ts` is returned unchanged. |
| `{"type":"set_bitrate","kbps":N}` | Move this viewer to an encoder at `N` kbps (no higher than `base_bitrate`). Other viewers stay where they are; the old encoder stops when its last viewer leaves. If two encoders are already running, the viewer may get a different level: the most expensive running encoder at or below `N`, or else the cheapest one. The viewer learns the real level from the following `stream_init` and metrics (`bitrate_kbps` and the video `width` and `height`), not from its own request. |
| `{"type":"request_keyframe"}` | Restart the current encoder so a new or broken decoder gets a keyframe. Limited per connection: before the viewer has a picture, it can retry three times, at least 5 seconds apart (shared across the session). After it has a picture, it can force one restart every 30 seconds, four times per connection. Refused requests are ignored without a reply. Every viewer of that encoder gets reset with it. |

The relay forwards `ping` and `request_keyframe` even on view-only sockets. Mouse and keyboard events belong on `channel=input` with `host=1`. A view-only connection can send one `request_keyframe` every 30 seconds; the relay drops and logs the rest, because each request also restarts the owner's stream. `ping` is not limited.

## Adaptive quality

The viewer measures round-trip time (`ping` / `pong`), incoming bytes and decoding health, then sends `set_bitrate`. The streamer does not choose the level itself. It starts an encoder at the requested bitrate (and may lower the video size along with it), within the two-encoder limit above.

If the viewer ends up on a different level than it asked for, the `stream_reset` / `stream_init` pair and every metrics message say which one it got, so the viewer's `targetKbps` always matches the real encoder. A viewer alone in a session always gets exactly the level it asked for, because the encoder it leaves is its own and is stopped as part of the change.

Pointer coordinates stay in `capture_width` × `capture_height` even when the video is smaller, so clicks stay accurate when quality drops. When a session is created without a bitrate, defaults based on the resolution are used. See [Configuration](configuration.md) for `session.resolution` and bitrate settings.

## Input that matches the picture

Offscreen Chromium has no system cursor and no window to click on. isola controls the page the way a debugger does: CDP `Input.*` events sent to the part of the page that drew the pixels.

- **Cross-origin iframes.** A click sent to the page stops at the parent `<iframe>`. The child frame (an embedded player or an ad, for example) is drawn, but does not receive clicks that way. When the pointer is over a cross-origin iframe, isola converts the position to that frame's coordinates and sends the event to the iframe directly. The browser's own hit test finds the frame, also inside same-origin frames and closed shadow roots, and its frame id picks the target in `/json/list`. The address is not enough: a captcha's checkbox and its hidden challenge can be the same page.
- **Tabs.** The Electron runner manages tabs (`tab_new`, `tab_switch`, `tab_close`, `tab_back`) on `/run/isola/ctrl.sock`. The streamer forwards these commands and points CDP at the active tab. It finds that tab by the CDP target id the runner reports, so a new tab is followed before it has a URL; agent calls (`/snapshot`, `/click`, `/text` and the like) wait up to 2.5 s for it and answer `503` rather than act on another tab. Capture follows every tab, so each network and console entry records which tab it came from. For capture, a CDP target is matched to a tab by URL (exact match first, then prefix, with the title deciding ties); an unmatched target is assigned to the active tab. Traffic recorded before the runner reports its tabs (the first page load) is assigned to the active tab once it does, and sent again so viewers can correct it. Console lines have an id from the streamer, so a line that is sent again replaces the earlier copy instead of appearing twice.
- **Cursor.** The viewer shows an arrow, text cursor or hand based on the page's style under the pointer.
- **Clipboard.** Copying or cutting in the sandbox is read through CDP and sent to your machine. Pasting goes the other way.

## Keeping the picture live

A remote browser can fail in ways a webcam cannot: the renderer freezes, painting returns empty images, or a heavy page stops changing while the encoder still works. isola handles these cases:

- **Empty captures** are tracked over a rolling time window. Once painting works again, the window is cleared even if no new empty captures arrive, so the viewer's warning does not stay on.
- **Blank frames during navigation.** When you navigate, the browser first paints a blank page. This can be an empty image, a surface of one colour, or a blank area painted over part of the previous page, which would show a half-white frame no real browser displays. All three are held back until the new page has drawn its first content (Chromium's first contentful paint, see `first_paint.js`), so the viewer keeps showing the last real picture. After that a nearly empty frame is what the page looks like and is shown at once. A page that never draws anything appears when it has loaded and `BLANK_HOLD_MS` has passed.
- **Frozen renderer.** Detected early from CDP probe timeouts, and confirmed by the runner's capture check. The runner can replace the renderer and reload, and the UI can say why the picture froze instead of only showing a low frame rate.
- **`metrics`** exposes all of these signals so your own client can do the same.

If frames keep arriving but the page never changes, the page has stopped changing; the stream is fine.

## Frame rate

A session has two frame rates:

- **Capture rate:** `ISOLA_FPS` (default 25). The streamer encodes at this rate and reports it as `capture_fps` in `metrics`.
- **Compositor rate:** how often the runner's offscreen tab is actually drawn. Only the active tab of a connected viewer is drawn at the capture rate. Every other tab, and every tab while no viewer is connected, is drawn at `BACKGROUND_FPS` (1). Drawing pages nobody watches at 25 fps would waste CPU on frames that are never encoded.

The streamer tells the runner about viewers with `{"cmd":"capture","on":true|false}` on `/run/isola/ctrl.sock`. Two rules keep the rates in step:

- A `capture` command with the same value as the runner's current state must still be applied. The streamer re-sends the current state every time its control socket reconnects. Before version 1.5.3 the runner ignored it, which could leave a session at 1–2 fps while every metric said `activity_mode: active`, so scrolling and typing looked frozen.
- While a viewer is connected, the runner re-applies the active tab's rate every 5 seconds, so a rate lost in some other way (a late resize, a reconnected tab) fixes itself.

When a viewer looks frozen, measure the compositor rate rather than the frame counter: count `requestAnimationFrame` calls over one second inside the page. With a viewer connected it should match `capture_fps`. With no viewer connected, 1–2 fps is expected.

[`browsers/isola-streamer/fps_e2e_test.go`](../browsers/isola-streamer/fps_e2e_test.go) tests this end to end. It starts the sandbox image against a real site (`https://github.com/` by default), connects a real viewer, and checks the rate on connect, reconnect, capture re-send, live resize and disconnect:

```bash
ISOLA_FPS_E2E=1 go test -run TestViewerFrameRateOnRealSite -v ./browsers/isola-streamer
```

## Building your own viewer

1. Call `POST /api/sessions` and keep `id` and `session_token`.
2. Open `channel=isola`, adding `mode=webcodecs` if `VideoDecoder` exists.
3. Wait for `stream_init` and configure the decoder from `codec`, `width` and `height`.
4. Decode `0x02` (or `0x01`) packets. Convert clicks using `capture_width` and `capture_height`.
5. Open `channel=input&host=1` for JSON input. Do not send input on the video socket; the streamer accepts some input there as a fallback, but it waits behind video.
6. On `stream_reset`, close the decoder and wait for the next `stream_init`. If `stream_error` arrives instead, no `stream_init` will follow and the socket is closing. Show the error and reconnect with increasing delays (see above).
7. If the decoder fails, send `request_keyframe` instead of reconnecting the session.
8. Close the socket when you are done. The streamer removes the viewer whether or not the close completed cleanly, and stops the encoder once its last viewer is gone. A socket abandoned without closing keeps a dead viewer around until the server's 10-second write timeout, so always close it.

The connection is only accepted with a browser `Origin` that matches the request's host (localhost origins only when the request is local). A client outside a browser that sends no `Origin` is refused; see [Security](security.md).

## Related code

| Piece | Where |
| :--- | :--- |
| Packet format | [`browsers/isola-streamer/protocol.go`](../browsers/isola-streamer/protocol.go) |
| Encoder sharing | [`browsers/isola-streamer/stream_hub.go`](../browsers/isola-streamer/stream_hub.go) |
| H.264 and hardware detection | [`browsers/isola-streamer/encoder.go`](../browsers/isola-streamer/encoder.go) |
| Viewer connection loop | [`browsers/isola-streamer/ws.go`](../browsers/isola-streamer/ws.go) |
| Pointer routing into iframes | [`browsers/isola-streamer/iframe_input.go`](../browsers/isola-streamer/iframe_input.go) |
| Capture socket (`ISOL`) | [`browsers/electron-runner/src/isol_protocol.js`](../browsers/electron-runner/src/isol_protocol.js) |
| Browser client | [`frontend/src/hooks/useIsolaStream.ts`](../frontend/src/hooks/useIsolaStream.ts) |
| Relay | [`backend/pkg/wsproxy/`](../backend/pkg/wsproxy/) |
