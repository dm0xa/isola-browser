# Streamer edge cases (stress test results)

How the real streamer binary behaves when viewers connect and disconnect quickly, join while an encoder is being replaced, send too many control messages, stop reading their socket, or request odd resize values. The test script is [`scripts/ab/chaos.mjs`](../scripts/ab/chaos.mjs). It starts one streamer per scenario, feeds it real ISOL frames, and reads the stream the way a real viewer does (raw Annex-B over WebSocket, marker `0x02`).

This file only records results. The script is what counts: run it again and compare `$OUT/chaos-results.json`.

## Reproduce

```bash
# fresh build of HEAD, then the whole suite (~2.5 min on an M-series Mac)
(cd browsers/isola-streamer && go build -o /tmp/isola-streamer .)
node scripts/ab/chaos.mjs --bin /tmp/isola-streamer --out /tmp/chaos

# subsets
node scripts/ab/chaos.mjs --only storm,geometry --bin /tmp/isola-streamer
node scripts/ab/chaos.mjs --only churn --cycles 60 --bin /tmp/isola-streamer
```

The results below are from `dm0xa/transport` at `810c8e8`, on macOS 27.2 arm64 with ffmpeg 9.0.2 and 10 CPUs, encoding 1280x720 at 25 fps, one streamer per scenario, with nothing else running on the machine.

## Summary

|Scenario|Result|Main finding|
|:---|:---|:---|
|`churn` (20 connect/disconnect cycles)|fine|Connect to first keyframe: median 53.3 ms, p95 96.9 ms. 20 of 20 encoders started and cleaned up. File descriptors flat, memory levels off.|
|`restart-attach`|fine|A viewer joining during encoder replacement gets a keyframe as its first packet in 33–36 ms, no other frames first, and shares one encoder.|
|`saturation` (normal 6 Mbps)|fine|A reader stalled for 9.8 s: `dropped=0`, all 321 packets delivered after it resumed.|
|`saturation` (100 Mbps noise)|fine|Same stall: 50 packets dropped, the viewer recovered, a new viewer was unaffected, still one encoder.|
|`storm` (40 keyframe requests)|fine|1 restart, 39 refused, both viewers back to a live keyframe within 50 ms.|
|`abr` (10 quality changes in 25 s)|fine|The viewer on the top level had 0 resets and 0 sequence gaps over 628 packets; never more than 2 encoders.|
|`abr-burst` (40 changes in 142 ms)|fine (fixed)|1 encoder start for 40 changes; the top-level viewer had 0 resets and 0 sequence gaps. Quality changes are now limited to one per second.|
|`slow-reader` (5 s socket pause)|fine|The healthy viewer got 125 packets in 5 s (25 per second), `dropped=0` for both, and the encoder never stalled.|
|`deadline` (13 s stall at 100 Mbps)|fine (fixed)|The write timeout now closes the socket: 0 viewers, 0 encoders and 0 ffmpeg processes within 1.5 s.|
|`zero-frame`|fine|`stream_init` at 51.2 ms with no frames yet; first keyframe 51.2 ms after frames start.|
|`geometry`|fine (fixed)|`/resize?width=1&height=1` returns 400, the session size is unchanged, and the next viewer decodes immediately.|

## Scenarios

### churn: 20 connect/disconnect cycles, new socket each time

Setup: frames are fed at 25 fps from the start. Each cycle opens a new WebSocket, waits for its first keyframe, closes it, and waits for the ffmpeg child process to exit.

```
attach→first-IDR ms   p50 53.3   p95 96.9   max 96.9
first packet is IDR   yes (20/20)
deltas before IDR     0
ffmpeg spawns         20   (exactly one per attach)
reap failures         0 (none of the 20 cycles left a child)
ffmpeg alive after    0
encoder_runs after    0        subscribers after 0
fds 10 → 10    threads 9 → 12    RSS 40.6 MB → 60.9 MB
log: forced_keyframes 0, refused 0, write_errors 0, pump_timeouts 0
```

The memory growth is the Go heap, not a leak. A 60-cycle run (`--cycles 60`: median 52.7 ms, p95 80.4 ms, 60 encoders started, none left behind) levels off at 61 MB from cycle 20 on, with file descriptors flat at 10.

