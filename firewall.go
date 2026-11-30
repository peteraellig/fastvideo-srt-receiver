package main

// Listener mode needs incoming UDP. The button in General setup writes a small script next to config.json and runs
// it with administrator rights (Windows asks): it replaces the rule of this program with one for the listener
// ports in use. The script stays there, so it can also be run by hand or on another PC.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

const firewallRule = "fastvideo SRT receiver (SRT listener)"

// listenPortsLocked: the UDP ports the listening tiles use, switched on or not.
func (e *Engine) listenPortsLocked() []int {
	seen := map[int]bool{}
	var l []int
	if e.cfg.SrtMode != "listener" {
		return nil
	}
	if e.cfg.ListenPorts == "mux" {
		return []int{e.cfg.ListenPort}
	}
	add := func(port int) {
		if !seen[port] {
			seen[port] = true
			l = append(l, port)
		}
	}
	for _, r := range e.cfg.Receivers {
		add(r.Port)
	}
	for _, t := range e.cfg.Tiles {
		add(t.Port)
	}
	sort.Ints(l)
	return l
}

func joinPorts(l []int) string {
	s := make([]string, len(l))
	for i, p := range l {
		s[i] = fmt.Sprint(p)
	}
	return strings.Join(s, ",")
}

func hiddenCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return cmd
}

// FirewallState is what General setup shows.
type FirewallState struct {
	Ports    []int  `json:"ports"`     // listener ports in the configuration
	Rule     bool   `json:"rule"`      // the rule of this program exists
	Allowed  string `json:"allowed"`   // its ports, as Windows has them
	Missing  bool   `json:"missing"`   // listener ports the rule does not cover
	Script   string `json:"script"`    // where the button's script is
	Checked  int64  `json:"checked"`
}

// readFirewallRule asks Windows (no administrator rights needed) for the ports of the rule.
func readFirewallRule() (bool, string) {
	out, err := hiddenCommand("netsh", "advfirewall", "firewall", "show", "rule", "name="+firewallRule).Output()
	if err != nil {
		return false, ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		// The labels are in the language of Windows ("LocalPort:", "Lokaler Port:"); the port line is the only one
		// with "port" in it whose value is a list of numbers.
		k, v, ok := strings.Cut(line, ":")
		v = strings.TrimSpace(v)
		if ok && strings.Contains(strings.ToLower(k), "port") && v != "" && strings.Trim(v, "0123456789,-") == "" {
			if !strings.Contains(strings.ToLower(k), "remote") && !strings.Contains(strings.ToLower(k), "remot") {
				return true, v
			}
		}
	}
	return true, ""
}

// covered: every listener port is in the rule's list (numbers and ranges a-b).
func covered(ports []int, allowed string) bool {
	for _, p := range ports {
		ok := false
		for _, part := range strings.Split(allowed, ",") {
			var a, b int
			if n, _ := fmt.Sscanf(part, "%d-%d", &a, &b); n == 2 && p >= a && p <= b {
				ok = true
			} else if n == 1 && p == a {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func (e *Engine) firewallScript() string { return filepath.Join(filepath.Dir(e.cfgPath), "firewall-srt-listener.cmd") }

func (e *Engine) firewallState() FirewallState {
	e.mu.Lock()
	ports := e.listenPortsLocked()
	e.mu.Unlock()
	rule, allowed := readFirewallRule()
	return FirewallState{Ports: ports, Rule: rule, Allowed: allowed, Missing: len(ports) > 0 && !(rule && covered(ports, allowed)),
		Script: e.firewallScript(), Checked: time.Now().Unix()}
}

// openFirewall writes the script and runs it elevated; it returns when the script ended or Windows said no.
func (e *Engine) openFirewall() error {
	e.mu.Lock()
	ports := e.listenPortsLocked()
	e.mu.Unlock()
	if len(ports) == 0 {
		return errors.New("the receiver is a caller; choose listener in SRT setup first")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	script := "@echo off\r\n" +
		"rem fastvideo SRT receiver: allows incoming SRT (UDP) for the listener ports. Needs administrator rights.\r\n" +
		"rem Written by the program; the button in General setup runs it.\r\n" +
		fmt.Sprintf("netsh advfirewall firewall delete rule name=\"%s\" >nul 2>nul\r\n", firewallRule) +
		fmt.Sprintf("netsh advfirewall firewall add rule name=\"%s\" dir=in action=allow protocol=UDP localport=%s program=\"%s\" enable=yes profile=any\r\n",
			firewallRule, joinPorts(ports), exe) +
		"exit /b %errorlevel%\r\n"
	path := e.firewallScript()
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		return err
	}
	// Start-Process -Verb RunAs shows the Windows question; "No" ends in an error.
	ps := fmt.Sprintf("try { $p = Start-Process -FilePath $env:ComSpec -ArgumentList '/c \"\"%s\"\"' -Verb RunAs -WindowStyle Hidden -Wait -PassThru; exit $p.ExitCode } catch { exit 1223 }",
		strings.ReplaceAll(path, "'", "''"))
	err = hiddenCommand("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", ps).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if exit.ExitCode() == 1223 {
			return errors.New("Windows did not allow it (administrator rights refused)")
		}
		return fmt.Errorf("the firewall script ended with error %d", exit.ExitCode())
	}
	return err
}
