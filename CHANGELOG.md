# fastvideo SRT Receiver changelog

## 1.0.17 · 29 December 2026

- Use a phone as a tally light without installing an app. Receiver connects directly to the tally server over outbound TCP port 443.
- An ETH box can drive tally displays at the venue without a PC. Close FastVideo Tally and choose **Take over from FastVideo Tally** to import your boxes and phone code.
- Choose **Digital inputs** to use contacts on an ETH box connected by USB to the Receiver PC.
- Switch phone and ETH box tally on or off independently of tally to Sender.

## 1.0.16 · 27 December 2026

This Windows release adds update notifications and fixes issues found during macOS testing.

- Receiver checks for updates at startup and daily. Choose **Install** to download and verify the installer. You can turn off the startup prompt under **Updates**.
- Windows stays awake while Receiver is running. The display can still turn off.
- The return output is now labelled **Return to Sender**. Its help explains how to route it through a free Bridge channel.
- Error counters reset after a minute without new errors. Details remain in the log.

## 1.0.14 · 26 December 2026

- Fixed a blank window on startup. You can now reopen the window without interrupting active streams, even if the interface needs to restart.
- Fixed audio drift and stream interruptions caused by jumps in the source clock.
- General setup now opens each control in its own window. Tally, talkback and remote control can be switched on individually.

## 1.0.11 · 25 December 2026

- Use **Control room** to send tally signals to the venue and control up to four PTZ cameras via VISCA over IP.
- Talk to the crew over USB audio devices. Stream Deck and Companion can also control Receiver.
- The return feed now reconnects automatically if its NDI or OMT source drops out.

Manuals · [Tally](https://fastvideo.ch/srt-tally.html) · [Talkback](https://fastvideo.ch/srt-talkback.html) · [PTZ](https://fastvideo.ch/srt-ptz.html)

## 0.2.14 · 22 December 2026

- Start and Stop respond immediately, even while a tile is connecting.
- You can change the return feed settings without restarting the input.
- If the other end repeatedly closes the connection as soon as it opens, the tile now warns you. This can happen when another device is already sending with the same Stream ID. The sender now retries at most twice per second, down from up to seven times per second.
- With **On request** selected, the sending tile warns you if the receiver never requests a keyframe. For vMix or OBS, select **Key picture every 2 s**.
- The log now explains why each tile failed to connect.

### Also included from 0.2.13

- The app now detects when video processing stalls and restarts it automatically, usually within 6 to 10 seconds. Previously, the stream could freeze while the tile still looked normal.
- After a graphics driver reset, the app resumes using the GPU. Previously, outgoing streams switched to CPU encoding until you restarted the app, and incoming video could stay black.
- The app now keeps a backup of your settings before each change. If a power outage or another issue corrupts the settings file, the app loads the backup at startup and lets you know.
- If the app crashes, it records the cause in the log the next time you start it.

## 0.2.12 · 13 December 2026

- In single-port listener mode (Mux), each tile now uses its own SRT latency. Previously, the value in **SRT setup** applied to every tile. On the first launch after the update, existing Mux tiles inherit that value to preserve your current settings.
- While connected, each tile shows the negotiated SRT latency. If the other end requires a higher latency, the tile also shows your configured value in parentheses.

## 0.2.11 · 13 December 2026

- The return feed now sends each video frame immediately, without waiting for audio, and includes the frame length so the receiver can process it without waiting for the next frame. This reduced latency by about 55 ms in testing.
- Audio and video now arrive in sync. Previously, audio could lag behind video by up to 30 ms.
- To reduce latency on incoming streams, update the Sender to version 0.2.11 or later as well.

## 0.2.10 · 6 December 2026

- Improved error handling.

## 0.2.9 · 4 December 2026

- Added license information to the main screen
- Corrected the NDI output level. Audio was 20 dB too loud.
- Each receive tile shows meters for all incoming audio channels and outlines the channels selected for output. Under **Audio to the output**, choose all channels, one stereo pair (1–8), or one mono channel (1–16) routed to both left and right.
- The return-feed send tile can use an NDI source such as a vMix output. Opening the settings window refreshes the source list.
- Each receive tile can publish a named output using either OMT or NDI. NDI compresses each frame on the CPU. For 4K, we recommend using a single NDI channel.
- Install the NDI Runtime or [NDI Tools](https://ndi.video/tools/) to use NDI. If the runtime is missing, the source list shows “NDI runtime missing”. Other inputs and outputs remain available.
- The receiver skips fewer frames under load. Two threads retrieve frames from the GPU and send them to the output in parallel, reusing frame buffers. On an Arc B580, the old output path took about 9 ms per frame. The two parallel stages took 2.7 ms and 3.7 ms respectively.
- Progressive OMT output uses the decoder’s NV12 frames directly. Interlaced video and SDI output still use format conversion.
- Windows now schedules the video threads as playback tasks so they receive more consistent CPU time when vMix is running.

## 0.2.2 · 4 December 2026 (internal build)

- The Receiver adopted the Sender’s version numbers, moving from 0.1.22 to 0.2.2.
- The upper-right corner now shows the SRT library version,  libsrt 1.5.7 
- Closing the application window now shuts down the SRT library cleanly.
- The Sender, Receiver and Bridge now share the same SRT integration code.

## 0.1.22 · 3 December 2026

- SRT transport moved from gosrt to Haivision libsrt 1.5.7. The installer includes the MPL-2.0-licensed `srt.dll` with mbedTLS for encryption.
- Fixed silent packet drops on large 4K frames that caused gaps in the stream and repeated keyframe requests. A 4K50 test at 50 Mbit/s sustained 50 fps with zero losses.
- This version retains caller mode, single-port and separate-port listener modes, passphrase support and the return feed.