`/debug/pprof/goroutine` is not available, because the binary does not include `net/http/pprof` (`mux.go` registers no `pprof` handler). Goroutine leaks are therefore judged from file descriptors, threads and memory: file descriptors stay flat, and thread count and memory level off early and do not grow with more cycles (the 60-cycle run ends at the same 61 MB and 12 threads).

### restart-attach: joining while the encoder is being replaced

Three rounds. Viewer A connects, gets a keyframe and sends `request_keyframe`. Viewer B connects 15 ms later, while `spawnLocked` is starting the new ffmpeg with the hub lock held (`stream_hub.go:554`). B waits for the lock and joins the new encoder.

```
round   B first bin   B first IDR   first is key   deltas before key   runs/sub   A reset→IDR
0       32.8 ms       32.8 ms       yes            0                   1 / 2      46.2 ms
1       36.3 ms       36.3 ms       yes            0                   1 / 2      48.6 ms
2       35.0 ms       35.0 ms       yes            0                   1 / 2      48.8 ms
spawns 6 (2/round: initial + replacement), forced keyframes 3
```

The order is always correct because `attach` queues `stream_init` (and, for a running encoder, the last keyframe) while holding the hub lock, before anything else can be sent (`stream_hub.go:316-331`). A viewer never receives a frame it cannot decode.

### saturation: dropping packets when a viewer's queue fills

A viewer reads until its first keyframe, then stops reading for 9.8 seconds. A second viewer connects at 9.2 s, while the first viewer's queue is full. Two runs with the same steps but different bitrate and content:

```
                             6 Mbps text      100 Mbps noise
packets produced (seq max)   321              322
packets received             321              272
dropped (server metric)      0                50
seq gaps                     0                50
bytes after resume           4.4 MB           102.9 MB
viewer survived              yes              yes
IDRs after resume            6                5
fresh joiner first packet    1.7 ms (IDR)     1.4 ms (IDR)
fresh joiner in 3 s          72 packets       73 packets
fresh joiner dropped         19               18
encoder runs / subscribers   1 / 2            1 / 2
```

What this shows:

- Packets are dropped per viewer, and dropping never affects the encoder (`push`, `stream_hub.go:99-106`). The second viewer connects at full speed while the first is stuck (about 1.5 ms to a picture). Result: fine.
- At the normal 6 Mbps, the 192-packet queue never fills in 9.8 s. About 4.4 MB of video fits in the loopback socket buffers, so the viewer's writer never needs to drop anything and `dropped` stays 0. `mailboxSize` (`stream_hub.go:48`) is 192 packets, about 7.7 s at 25 fps, but at normal bitrates it is the kernel buffers and the 10-second `SetWriteDeadline` (`ws.go:109`) that limit a stalled viewer. The `deadline` scenario measures which runs out first.
- At 100 Mbps the same stall does fill the queue (50 packets dropped). The client sees 50 sequence gaps and recovers to a live keyframe after it resumes. Recovery works, but it does not happen at normal bitrates over a local connection.
- The 19 drops for the new viewer are the wait for a keyframe, not queue overflow. The new viewer gets the last keyframe straight away (`stream_hub.go:329-331`), but `awaitingKey` stays set, so other frames are dropped (`stream_hub.go:1006-1008`) until the next live keyframe (at most 2 s later). That is fine for the picture, but it means the `dropped` counter alone cannot tell "queue full" apart from "joined between keyframes".
- Feeding frames at 100 fps produced 50–51 packets in 2 s (measured at 6 Mbps; the script skips this check at 100 Mbps because one Node process cannot generate and read that much video at once). `pumpFrames` only takes frames at the encode rate, so a fast producer cannot fill the queue faster. Dropping depends on time, not on how fast frames arrive.

### storm: 40 keyframe requests from two viewers at once

Two viewers share an encoder, and each sends 20 `request_keyframe` messages back to back.

```
forced restarts        1      (first request wins)
refused / ignored      39     (log: 39 × "encoder has not emitted an IDR yet" or "restart cooldown")
ffmpeg spawns          1 during the storm (initial + this replacement = 2 total)
last reset → IDR       49.7 / 49.8 ms (A / B)
encoder_runs after     1
```

