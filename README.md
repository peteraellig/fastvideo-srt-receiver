# fastvideo SRT Receiver 1.0.11 (up to 4K) — Tally, talkback and PTZ control via VISCA over IP

Windows SRT decoder for up to four feeds and one return stream. Send tally, talk to the crew and control up to four PTZ cameras via VISCA over IP through the Bridge data channel.

[Download version 1.0.11 for Windows](https://github.com/peteraellig/fastvideo-srt-receiver/releases/tag/v1.0.11)

## Data channel setup

Enable **Data channel** in Bridge and use the same data channel link in Sender and Receiver. On the Bridge router, forward TCP for the data channel on the same port number as UDP for SRT. Update the Bridge firewall rule. Sender and Receiver need no inbound port forwarding.

- Open Control room to configure tally and map up to four remote cameras for vMix or a hardware controller.
- Use USB audio devices for two-way talkback. Stream Deck and Companion can also control the Receiver.
- NDI and OMT return inputs now reconnect automatically if a source disappears without disconnecting.

## The fastvideo SRT package

Visit the [fastvideo SRT website](https://fastvideo.ch/srt.html) for an overview of the package.  
The fastvideo SRT package includes three Windows applications. The bridge routes streams between the two endpoints. Each application has its own download.

- [fastvideo SRT Sender](https://github.com/peteraellig/fastvideo-srt-sender) sends up to four SDI, NDI or OMT feeds from the venue and receives one return feed.
- [fastvideo SRT bridge](https://github.com/peteraellig/srt-bridge/releases/latest) connects senders and receivers and routes video and carries tally, talkback and PTZ commands.
- [fastvideo SRT Receiver](https://github.com/peteraellig/fastvideo-srt-receiver) decodes up to four incoming streams and can send one return feed to the venue.

Windows SRT decoder for up to four incoming streams and one outgoing return feed.

Each receive tile can send decoded video and audio to SDI, OMT or NDI, or display the feed in preview. The four tiles run independently. The fifth tile can take an OMT, NDI or SDI input or a test signal and encode it as an SRT return feed to the camera location.

![Main window of fastvideo SRT receiver](logo/receiver.png)

## 4K operation

The sender and receiver now use Haivision libsrt. The previous gosrt transport did not consistently deliver the required picture quality at 4K bitrates. The bridge used in these tests also runs libsrt and includes additional improvements for 4K.  
For 4K productions, we recommend one UHD channel per setup. Set **Video bitrate** to at least **25,000 kbit/s (25 Mbit/s)** per UHD channel and **SRT latency** to **more than 300 ms**.  
Two UHD channels were tested at up to 60p through the full **Sender → Bridge → Receiver** chain, with both return channels running in HD. GPU capacity was the first limit in these tests.

| Test system | Observed performance |
| --- | --- |
| Core i9 X-series with Quadro RTX 4000 | Two UHD channels reached the GPU's limit. An RTX 50-series card may handle more channels. That configuration has yet to be tested. |
| Core i7-12700 with Intel Arc B580 | Four channels ran well. Two simultaneous UHD channels are an estimate for this card and still need verification. |

## Connect your first stream

1. Download the [Windows x64 installer for version 1.0.11](https://github.com/peteraellig/fastvideo-srt-receiver/releases/tag/v1.0.11). Install Microsoft Edge WebView2 Runtime for the application window and Blackmagic Desktop Video if you use SDI.
2. Open **General setup → SRT setup**. Choose **Caller** to connect to a listener such as SRT Bridge. Choose **Listener** to accept connections directly from [fastvideo SRT sender](https://github.com/peteraellig/fastvideo-srt-sender). This setting applies to all five tiles.
3. In caller mode, enter the listener address, port and stream ID. In single-port listener mode, assign a distinct stream ID to each tile and configure the sender with the matching ID. For incoming internet connections, follow the listener setup for UDP forwarding and firewall settings.
4. Select the output on a receive tile and start it. The preview shows **NO SIGNAL** when an active tile loses its picture. To use OMT for the return feed, open the send tile settings and choose a discovered source under **OMT**, or enter its address manually. Select the encoding settings and start the send tile.

The receiver decodes H.264 and H.265 in MPEG-TS. The return feed supports H.264 or H.265 with constant bitrate and up to eight stereo AAC tracks. [In-app help](web/help.html)

NDI input and output require the separately installed NDI Runtime.

## Build from source

On 64-bit Windows, install the Go version listed in [go.mod](go.mod), MSVC with the Windows SDK, and Blackmagic Desktop Video. From the project directory, run these scripts in PowerShell in the order shown.

```powershell
./media/Build-Media.ps1
./build.ps1
```

The executables are written to `bin`. To build the Windows installer, install Inno Setup and run `./installer/build-setup.ps1`.

## Licences and FFmpeg source code

The Windows FFmpeg build bundled with version 1.0.11 is compiled without Fraunhofer FDK AAC.

The receiver's own code is available under the [BSD Zero Clause License (0BSD)](LICENSE). The installer includes dynamically linked FFmpeg libraries under LGPLv3. The bundled [libsrt and mbedTLS licence notices](third_party/srt/) accompany the SRT runtime. OMT and other bundled components have their own [licence notices](licenses/).

For the 9 November 2026 FFmpeg build, the earlier release provides the [FFmpeg source code](https://github.com/peteraellig/fastvideo-srt-receiver/releases/download/v0.1.15/FFmpeg-a35157abb9-source.zip) and the [BtbN build scripts](https://github.com/peteraellig/fastvideo-srt-receiver/releases/download/v0.1.15/FFmpeg-Builds-c9fe511406-source.zip), including patches and source locations for dependencies. The [build details](third_party/ffmpeg/BUILD.txt) list the configuration and SHA-256 checksums for all five FFmpeg DLLs.

