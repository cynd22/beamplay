// Package kmshost lets a desktop program start `beamplay play --kms` on a
// text VT and get the screen back afterwards (docs/kms.md, "From the
// library").
//
// Two halves talk over one unix socket in $XDG_RUNTIME_DIR/beamplay/:
//
//   - the host (`beamplay kms-host`) runs in a logged-in text VT. For each
//     request it switches to its own VT, runs the player there as its child
//     (the child inherits the terminal, which it reads keys from), relays the
//     child's stderr, and switches back to the VT that was in front before;
//   - the sender (`beamplay kms-send -- PLAY ARGS`) runs in the desktop
//     session in place of `beamplay play`: it copies the child's stderr to its
//     own and exits with the child's exit code, so the library's log and error
//     handling see what they always saw.
//
// Wire format: one JSON object per line, both ways.
//
//	sender → host  {"cmd":"play","args":[…],"cwd":"/abs"}  one per connection, first line
//	               {"cmd":"list","args":[…],"cwd":"/abs"}  run list play on the same VT
//	               {"cmd":"ping"}                         answered with pong, then closed
//	               {"cmd":"stop"}                         SIGTERM the player (SIGKILL after the grace)
//	               {"cmd":"kill"}                         SIGKILL the player now
//	host → sender  {"ev":"started","pid":N}
//	               {"ev":"stderr","line":"…"}             every line of the player's stderr
//	               {"ev":"exit","code":N,"signal":"","error":""}  last line
//	               {"ev":"error","error":"busy: …"}        refused (busy, bad request, VT switch failed)
//	               {"ev":"pong","busy":bool}
//
// The sender closing the connection counts as stop: the library only lets go
// of its child when it has given up on it.
package kmshost

import (
	"os"
	"path/filepath"
	"strconv"
)

// Request is the first line a sender writes.
type Request struct {
	Cmd  string   `json:"cmd"`
	Args []string `json:"args,omitempty"`
	Cwd  string   `json:"cwd,omitempty"`
}

// Event is every line the host writes.
type Event struct {
	Ev     string `json:"ev"`
	Pid    int    `json:"pid,omitempty"`
	Line   string `json:"line,omitempty"`
	Code   int    `json:"code"`
	Signal string `json:"signal,omitempty"`
	Error  string `json:"error,omitempty"`
	Busy   bool   `json:"busy,omitempty"`
}

// Exit codes of kms-send that are not the player's. The player itself exits
// 0 or 1 (or 128+signal when it was killed), so these never collide.
const (
	ExitNoHost   = 69 // EX_UNAVAILABLE: nothing listens on the host socket
	ExitBusy     = 75 // EX_TEMPFAIL: the host is already playing something
	ExitProtocol = 76 // the host refused the request or the connection broke
)

// SocketPath is the host's socket: $XDG_RUNTIME_DIR/beamplay/kms-host.sock,
// next to the control sockets (ui/beamplay_ui/paths.py runtime_dir uses the
// same rule, including the fallback).
func SocketPath() string {
	return filepath.Join(RuntimeDir(), "kms-host.sock")
}

// RuntimeDir is $XDG_RUNTIME_DIR/beamplay, or /tmp/beamplay-UID without one.
func RuntimeDir() string {
	if v := os.Getenv("XDG_RUNTIME_DIR"); v != "" && filepath.IsAbs(v) {
		if st, err := os.Stat(v); err == nil && st.IsDir() {
			return filepath.Join(v, "beamplay")
		}
	}
	return filepath.Join(os.TempDir(), "beamplay-"+strconv.Itoa(os.Getuid()))
}

// The helper always plays a list directly with an explicit start mode.
func validListArgs(args []string) bool {
	if len(args) != 3 && len(args) != 5 {
		return false
	}
	if args[0] != "--resume" && args[0] != "--restart" {
		return false
	}
	if len(args) == 5 && (args[1] != "--timing-log" || !filepath.IsAbs(args[2])) {
		return false
	}
	return args[len(args)-2] == "--file" && filepath.IsAbs(args[len(args)-1])
}