Limited by the per-viewer allowance (`stream_hub.go:471-474`) and the 5-second cooldown shared by the session (`stream_hub.go:455`, checked at `stream_hub.go:547`). No thrashing, and both viewers get a keyframe. Result: fine.

### abr: 10 `set_bitrate` changes in 25 s, second viewer on the top level

```
top-rung viewer: resets 0, packets 628, max gap 59.5 ms, seq gaps 0, dropped 0
stepper:         10 resets (all reason=bitrate_change)
ffmpeg spawns:   7  (steps that left the base rung; steps back to base re-attach to the existing run)
encoder runs:    1 or 2 at every sample, never 3; 1 after the last step
```

Only the changing viewer's encoder is replaced. The top-level viewer keeps its encoder and sees no gap beyond the normal 60 ms. Result: fine.

### abr-burst: the same, without slowing down

At the time of the test, `set_bitrate` had no limit or cooldown, unlike `request_keyframe`. The test sent 40 messages switching between the two lower levels as fast as the socket accepted them:

```
steps processed        40 in 142 ms
ffmpeg spawns          40  (301/s over the reset span)
top-rung viewer        resets 0, seq gaps 0, max gap during burst 187.8 ms
                       (146.3 ms growth caused by the burst)
encoder runs after     2 (top rung + the stepper's current rung)
```

Each start only runs `cmd.Start()` while holding the hub lock; ffmpeg sets itself up after the lock is released. So the other viewer lost about 150 ms of video rather than seconds, and the stopped processes were cleaned up (39 `ffmpeg exited` log lines, 0 frame-loop timeouts). But one logged-in viewer could start a new encoder process with every message, indefinitely (`ws.go:182-202` → `hub.attach`), more than a hundred times faster than the about once per second the client's quality controller uses.

Result at the time: a rough edge rather than a bug. The client decides when to change quality by design, but this was the only restart path without a limit. A cooldown or de-duplication on `set_bitrate` (or reusing the keyframe limits) would fix it. (Fixed since; see "Status of the findings".)

### slow-reader: a 5 s socket pause with a healthy second viewer

Two viewers share an encoder. One stops reading its socket for 5 seconds while the page keeps changing.

```
healthy viewer     125 packets during the 5 s (25.0/s), max gap 45.5 ms,
                   0 resets, dropped 0
slow viewer after  all 206 packets delivered after resume (none missing),
                   0 dropped, 5 IDRs, connection alive
encoder            1 run, 1 ffmpeg child throughout
```

5 seconds at 25 fps is 125 packets, fewer than the 192-packet queue, so no drops were expected and none happened. What matters is that the stalled socket did not affect the encoder or the other viewer. Result: fine. See `saturation` for what happens when the queue does fill.

### deadline: past the 10 s socket write timeout

One viewer receives 100 Mbps noise (so the socket buffers fill in well under a second and writing really blocks), stops reading for 13 seconds, then resumes:

```
log                      ws: binary write error: write tcp ...: i/o timeout   (1)
packets in the last 1.5 s after resume   0
closed_by_server         false  (the client never sees a close)
subscribers             1        encoder_runs 1      ffmpeg children 1
after the client closes subscribers 0        encoder_runs 0      ffmpeg 0
```

The timeout fires as designed (`ws.go:109`), but the error handling only stopped the sending goroutine: `writeBinary` failed, `closeDone()` ran, and the goroutine returned (`ws.go:152-156`). Nothing closed the connection or removed the viewer. The handler stayed blocked in `ReadMessage`, which never had a read timeout, so `defer hub.release(sub)` (`ws.go:176`) never ran.

Measured effects:

- The viewer received no more video and was not told why.
- The session kept reporting one viewer and one encoder, and the frame loop kept feeding a queue that could never empty (`/debug/encoder` showed `encoder_runs 1` and one ffmpeg process).
- The encoder was only released when the other side finally closed the TCP connection.

So a client that stalled for 10 seconds (a phone losing signal without a TCP reset, a network outage, a badly written client) left a ghost viewer holding an encoder and an ffmpeg process for as long as TCP kept the half-open socket, and its reconnect added a second viewer on top.

Result: **bug**. The comment on the timeout says a stuck socket "errors out and tears the session down" (`ws.go:104-105`); it did neither. (Fixed since; see "Status of the findings".)

