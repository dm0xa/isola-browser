# Encoder runtime control

The streamer currently handles two different requests the same way: it stops ffmpeg and starts a new one.

- When a viewer asks for a keyframe (`{"type": "request_keyframe"}`), `streamHub.requestKeyframe` starts a replacement encoder.
- When a viewer changes quality level (`{"type": "set_bitrate"}`), `hub.attach(..., "bitrate_change")` starts an encoder for the new level.

Both work this way because we assumed libx264, running in a live pipe, cannot produce a keyframe (IDR) on demand or switch bitrate. This page records an experiment that tested that assumption: what the two ffmpeg command-line options can and cannot do, what controlling the encoder from inside the streamer would gain, and what a restart costs today.

**Status:** research only. No production code was changed; `stream_hub.go` and `ws.go` are untouched. The measurements come from [`browsers/isola-streamer/encoder_restart_bench_test.go`](../browsers/isola-streamer/encoder_restart_bench_test.go) and from throwaway prototypes kept in `/tmp` (not committed). Commands to reproduce are at the end.

## What a restart costs a viewer

`spawnLocked` returns as soon as `ffmpeg` has started, before its first keyframe exists. Every viewer of that encoder is then moved to the new one: each gets a `stream_reset` message and a new fMP4 init segment (`ftyp`/`moov`), and `streamSub.awaitingKey` drops fragments until the new encoder writes its first keyframe.

So one viewer's request affects every viewer of that encoder. Each has to set up its decoder again and sees a gap in the video lasting from the moment ffmpeg starts until the first keyframe fragment arrives.

The benchmark measures that gap. It does not measure `keyframeRestartGrace = 4 s`, which only exists so a client's recovery timer cannot kill an encoder that has not produced output yet.

## Measured: the restart gap

`ISOLA_ENCODER_BENCH=1 go test -run TestEncoderRestart -v .`, at 720p, 25 fps and 6000 kbps, with the same ffmpeg arguments `startEncoder` uses in production.

| Environment | Samples | min | median | max |
| :--- | ---: | ---: | ---: | ---: |
| Debian bookworm container, ffmpeg 5.1.9 / libavcodec 59.37.100, `--cpus 3` | 16 | 62.1 ms | **68.2 ms** | 163.5 ms |
| macOS dev machine, ffmpeg 9.0.2 / libavcodec 63.1.102, no CPU limit | 12 | 46.5 ms | **49.7 ms** | 90.6 ms |

The `max` is always the first sample, the first time `ffmpeg` runs with a cold disk cache. The other samples are close together: 62–70 ms in the container and 47–55 ms on the dev machine.

Breaking the gap down (`TestEncoderRestartBreakdown`, using raw Annex-B output so a keyframe, NAL type 5, is easy to spot):

| Step | Debian 5.1.9 | macOS 9.0.2 |
| :--- | ---: | ---: |
| Start the process (`fork` and exec) until `startEncoder` returns | 0.22–0.33 ms | 1.5–2.1 ms |
| Process start, argument parsing, filter setup, x264 setup and first keyframe encode (until the first output byte) | 54.8 / 57.4 / 59.7 ms | 41.5 / 45.2 / 60.3 ms |
| First output byte until the keyframe is visible in the pipe | 11–28 µs | 19–67 µs |
| First keyframe visible as an fMP4 fragment (one more frame plus muxing) | 62–70 ms | 47–55 ms |
| Stopping the encoder (`kill` and wait) | 2.4–3.3 ms | 1.6–5.3 ms |
| Size of the first keyframe fragment | 60,508 B | 59,512 B |

Two conclusions:

- Starting the process is the slow part, not encoding. As soon as ffmpeg writes anything, the first frame is already a keyframe.
- A viewer can only use the keyframe once it is in an fMP4 fragment, which happens one frame later, because `-frag_duration 20 ms` only closes the fragment when the next frame arrives.

## Options compared

