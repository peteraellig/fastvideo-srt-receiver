# fastvideo SRT Receiver changelog

## 0.2.8 · 4 December 2026

- Corrected the NDI output level. Audio was 20 dB too loud.
- Each receive tile shows meters for all incoming audio channels and outlines the channels selected for output. Under **Audio to the output**, choose all channels, one stereo pair (1–8), or one mono channel (1–16) routed to both left and right.

## 0.2.7 · 4 December 2026

- The return-feed send tile can use an NDI source such as a vMix output. Opening the settings window refreshes the source list.
- Each receive tile can publish a named output using either OMT or NDI. NDI compresses each frame on the CPU. For 4K, we recommend using a single NDI channel.
- Install the NDI Runtime or [NDI Tools](https://ndi.video/tools/) to use NDI. If the runtime is missing, the source list shows “NDI runtime missing”. Other inputs and outputs remain available.

## 0.2.6 · 4 December 2026

- The receiver skips fewer frames under load. Two threads retrieve frames from the GPU and send them to the output in parallel, reusing frame buffers. On an Arc B580, the old output path took about 9 ms per frame. The two parallel stages took 2.7 ms and 3.7 ms respectively.
- Progressive OMT output uses the decoder’s NV12 frames directly. Interlaced video and SDI output still use format conversion.
- Windows now schedules the video threads as playback tasks so they receive more consistent CPU time when vMix is running.

## 0.2.5 · 4 December 2026

- Receive latency no longer builds up when decoding briefly falls behind. A separate thread retrieves frames from the GPU while the decoder works on the next frame. In a 4K50 throughput test on an Arc B580, the measured peak increased from about 80 to about 400 frames per second.
- If more than 0.3 seconds of buffered stream data accumulates, the Receiver discards the backlog, requests a keyframe from the sender and resumes live playback. The log records `BEHIND`.
- **Decoder: Auto** now prefers Intel QSV over Direct3D 11 because QSV retrieves decoded frames faster on Intel GPUs.
- Removing a frame copy from OMT output saves about 1 ms per 4K frame.

## 0.2.4 · 4 December 2026

- Intel Quick Sync encoding on the return-feed tile now follows the NVIDIA path. Each frame is uploaded once, then converted and encoded on the GPU. On systems with multiple Intel GPUs, the Receiver selects the one with the most dedicated memory, typically an Arc card.
- Above 1080p, Quick Sync processes two frames at a time. In a 4K50 test on an Arc B580, encoding previously took about 25 ms per frame and dropped roughly one frame in four. It now sustained 50 fps with zero dropped frames and at most one additional frame of latency.

## 0.2.3 · 4 December 2026

- The return-feed send tile now offers four **Key pictures** settings: on request, every 2 seconds, every second, or intra refresh. Existing configurations using **Intra refresh · key picture every 10 s** or **Every second · 0.1 s buffer** automatically switch to a keyframe every 2 seconds.
- Help now explains when to use each setting. Choose **On request** for a small setup using only fastvideo receivers. Use a keyframe every 2 seconds for other receivers or when serving many receivers.
- Corrected the help text about keyframe requests. SRT Bridge has forwarded these requests since version 0.6.0.

## 0.2.2 · 4 December 2026 (internal build)

- The Receiver adopted the Sender’s version numbers, moving from 0.1.22 to 0.2.2.
- The upper-right corner now shows the SRT library version, for example `Version 0.2.2 | libsrt 1.5.7 | Peter Aellig`.
- Closing the application window now shuts down the SRT library cleanly.
- The Sender, Receiver and Bridge now share the same SRT integration code.

## 0.1.22 · 3 December 2026

- SRT transport moved from gosrt to Haivision libsrt 1.5.7. The installer includes the MPL-2.0-licensed `srt.dll` with mbedTLS for encryption.
- Fixed silent packet drops on large 4K frames that caused gaps in the stream and repeated keyframe requests. A 4K50 test at 50 Mbit/s sustained 50 fps with zero losses.
- This version retains caller mode, single-port and separate-port listener modes, passphrase support and the return feed.