### zero-frame: connecting before any frame exists

A viewer connects before the browser has sent any frames, waits 2.6 seconds, and then frames start.

```
stream_init at          51.2 ms (before any frame exists)
binary packets in 2.6 s 0
first IDR               51.2 ms after the first feed
first packet is IDR     yes
encoder_runs            1, subscribers 1
```

The encoder exists from the moment the viewer connects, `pumpFrames` waits on an empty surface, and the first frame produces a keyframe straight away. Result: fine.

### geometry: resize validation

```
resize 801x601 → 200 "ok", re-keyed, viewer reset reason=resize, IDR 49.4 ms later, /debug 800x600
resize 1x1     → 200 "ok", no re-key, /debug still reports 1280x720 (env fallback)
resize 0x600   → 400
resize 8193x600→ 400
```

The 1x1 request was the bug. Dimensions are rounded down to an even number with `width &^= 1` (`mux.go:92-93`), but that ran after the `width <= 0` check (`mux.go:86`), so 1 was accepted and became 0. `currentWidth` and `currentHeight` were then set to 0 (`mux.go:94-97`), the runner was asked to resize to 0x0 (`mux.go:101-103`; the test has no runner control socket, so `writeCtrlCommand` returns false there, but a real session does send it), and `resizeAll(0,0)` returned without doing anything (`stream_hub.go:611-614`), leaving every encoder at its old size. What happened next, in order:

1. `/debug/encoder` started reporting the fallback size from the environment, `1280x720`, while the live encoder was `800x600`.
2. A viewer that connected afterwards read `width==0` and fell back to `ISOLA_WIDTH/HEIGHT` (`ws.go:69-73`), so it asked for `1280x720` while the browser was still drawing `800x600`. It received `stream_init` and then **no video packets in 3 s**. `pumpFrames` logged "waiting for producer geometry 1280x720 (surface is 800x600)" twice, and `/debug/encoder` showed two encoders and two viewers. That viewer would never get a picture until something else resized the session.
3. Resizing back to `800x600` fixed it: the stuck encoder was moved onto the existing `800x600` one, the viewer got `stream_reset` and `stream_init`, and the next live keyframe arrived 1966 ms later (waiting for the next keyframe, at most 2 s by design).

How serious this was depends on who could trigger it. `POST /api/sessions/{id}/resize` refuses anything under 64 pixels (`backend/pkg/api/handler.go:939-941`), so the public API could not send 1. The streamer's own `/resize` only listens inside the container, but accepts any caller that can reach the port (published by the orchestrator on `127.0.0.1::<ephemeral>`), and the streamer is the component that owns this state, so the check belonged there. `resize_test.go:78` tested 1023x767 → 1022x766 and rejected 0 and 9000, but not 1. One more line in that test would have caught it.

Also seen: `/resize` accepted `GET` and any other method, unlike `/navigate`, which requires `POST`. The handler had no method check, so a local `GET /resize?...` changed the session size. Not changed in this work; see "Left alone on purpose" below.

## Findings not covered by existing tests

1. **Bug: a write timeout left a ghost viewer.** When the 10-second socket write timed out, the sending goroutine stopped, but the connection was not closed and the viewer was not removed (measured: 1 viewer, 1 encoder, ffmpeg still running, 0 packets after resuming, no close seen by the client; only released when the client closed). The encoder kept running for a viewer that could never receive anything. Any client whose socket stopped being read for 10 seconds could trigger it (network outage, phone asleep without a TCP reset). Evidence: `ws.go:109` (timeout), `ws.go:152-156` (error handling), `ws.go:176` (release only when the handler returns). No test covered the timeout.
2. **Bug: `/resize` accepted a size that cannot exist.** 1x1 passed the check, was rounded to 0x0, and left the session in a state where a later viewer waited forever for a size the browser was not drawing (measured: 0 packets in 3 s, two encoders, `waiting for producer geometry` logged). Only reachable from inside the container (the public API refuses anything under 64 pixels), but the streamer owns this state. Missing test: `resize_test.go` never requested a size that rounds to 0.
3. **Rough edge: `set_bitrate` had no limit.** 40 messages started 40 ffmpeg processes in 142 ms (301 per second) and cost the other viewer 146 ms of video, while `request_keyframe` is limited to 4 per 30 s per viewer. No test exercised quality changes under load.
4. **Worth knowing: at normal bitrates the per-viewer queue is not the first limit.** About 4.4 MB of 6 Mbps video fits in the loopback socket buffers, so a 9.8-second stall drops nothing; dropping only starts at around 100 Mbps. `stream_hub_test.go:189` (`TestStreamSubDroppedCountsOverflow`) tests `push` directly, not this end-to-end behaviour.