| Option | Change bitrate while running? | Force a keyframe while running? | New dependency | Result on 5.1.9 | Result on 9.0.2 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `zmq` / `azmq` filter | **no** | **no** | libzmq (already in the Debian build) | Filters exist. Tested through `sendcmd`, which uses the same `avfilter_graph_send_command` call: `Function not implemented` | Filter not built into the dev machine's ffmpeg; tested through `sendcmd` |
| `sendcmd` filter | **no** | **no** | none (built in) | `Command reply ... ret:Function not implemented` | same |
| `-force_key_frames` | n/a | only at times fixed at startup | none | Keyframe exactly where the expression says; `f=<file>` is rejected | same |
| Encoding inside the streamer with libavcodec / libx264 (cgo) | **yes**, byte rate changed 3.8–5.8× | **yes**, 3.0–4.3 ms at 720p | cgo, `libavcodec-dev` and `libx264-dev`, `CGO_ENABLED=1` | 3.5–4.3 ms per forced keyframe, 4.4–5.8× byte rate change (libavcodec 59.37.100) | 3.0–3.8 ms per forced keyframe, 3.8–4.1× (libavcodec 63.1.102) |
| Keep restarting (current behaviour) | new process per level | new process per request | none | 68.2 ms median gap | 49.7 ms median gap |

## 1. Changing bitrate through ffmpeg's command channel: not possible

ffmpeg's only way to receive commands while running is through its filters: the `sendcmd` filter (reads commands from a file) and `zmq` / `azmq` (reads them from a ZeroMQ socket). Both end up calling `avfilter_graph_send_command`, which can only send a command to a filter, not to the encoder.

Debian's ffmpeg 5.1.9 includes `zmq` and `azmq` (the dev machine's Homebrew build does not), so the channel exists in the image, but there is nothing on the other end to receive the command. A ZeroMQ client connected to the filter in the container but got no reply within 2 seconds. The behaviour below was therefore measured with `sendcmd`, which makes the same call with the same lookup. For a command addressed to the encoder, it returns `ret:Function not implemented` on both 5.1.9 and 9.0.2.

Test setup: the production argument shape (`-f rawvideo -pix_fmt bgra -s 1280x720 -r 25 -i pipe:0`, encoded with libx264 to H.264), with a command sent at 1.0 s telling `libx264` to set `b 1500000`:

| Window (0.5 s) | 0.25 s | 0.75 s | 1.25 s | 1.75 s | 2.25 s | … | total (6 s) |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| without `sendcmd` | 1,163,264 B/s | 729,088 | 794,624 | 729,088 | 851,968 | … | 4,890,425 B |
| `sendcmd` → `libx264 b 1500000` | 1,163,264 B/s | 729,088 | 794,624 | 729,088 | 851,968 | … | 4,890,425 B |

The output is identical to the byte, in every half-second window. The command was read and sent, and had no effect. `-loglevel debug` shows why:

```
[Parsed_sendcmd_0] Processing command #0 target:libx264 command:b arg:1500000
[Parsed_sendcmd_0] Command reply for command #0: ret:Function not implemented
```

The error (`ENOSYS`) comes from `avfilter_graph_send_command` not finding a filter named `libx264`. The same command file pointed at a real filter does work, so the test setup is not at fault: targeting `scale@top w 960` replies `ret:Success`, and the encoder then fails with `Input picture width (1280) is greater than stride (960)` because the frame had already been resized mid-stream.

The encoder's option list confirms it. Looking up the `libx264` options with `av_opt_find2` shows that none of the rate-control options can be changed while running:

| Option | flags | `AV_OPT_FLAG_RUNTIME_PARAM` |
| :--- | :--- | :--- |
| `b` | `0x00000019` | no |
| `maxrate` | `0x00000019` | no |
| `bufsize` | `0x00000019` | no |
| `g` | `0x00000011` | no |
| `preset`, `x264-params` | `0x00000011` | no |

