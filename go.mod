module fastvideoreceiver

go 1.27.2

require (
	github.com/coder/websocket v1.8.12
	github.com/jchv/go-webview2 v0.0.0-20260205173254-56598839c808
	github.com/skip2/go-qrcode v0.0.0-20200617195104-da1b6568686e
	golang.org/x/sys v0.49.0
)

require github.com/jchv/go-winloader v0.0.0-20250406163304-c1995be93bd1 // indirect

// local copy with small changes, see third_party/go-webview2/LOCAL-CHANGES.md
replace github.com/jchv/go-webview2 => ./third_party/go-webview2
