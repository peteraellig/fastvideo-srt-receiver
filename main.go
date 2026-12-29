// FastVideo Receiver: receives up to four SRT streams as callers (decoded to SDI, OMT or preview only) and
// sends one SDI input back as an SRT caller - the counterpart of FastVideo Streamer. Go controls; one C++ media
// process (the same streamer-media.exe) per receiver and per used input.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var version = "dev"

func main() {
	headless := flag.Bool("headless", false, "run without the window (interface in a browser)")
	defCfg, defLog := dataPaths()
	cfgPath := flag.String("config", defCfg, "configuration file")
	logPath := flag.String("log", defLog, "log file; \"-\" writes to the console")
	flag.StringVar(&builtinLink, "tally-link", builtinLink, "link of another tally server, for tests")
	flag.Parse()
	if b, err := os.ReadFile(filepath.Join(exeDir(), "VERSION")); err == nil && version == "dev" {
		version = strings.TrimSpace(string(b))
	}

	if *logPath != "-" {
		// size, repeats and age of the log stay within limits (logfile.go)
		if lf, err := openLogFile(*logPath); err == nil {
			log.SetOutput(lf)
			defer lf.Close()
		}
	}
	log.Printf("FastVideo Receiver %s starting", version)
	initJob()
	noPowerThrottling()
	keepAwake()

	cfg, note, err := loadConfig(*cfgPath)
	if err != nil {
		fatal("The configuration could not be read:\n" + err.Error())
	}
	ln, err := listenWeb(cfg.WebAddr)
	if err != nil {
		fatal(fmt.Sprintf("The interface could not be opened on %s.\nIs FastVideo Receiver running already?\n\n%v", cfg.WebAddr, err))
	}
	keepCrashReport(*logPath) // after the port is taken: a second start must not touch the file of the running one
	if note != "" && !*headless {
		go showError(note) // the program goes on meanwhile
	}
	initPreviewControl()
	setPreviewRate(cfg.PreviewFPS)
	engine := newEngine(cfg, *cfgPath)
	engine.start()
	control := newControlRoom(filepath.Join(filepath.Dir(*cfgPath), "control.json"))
	if a, ok := ln.Addr().(*net.TCPAddr); ok {
		control.remote.webPort = a.Port
	}
	talk := newTalkRoom(filepath.Join(filepath.Dir(*cfgPath), "talkback.json"), control.config().Link, control.events)
	cams := newCameraRoom(filepath.Join(filepath.Dir(*cfgPath), "cameras.json"), control.config().Link, control.events)
	control.onLink = func(link string) { talk.setLink(link); cams.setLink(link) }
	control.remote.talk = talk.eng // before the remote control starts
	control.start()
	talk.start()
	cams.start()
	go func() {
		if err := http.Serve(ln, newWebServer(engine, control, talk, cams)); err != nil {
			log.Printf("web server stopped: %v", err)
		}
	}()
	url := "http://" + ln.Addr().String() + "/"
	log.Printf("interface on %s", url)
	reopen.start(filepath.Dir(*cfgPath))
	updates.start(filepath.Dir(*cfgPath), "receiver", engine.activeCount)
	if *headless {
		select {}
	}
	runWindow(url, engine)
	cams.stop()
	talk.stop()
	control.stop()
	engine.stopAll()
	time.Sleep(200 * time.Millisecond) // let the goodbye packets leave
	srtCleanup()                       // libsrt's threads must not run into the process exit (exit code 127)
	log.Print("window closed, FastVideo Receiver ends")
}

func fatal(msg string) {
	log.Print(msg)
	showError(msg)
	os.Exit(1)
}

// dataPaths: a config.json next to the program keeps everything there (development copy);
// otherwise %APPDATA%\FastVideoReceiver and %LOCALAPPDATA%\FastVideoReceiver.
func dataPaths() (cfg, logf string) {
	dir := exeDir()
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err == nil {
		return filepath.Join(dir, "config.json"), filepath.Join(dir, "fastvideo-receiver.log")
	}
	roam, local := os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA")
	if roam == "" || local == "" {
		return filepath.Join(dir, "config.json"), filepath.Join(dir, "fastvideo-receiver.log")
	}
	cdir, ldir := filepath.Join(roam, "FastVideoReceiver"), filepath.Join(local, "FastVideoReceiver")
	os.MkdirAll(cdir, 0o700)
	os.MkdirAll(ldir, 0o700)
	return filepath.Join(cdir, "config.json"), filepath.Join(ldir, "fastvideo-receiver.log")
}
