# fastvideo SRT receiver 0.1.15

Each receive tile shows a peak meter for every incoming audio channel. Audio meters update with each preview frame. With the preview disabled, they update once per second.

Visit the [fastvideo SRT website](https://fastvideo.ch/srt.html) for an overview of the package.

The fastvideo SRT package includes three Windows applications. The bridge routes streams between the two endpoints. Each application has its own download.

- [fastvideo SRT Sender](https://github.com/peteraellig/fastvideo-srt-sender) sends up to four SDI feeds from the venue and receives one return feed.
- [fastvideo SRT bridge](https://github.com/peteraellig/srt-bridge/releases/latest) connects senders and receivers and lets you route inputs to outputs in the matrix.
- [fastvideo SRT Receiver](https://github.com/peteraellig/fastvideo-srt-receiver) decodes up to four incoming streams and can send one return feed to the venue.

Windows SRT decoder for up to four incoming streams and one outgoing return feed.

Each receive tile can send decoded video and audio to an SDI output or Open Media Transport (OMT), or display the feed in preview. The four tiles run independently. The fifth tile can take an OMT source, an SDI input or a test signal and encode it as an SRT return feed to the camera location.

![Main window of fastvideo SRT receiver](logo/receiver.png)

## Connect your first stream

1. Download the [Windows x64 installer for version 0.1.15](https://github.com/peteraellig/fastvideo-srt-receiver/releases/tag/v0.1.15). Install Microsoft Edge WebView2 Runtime for the application window and Blackmagic Desktop Video if you use SDI.
2. Open **General setup → SRT setup**. Choose **Caller** to connect to a listener such as SRT Bridge. Choose **Listener** to accept connections directly from [fastvideo SRT sender](https://github.com/peteraellig/fastvideo-srt-sender). This setting applies to all five tiles.
3. In caller mode, enter the listener address, port and stream ID. In single-port listener mode, assign a distinct stream ID to each tile and configure the sender with the matching ID. For incoming internet connections, follow the listener setup for UDP forwarding and firewall settings.
4. Select the output on a receive tile and start it. The preview shows **NO SIGNAL** when an active tile loses its picture. To use OMT for the return feed, open the send tile settings and choose a discovered source under **OMT**, or enter its address manually. Select the encoding settings and start the send tile.

The receiver decodes H.264 and H.265 in MPEG-TS. The return feed supports H.264 or H.265 with constant bitrate and up to eight stereo AAC tracks. [In-app help](web/help.html)

## Build from source

On 64-bit Windows, install the Go version listed in [go.mod](go.mod), MSVC with the Windows SDK, and Blackmagic Desktop Video. From the project directory, run these scripts in PowerShell in the order shown.

```powershell
./media/Build-Media.ps1
./build.ps1
```

The executables are written to `bin`. To build the Windows installer, install Inno Setup and run `./installer/build-setup.ps1`.

## Licences and FFmpeg source code

The receiver's own code is available under the [BSD Zero Clause License (0BSD)](LICENSE). The installer includes dynamically linked FFmpeg libraries under LGPLv3. OMT and other bundled components have their own [licence notices](licenses/).

For the 9 November 2026 FFmpeg build, the release includes the [FFmpeg source code](https://github.com/peteraellig/fastvideo-srt-receiver/releases/download/v0.1.15/FFmpeg-a35157abb9-source.zip) and the [BtbN build scripts](https://github.com/peteraellig/fastvideo-srt-receiver/releases/download/v0.1.15/FFmpeg-Builds-c9fe511406-source.zip), including patches and source locations for dependencies. The [build details](third_party/ffmpeg/BUILD.txt) list the configuration and SHA-256 checksums for all five FFmpeg DLLs.