So even a modified ffmpeg that could send commands to the encoder would have nothing to call. libx264's rate control is fixed when `x264_encoder_open` runs, and the ffmpeg command-line tool never calls `x264_encoder_reconfig`. (ffmpeg's library code does call it, see section 3, but only when `avctx->bit_rate` changes, which nothing on the command line can do.)

## 2. Forcing a keyframe while running: not possible

`-force_key_frames` is read by the command-line tool's encode loop, and it only accepts fixed times or an expression over frame numbers. It works: with `expr:eq(n,75)`, a keyframe appeared at 3.009 s instead of at the 2-second GOP boundary, and the next keyframe moved to 5.007 s. But it cannot be changed once the process is running:

```
$ ffmpeg ... -force_key_frames f=/tmp/keytimes.txt -f h264 pipe:1
[vost#0:0/libx264] Invalid keyframe time: f=/tmp/enc-spike/keytimes.txt
Error processing forced keyframes
```

There is no way to pass it through a file, pipe, signal or standard input: ffmpeg only reads raw video, and the command channel (`sendcmd` / `zmq`) only reaches filters. Two more settings in the production arguments rule out the remaining tricks:

- `-sc_threshold 0` with `scenecut=0` turns off keyframes on scene changes (chosen on purpose to save bitrate).
- `-intra-refresh` would make every frame a partial recovery point, not produce a keyframe on request.

## 3. Encoding inside the streamer: both work

Prototype (in `/tmp`, using cgo, not production code): 90 frames of content that cannot be compressed, at 6 Mbps, through `avcodec_send_frame` / `avcodec_receive_packet`, with a keyframe forced at frame 20 and `bit_rate` changed at frame 45. It was built against two library versions, because the image ships the older ffmpeg: libavcodec 63.1.102 with x264 r3222 on the dev machine, and libavcodec 59.37.100 with x264 0.164.3095 in the Debian container.

720p:

| Library | `avcodec_open2` | First keyframe packet | Forced keyframe (encode time) |
| :--- | ---: | ---: | ---: |
| libavcodec 59.37.100, through libavcodec | 1.10 ms | 17.3 ms | 4.25 ms |
| libavcodec 59.37.100, calling `x264_encoder_encode` directly | 0.70 ms | 11.9 ms | 3.54 ms |
| libavcodec 63.1.102, through libavcodec | 0.58–0.78 ms | 6.7 ms | 3.8 ms |
| libavcodec 63.1.102, calling `x264_encoder_encode` directly | 0.41–0.57 ms | 8.6 ms | 3.0 ms |

At 360p: 1.8–2.8 ms per forced keyframe and 6.8–9.4 ms for the first packet. At 1080p: 6.5–7.3 ms and 14.5–20.2 ms. The first packet is slower than a forced keyframe because it includes the encoder's own setup and filling its rate-control buffer.

The forced keyframe really happens. On both versions, packets are marked as keyframes at frames 0, 20 (forced in the middle of a GOP) and 70 (the 50-frame GOP boundary). `x264_encoder_open` takes 0.41–0.70 ms, about a hundred times less than the 57 ms the ffmpeg command-line tool needs to start.

Changing bitrate also works. At 720p, from 6000 to 1500 kbit/s at frame 45:

| Method | Bytes/s before | Bytes/s after (settled) | Ratio |
| :--- | ---: | ---: | ---: |
| libavcodec 59, `avctx->bit_rate` / `rc_max_rate` | 651,950 (26,078 B/frame) | 111,775 (4,471 B/frame) | 5.83× |
| libavcodec 59, `x264_encoder_reconfig` | 639,225 (25,569 B/frame) | 146,500 (5,860 B/frame) | 4.36× |
| libavcodec 63, `avctx->bit_rate` / `rc_max_rate` | 583,525 (23,341 B/frame) | 141,275 (5,651 B/frame) | 4.13× |
| libavcodec 63, `x264_encoder_reconfig` | 600,850 (24,034 B/frame) | 159,025 (6,361 B/frame) | 3.78× |

