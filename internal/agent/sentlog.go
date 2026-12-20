package agent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Transparency: what the agent sends, kept where the person can read it.
//
//   - sent.jsonl in the config folder holds the last sentLogKeep request
//     bodies, exactly as sent, one JSON line each with when, where and how
//     it went. `branchwall-agent log` prints it.
//   - BRANCHWALL_AGENT_ECHO=1 (or "stderr") also writes every body to
//     stderr as it is sent; any other value is a file to append them to.
//     The sender usually runs detached with no stderr, so for hooks the
//     file form is the useful one.

const (
	sentLogFile = "sent.jsonl"
	sentLogKeep = 20
)

// sentEntry is one line of sent.jsonl.
type sentEntry struct {
	At     time.Time       `json:"at"`
	Server string          `json:"server"`
	Events int             `json:"events"`
	Result string          `json:"result"` // "ok", "offline: …", "rejected: …", "token rejected: …"
	Body   json.RawMessage `json:"body"`   // the request body, byte for byte
}

func resultText(res postResult, msg string) string {
	switch res {
	case postOK:
		return "ok"
	case postBadData:
		return "rejected: " + msg
	case postUnauthorized:
		return "token rejected: " + msg
	}
	return "offline: " + msg
}

// recordSent appends a batch to sent.jsonl, keeping the newest
// sentLogKeep. It runs in the sender, which holds the flush lock, so there
// is one writer at a time. Errors are ignored: the log must never stop a send.
func recordSent(dir, server string, body []byte, n int, res postResult, msg string) {
	line, err := json.Marshal(sentEntry{At: time.Now().UTC(), Server: server, Events: n, Result: resultText(res, msg), Body: body})
	if err != nil {
		return
	}
	path := filepath.Join(dir, sentLogFile)
	lines := readLines(path)
	lines = append(lines, line)
	if len(lines) > sentLogKeep {
		lines = lines[len(lines)-sentLogKeep:]
	}
	_ = writeFileAtomicNoSync(path, append(bytes.Join(lines, []byte("\n")), '\n'), 0o600)
}

func readLines(path string) [][]byte {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out [][]byte
	for _, l := range bytes.Split(b, []byte("\n")) {
		if len(bytes.TrimSpace(l)) > 0 {
			out = append(out, l)
		}
	}
	return out
}

// echoBatch writes a request body where BRANCHWALL_AGENT_ECHO says.
func echoBatch(body []byte) {
	v := os.Getenv("BRANCHWALL_AGENT_ECHO")
	switch v {
	case "", "0", "off", "false":
		return
	case "1", "stderr", "on", "true":
		fmt.Fprintf(os.Stderr, "branchwall-agent: sending %s\n", body)
		return
	}
	f, err := os.OpenFile(v, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format(time.RFC3339), body)
}

// cmdLog prints the sent log: `log [-n N] [--json] [--queue]`.
func cmdLog(args []string, stdout, stderr io.Writer) int {
	f, err := parseFlags(args, []string{"n"}, []string{"json", "queue"})
	if err != nil || len(f.positional) > 0 {
		fmt.Fprintln(stderr, "usage: branchwall-agent log [-n <batches>] [--json] [--queue]")
		return 2
	}
	n := sentLogKeep
	if v, ok := f.values["n"]; ok {
		if n, err = strconv.Atoi(v); err != nil || n < 1 {
			fmt.Fprintln(stderr, "-n needs a positive number")
			return 2
		}
	}
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if f.bools["queue"] {
		qs := readQueueLocked(dir)
		if len(qs) == 0 {
			fmt.Fprintln(stdout, "The queue is empty: nothing is waiting to be sent.")
			return 0
		}
		fmt.Fprintf(stdout, "%d events waiting to be sent, oldest first, exactly as they will be sent:\n", len(qs))
		for _, q := range qs {
			b, _ := json.Marshal(q.E)
			fmt.Fprintf(stdout, "%s\n", b)
		}
		return 0
	}
	lines := readLines(filepath.Join(dir, sentLogFile))
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	if f.bools["json"] {
		for _, l := range lines {
			fmt.Fprintf(stdout, "%s\n", l)
		}
		return 0
	}
	if len(lines) == 0 {
		fmt.Fprintln(stdout, "Nothing sent yet (or the log was cleared by leave).")
	} else {
		fmt.Fprintf(stdout, "The last %d requests this machine sent, oldest first. Each body is exactly what went over the network.\n", len(lines))
	}
	w := bufio.NewWriter(stdout)
	for _, l := range lines {
		var e sentEntry
		if json.Unmarshal(l, &e) != nil {
			continue
		}
		fmt.Fprintf(w, "\n%s  POST %s/api/v1/events  %d events  %s\n", e.At.Local().Format("2006-01-02 15:04:05"), e.Server, e.Events, e.Result)
		var pretty bytes.Buffer
		if json.Indent(&pretty, e.Body, "  ", "  ") == nil {
			fmt.Fprintf(w, "  %s\n", pretty.Bytes())
		} else {
			fmt.Fprintf(w, "  %s\n", e.Body)
		}
	}
	w.Flush()
	if q := QueueLen(dir); q > 0 {
		fmt.Fprintf(stdout, "\n%d events are waiting in the queue (branchwall-agent log --queue shows them).\n", q)
	}
	fmt.Fprintln(stdout, "\nEvery request also carries the headers Authorization (your token), User-Agent, X-Branchwall-Agent (version, and platform unless os is off) and X-Branchwall-Agent-Build (official or self-built, and the commit).")
	return 0
}
