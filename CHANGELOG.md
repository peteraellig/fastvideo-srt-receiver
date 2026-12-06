# fastvideo SRT Receiver changelog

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