"After (settled)" is the average over frames 76–88, once the 1-second rate-control buffer has adjusted to the new target. The first two seconds after the change average 2.0–2.9 Mbit/s. `x264_encoder_reconfig` returned 0 every time.

The `avctx->bit_rate` method is supported behaviour, not a trick. In `libavcodec/libx264.c`, `X264_frame` compares `x4->params.rc.i_bitrate` with `ctx->bit_rate / 1000` and calls `x264_encoder_reconfig` when they differ, and does the same for `rc_buffer_size` and `rc_max_rate`. That code has existed since ffmpeg 2.x, which is why versions 59 and 63 behave the same.

**The API calls for this approach:**

```c
// setup, once per run
codec = avcodec_find_encoder_by_name("libx264");     // AV_CODEC_ID_H264
enc   = avcodec_alloc_context3(codec);               // width/height/pix_fmt/time_base/gop_size/bit_rate
av_opt_set(enc->priv_data, "preset", "superfast", 0); // + "tune"/"profile"/"x264-params" as today
avcodec_open2(enc, codec, NULL);

// per frame
avcodec_send_frame(enc, frame);
avcodec_receive_packet(enc, pkt);                     // pkt->flags & AV_PKT_FLAG_KEY

// keyframe request, next frame
frame->pict_type = AV_PICTURE_TYPE_I;
frame->flags    |= AV_FRAME_FLAG_KEY;

// ABR step, immediate
enc->bit_rate     = kbps * 1000;
enc->rc_max_rate  = kbps * 1000;
enc->rc_buffer_size = kbps * 1000;
```

What this does not remove:

- A keyframe still has to be encoded (3.0–3.8 ms at 720p for content that cannot be compressed).
- It still has to wait for the next frame. At 25 fps that can be up to 40 ms away, unless the frame loop sends an extra frame for it, which it already does for keepalives.

The best case is therefore about 4 ms and the worst case one frame interval, compared with 68 ms plus a decoder reset for every viewer today.

The bigger gain is in behaviour: a keyframe request or a quality change would no longer reset every other viewer of the encoder, and `keyframeRestartGrace` and `lateJoinRestartCooldown` would not be needed to prevent restart storms. Only the first quality step down (`100% → 70%`, scale 1.0) changes bitrate alone. The lower levels also change `scale`, which changes the video size and would still need a restart.

## 4. Keep restarting: the cost, and what the alternative would take

The measured cost of a restart is 68 ms of missing video and a decoder reset per event, and restarts are already rate-limited (4-second grace, 5-second cooldown). Encoding inside the streamer would cut that to about 4 ms with no reset, but it would cost:

- **cgo.** The streamer would need `CGO_ENABLED=1`. Today `browsers/browser-node-electron/Dockerfile` builds it with `CGO_ENABLED=0` on `golang:1.26.10-alpine`. With cgo, the build image must use the same C library as the runtime image (`golang:1.26-bookworm`), and the build stage needs `libavcodec-dev`, `libx264-dev` and `pkg-config`. These are only in the build stage, so the shipped image does not get bigger.
- **Dynamic linking.** The binary would no longer be static. It would need `libavcodec.so.59`, `libavutil.so.59` and `libx264.so.164` at runtime. These are already in the image, because `ffmpeg` is installed from apt and brings `libavcodec.so.59.37.100` (12.7 MB) and `libx264.so.164` (1.4 MB), so the image size barely changes. But the build would depend on the architecture. `publish-browser-image.yml` builds `linux/amd64` and `linux/arm64` with buildx on a native runner for each (`ubuntu-24.04`, `ubuntu-24.04-arm`), so cgo would compile natively on both, and the arm64 development packages must be installable from apt on the arm64 runner.
- **A muxer.** `startEncoder` currently lets ffmpeg produce the fMP4 fragments (`-movflags frag_keyframe+empty_moov+default_base_moof -frag_duration 20000`) and convert pixel formats with libavfilter. Doing it in the streamer means either also binding `libavformat` and `libswscale` (more cgo), or writing the fragmenter in Go. The streamer can already read fMP4 (`fmp4_reader.go`) but cannot write it.
- **Crash isolation.** ffmpeg runs as a separate process today, so if the codec crashes, only the encoder dies and the hub starts a new one. Inside the streamer, the same crash would take down the streamer and the session.
- **Licensing.** libx264 is GPLv2 or later. The image already ships GPL ffmpeg, but linking libx264 into the Go binary would change the license of the binary the project distributes (currently MIT, with GPL ffmpeg as a separate tool).