## What worked, and why the results are trustworthy

- **Connecting and disconnecting:** exactly one encoder per connection, always cleaned up. No leftover processes, file descriptors flat at 10, threads 9 → 12 as the Go runtime grows its pool, and memory levelling off by cycle 20 (and staying there to cycle 60 in the longer run).
- **Joining during a restart:** a new viewer either joins the old encoder and is moved, or waits for the hub lock and joins the new one. Either way `stream_init` comes before any video and the first video packet is a keyframe (0 exceptions in 20 connect cycles and 3 restart rounds).
- **Keyframe limits:** 40 requests at once gave 1 restart and 39 refusals, and both viewers recovered. The per-viewer allowance, the 5-second session cooldown and the retry allowance all behaved as documented.
- **Quality levels:** a change never reset another viewer and never left more than one extra encoder running. Going back to the base level rejoins the existing encoder instead of starting a third.
- **Starting with no frames, and a 5-second stalled reader:** neither affected the encoder or the other viewers.
- **Write timeout, up to the moment it fires:** the timer fires at 10 seconds as designed and the healthy viewer is unaffected. Only the cleanup afterwards was missing (finding 1).

## Left alone on purpose

No production code was changed in this work; only the test script. Things noticed but not changed:

- `/resize` had no HTTP method check (a `GET` could change state), unlike `/navigate`. Fixed on `dm0xa/q-control`.
- `request_keyframe` while `awaitingKey` is set skips the per-connection allowance for up to 3 retries (`stream_hub.go:481-483`). The session-wide cooldown still spaces them out, so it is limited, but the code comment ("budget bounds the total") says more than that branch does.
- `dropped` mixed up "queue full" with "waiting for the first live keyframe", so a viewer that joined late always reported a small count while waiting for its first picture. Split into `drop_overflow` and `drop_awaiting_key` (the total is unchanged) on `dm0xa/q-control`.

## Status of the findings

The three problems above were fixed on `dm0xa/transport` in `87d2bf2`. The scenarios now check for the corrected behaviour, and a full run reports all scenarios as `fine` (see `verdicts` in `chaos-results.json`).

- **Write timeout** (`ws.go`): the sending goroutine closed `done` but not the socket, so the read loop stayed blocked in `ReadMessage` and the deferred `hub.release` never ran. It now closes the connection, which unblocks the read loop and ends the viewer. 1.5 seconds after the timeout the test reports 0 viewers, 0 encoders and no ffmpeg process.
- **Resize size** (`mux.go`): rounding to an even number happened after the range check, so 1x1 became 0x0 and set `currentWidth` and `currentHeight` to 0. A minimum of `minSurfaceDim` (16) is now checked after rounding, and a refused resize leaves the session size exactly as it was.
- **`set_bitrate` storm** (`ws.go`): every accepted change replaced an encoder, and nothing slowed them down, so 40 messages meant 40 ffmpeg starts in 142 ms. Now only one change per `bitrateStepMinInterval` (1 second) is accepted, which is still eight times faster than the quality controller's own 8-second pace. Refused changes get no reply and are logged with a running count.

Two of the three items in "Left alone on purpose" were fixed on `dm0xa/q-control`, which also tightened the error handling when connecting and closing:

- `/resize` now requires `POST` and returns `405` for anything else. This is checked by `TestResizeValidation` and by the `geometry` scenario, which now expects a `GET` to be refused.
- `dropped` is still the total, but is now split into `drop_overflow` and `drop_awaiting_key`, so waiting for a first picture can be told apart from a socket that cannot keep up.

Still open on purpose: the three keyframe retries while waiting for a first picture skip the per-connection allowance (they are still limited by the session-wide cooldown).