## Recommendation

Keep restarting for now. Treat encoding inside the streamer as a separate, larger project, not a follow-up to this experiment.

Neither command-line option can do the job: a command sent to the encoder returns `ENOSYS` (`Function not implemented`) on ffmpeg 5.1.9 and 9.0.2, no rate-control option can be changed while running, and `-force_key_frames` cannot be changed after start. So the choice is between a 68 ms gap per restart (measured, and already rate-limited by the 4-second grace and 5-second cooldown) and cgo, a new build image, dynamic linking, a new fragmenter, losing crash isolation and a license change.

If resetting every viewer becomes a real problem for users (a restart cannot avoid that), the way forward is encoding inside the streamer with libavcodec:

- `avcodec_send_frame` / `avcodec_receive_packet` for encoding
- `frame->pict_type = AV_PICTURE_TYPE_I` plus `AV_FRAME_FLAG_KEY` to force a keyframe
- `enc->bit_rate`, `rc_max_rate` and `rc_buffer_size` (or `x264_encoder_reconfig` directly) to change quality

With the image's own libavcodec 59, this experiment measured 3.0–4.3 ms per forced keyframe and a 3.8–5.8× change in byte rate at 720p.

## Reproduction

```bash
cd browsers/isola-streamer

# restart gap (fMP4, what a viewer waits for) and the start → first byte → keyframe breakdown
ISOLA_ENCODER_BENCH=1 ISOLA_ENCODER_BENCH_RUNS=16 \
  go test -run TestEncoderRestart -v -count=1 .

# the same test binary with the production image's Debian ffmpeg 5.1
# (colima only mounts $HOME, so keep the binary under your home folder)
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go test -c -o /tmp/bench.test .
docker run --rm --cpus 3 -v /tmp:/t debian:bookworm-slim sh -c \
  'apt-get update -qq && apt-get install -y -qq ffmpeg >/dev/null && \
   ISOLA_ENCODER_BENCH=1 ISOLA_ENCODER_BENCH_RUNS=16 /t/bench.test -test.run TestEncoderRestart -test.v'
```

The prototypes for options 1 and 2 (`/tmp/enc-spike/ff.py`, `exp1_sendcmd.py`, `exp2_idr.py`) feed raw video to ffmpeg with the production argument shape and print bytes per second per window and keyframe times. The option 3 prototype (`/tmp/enc-spike/inproc/main.go`, run with `W=1280 H=720 go run .`) prints `avcodec_open2`, forced keyframe and `x264_encoder_reconfig` timings and the size of each packet. To run it against the image's libavcodec:

```bash
docker run --rm -v /tmp/enc-spike:/t debian:bookworm-slim sh -c \
  'apt-get update -qq && apt-get install -y -qq golang-go libavcodec-dev \
   libavutil-dev libx264-dev pkg-config gcc >/dev/null && \
   cd /t/inproc && CGO_ENABLED=1 W=1280 H=720 go run .'
```

Bookworm's `golang-go` is version 1.19, so the copy run there also changes the `range int` loops (`for i := range n` becomes `for i := 0; i < n; i++`). Everything else is the same.

Both prototypes are throwaway and are not committed.
