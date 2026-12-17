// Package services finds the web servers workers start (npm run dev, python -m http.server, ...)
// so teammates can reach them through the office (src/server/services.ts): every few seconds, list
// the TCP ports this user's processes listen on, and credit each one to the worker whose terminal
// started it. Servers no worker started (yours, from your own terminal) aren't listed.
package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

const (
	scanEvery = 4 * time.Second
	// goneFor is how long a port that stopped listening still gets a "stopped" page instead of the office.
	goneFor = 24 * time.Hour
)

// noise is listeners that aren't something to review: browsers driven by tests, their helpers.
var noise = regexp.MustCompile(`--remote-debugging-port|--type=(?:renderer|gpu-process|utility|zygote)|crashpad`)

// Owner is a worker, as the scan credits servers to it.
type Owner struct {
	WorkerID string
	Pid      int // its terminal's process, while it runs
	Agent    bool
	Cwd      string // the project, or its own worktree
	Root     string // its floor's checkout
}

type listener struct {
	pid  int
	host string
	port int
}

type proc struct {
	ppid int
	args string
}

type tracked struct {
	info     protocol.ServiceInfo
	http     bool // whether it answered HTTP; only those are published
	probedAt time.Time
	probes   int
	probing  bool
}

// Services is the scan, for every floor at once.
type Services struct {
	owners   func() []Owner
	onChange func([]protocol.ServiceInfo)

	mu        sync.Mutex
	tracked   map[int]*tracked
	gone      map[int]time.Time
	published string
	stop      chan struct{}
	scanning  bool
}

// New scans for the servers owners start; onChange hears the list whenever it changes, outside the lock.
func New(owners func() []Owner, onChange func([]protocol.ServiceInfo)) *Services {
	return &Services{owners: owners, onChange: onChange, tracked: map[int]*tracked{}, gone: map[int]time.Time{}, published: "[]"}
}

// Start scans now and every few seconds.
func (s *Services) Start() {
	s.mu.Lock()
	s.stop = make(chan struct{})
	stop := s.stop
	s.mu.Unlock()
	go func() {
		t := time.NewTicker(scanEvery)
		defer t.Stop()
		for {
			s.Scan()
			select {
			case <-stop:
				return
			case <-t.C:
			}
		}
	}()
}

// Stop stops scanning.
func (s *Services) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
}

// List is the web servers (listeners that answered HTTP), by port.
func (s *Services) List() []protocol.ServiceInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list()
}

func (s *Services) list() []protocol.ServiceInfo {
	out := []protocol.ServiceInfo{}
	for _, t := range s.tracked {
		if t.http {
			out = append(out, t.info)
		}
	}
	slices.SortFunc(out, func(a, b protocol.ServiceInfo) int { return int(a.Port - b.Port) })
	return out
}

// Lookup is the service on this port; gone says one was there recently.
func (s *Services) Lookup(port int) (info protocol.ServiceInfo, ok, gone bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.tracked[port]; t != nil && t.http {
		return t.info, true, false
	}
	at, was := s.gone[port]
	return protocol.ServiceInfo{}, false, was && time.Since(at) < goneFor
}

func run(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, name, args...).Output()
	return string(out)
}

var addrRe = regexp.MustCompile(`^(.*):(\d+)$`)

// splitAddr is "127.0.0.1:5173", "[::1]:5173", "*:5173" -> host + port.
func splitAddr(addr string) (string, int, bool) {
	m := addrRe.FindStringSubmatch(strings.TrimSpace(addr))
	if m == nil {
		return "", 0, false
	}
	host := strings.TrimSuffix(strings.TrimPrefix(m[1], "["), "]")
	if i := strings.Index(host, "%"); i >= 0 {
		host = host[:i]
	}
	if host == "*" || host == "0.0.0.0" || host == "::" || host == "" {
		host = "127.0.0.1"
	}
	port, _ := strconv.Atoi(m[2])
	return host, port, true
}

var pidRe = regexp.MustCompile(`pid=(\d+)`)

func listeners() []listener {
	var out []listener
	if runtime.GOOS == "linux" {
		// `ss -p` shows the owning process for this user's sockets without root.
		if text := run("ss", "-H", "-l", "-t", "-n", "-p"); text != "" {
			for _, line := range strings.Split(text, "\n") {
				cols := strings.Fields(line)
				if len(cols) < 4 {
					continue
				}
				host, port, ok := splitAddr(cols[3])
				if !ok {
					continue
				}
				for _, m := range pidRe.FindAllStringSubmatch(line, -1) {
					pid, _ := strconv.Atoi(m[1])
					out = append(out, listener{pid, host, port})
				}
			}
			return out
		}
	}
	text := run("lsof", "-nP", "-a", "-iTCP", "-sTCP:LISTEN", "-u", strconv.Itoa(os.Getuid()), "-Fpn")
	pid := 0
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n") && pid != 0:
			if host, port, ok := splitAddr(line[1:]); ok {
				out = append(out, listener{pid, host, port})
			}
		}
	}
	return out
}

var psRe = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+(.*)$`)

func processes() map[int]proc {
	procs := map[int]proc{}
	for _, line := range strings.Split(run("ps", "-A", "-ww", "-o", "pid=", "-o", "ppid=", "-o", "args="), "\n") {
		if m := psRe.FindStringSubmatch(line); m != nil {
			pid, _ := strconv.Atoi(m[1])
			ppid, _ := strconv.Atoi(m[2])
			procs[pid] = proc{ppid, m[3]}
		}
	}
	return procs
}

// cwds is the working directories of processes (Linux: /proc; macOS: one lsof call).
func cwds(pids []int) map[int]string {
	out := map[int]string{}
	if len(pids) == 0 {
		return out
	}
	if runtime.GOOS == "linux" {
		for _, pid := range pids {
			d, _ := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
			out[pid] = d
		}
		return out
	}
	ids := make([]string, len(pids))
	for i, p := range pids {
		ids[i] = strconv.Itoa(p)
	}
	pid := 0
	for _, line := range strings.Split(run("lsof", "-a", "-d", "cwd", "-p", strings.Join(ids, ","), "-Fpn"), "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n") && pid != 0:
			out[pid] = line[1:]
		}
	}
	return out
}

var envRe = regexp.MustCompile(`(?:^|\x00)AGENT_OFFICE_WORKER_ID=([^\x00]+)`)

// workerFromEnv is the worker a process was started by, from the variable every worker's
// processes inherit (Linux).
func workerFromEnv(pid int) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if m := envRe.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

var runtimes = regexp.MustCompile(`^(node|nodejs|bun|deno|tsx|ts-node)$`)

// ShortCommand is "node /x/node_modules/.bin/vite --port 5173" -> "vite --port 5173".
func ShortCommand(args string) string {
	parts := strings.Fields(args)
	words := make([]string, len(parts))
	for i, p := range parts {
		if strings.Contains(p, "/") && !strings.HasPrefix(p, "--") && (i == 0 || !strings.Contains(p, "=")) {
			p = filepath.Base(p)
		}
		words[i] = p
	}
	if len(words) > 1 && runtimes.MatchString(words[0]) {
		words = words[1:]
	}
	s := strings.Join(words, " ")
	if r := []rune(s); len(r) > 80 {
		return string(r[:79]) + "…"
	}
	return s
}

func inside(dir, child string) bool {
	rel, err := filepath.Rel(dir, child)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, "../") && !filepath.IsAbs(rel)))
}

var (
	titleRe  = regexp.MustCompile(`(?i)<title[^>]*>([^<]*)</title>`)
	titleEnd = regexp.MustCompile(`(?i)</title>`)
	entityRe = regexp.MustCompile(`&(amp|lt|gt|quot|#39|#x27|nbsp);`)
	spaceRe  = regexp.MustCompile(`\s+`)
	entities = map[string]string{"amp": "&", "lt": "<", "gt": ">", "quot": `"`, "#39": "'", "#x27": "'", "nbsp": " "}
)

// probe says whether it speaks HTTP, and the <title> of its front page.
func probe(host string, port int) (ok bool, title string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	h := host
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://%s:%d/", h, port), nil)
	req.Host = fmt.Sprintf("localhost:%d", port)
	req.Header.Set("accept", "text/html,*/*")
	req.Header.Set("user-agent", "agent-office")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return false, ""
	}
	defer res.Body.Close()
	if !strings.Contains(strings.ToLower(res.Header.Get("content-type")), "text/html") {
		return true, ""
	}
	var body []byte
	buf := make([]byte, 4096)
	for len(body) <= 64*1024 && !titleEnd.Match(body) {
		n, err := res.Body.Read(buf)
		body = append(body, buf[:n]...)
		if err != nil {
			break
		}
	}
	m := titleRe.FindSubmatch(body)
	if m == nil {
		return true, ""
	}
	t := entityRe.ReplaceAllStringFunc(string(m[1]), func(e string) string { return entities[e[1:len(e)-1]] })
	t = strings.TrimSpace(spaceRe.ReplaceAllString(t, " "))
	if r := []rune(t); len(r) > 100 {
		t = string(r[:100])
	}
	return true, t
}

// Scan looks once.
func (s *Services) Scan() {
	s.mu.Lock()
	if s.scanning {
		s.mu.Unlock()
		return
	}
	s.scanning = true
	s.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("services scan failed: %v", r)
		}
		s.mu.Lock()
		s.scanning = false
		s.mu.Unlock()
	}()
	s.scanOnce()
}

type found struct {
	l        listener
	workerID string
	cwd      *string
}

func (s *Services) scanOnce() {
	owners := s.owners()
	ls, procs := listeners(), processes()
	byPty, byID := map[int]Owner{}, map[string]Owner{}
	for _, o := range owners {
		if o.Pid != 0 {
			byPty[o.Pid] = o
		}
		byID[o.WorkerID] = o
	}
	self := os.Getpid()

	// One entry per port; prefer a loopback address to connect to.
	ports := map[int]listener{}
	var order []int
	for _, l := range ls {
		if l.pid == self {
			continue // the office itself
		}
		cur, had := ports[l.port]
		if !had {
			order = append(order, l.port)
		}
		if !had || (l.host == "127.0.0.1" && cur.host != "127.0.0.1") {
			ports[l.port] = l
		}
	}

	finds := map[int]found{}
	var unresolved []listener
	for _, port := range order {
		l := ports[port]
		if noise.MatchString(procs[l.pid].args) {
			continue
		}
		// Walk up to the worker terminal that started it.
		var owner *Owner
		underOffice := false
		for p, i := l.pid, 0; p > 1 && i < 64; p, i = procs[p].ppid, i+1 {
			if o, ok := byPty[p]; ok {
				if p == l.pid && o.Agent {
					owner = nil // the agent's own port
				} else {
					owner = &o
					break
				}
			}
			if p == self {
				underOffice = true
				break
			}
		}
		if owner != nil {
			finds[port] = found{l: l, workerID: owner.WorkerID}
		} else if !underOffice {
			unresolved = append(unresolved, l)
		}
	}
	// Detached (nohup, daemonized) servers lost their parent: go by env, then working directory.
	pids := make([]int, len(unresolved))
	for i, l := range unresolved {
		pids[i] = l.pid
	}
	dirs := cwds(pids)
	for _, l := range unresolved {
		if id := workerFromEnv(l.pid); id != "" {
			if _, ok := byID[id]; ok {
				finds[l.port] = found{l: l, workerID: id}
				continue
			}
		}
		// Only a worktree says whose it is: the project root is everyone's (and yours, from your own terminal).
		cwd := dirs[l.pid]
		if cwd == "" {
			continue
		}
		var best *Owner
		for _, o := range owners {
			if o.Cwd != o.Root && inside(o.Cwd, cwd) && (best == nil || len(o.Cwd) > len(best.Cwd)) {
				best = &o
			}
		}
		if best != nil {
			c := cwd
			finds[l.port] = found{l: l, workerID: best.WorkerID, cwd: &c}
		}
	}

	s.mu.Lock()
	// Working directories for the board, for servers that are new since the last scan.
	var need []int
	for port, f := range finds {
		if t := s.tracked[port]; f.cwd == nil && (t == nil || int(t.info.Pid) != f.l.pid) {
			need = append(need, f.l.pid)
		}
	}
	s.mu.Unlock()
	more := cwds(need)

	s.mu.Lock()
	now := time.Now()
	for port, t := range s.tracked {
		if _, ok := finds[port]; ok {
			continue
		}
		delete(s.tracked, port)
		if t.http {
			s.gone[port] = now
		}
	}
	for port, f := range finds {
		cwd := more[f.l.pid]
		if f.cwd != nil {
			cwd = *f.cwd
		}
		var rel *string
		if root := byID[f.workerID].Root; cwd != "" && root != "" && inside(root, cwd) {
			r, _ := filepath.Rel(root, cwd)
			if r == "." {
				r = ""
			}
			rel = &r
		}
		fresh := protocol.ServiceInfo{Port: float64(port), Host: f.l.host, Pid: float64(f.l.pid), Command: ShortCommand(orQ(procs[f.l.pid].args)), Cwd: rel, Since: math.Floor(float64(now.UnixMilli()))}
		t := s.tracked[port]
		if t == nil {
			fresh.WorkerId = f.workerID
			t = &tracked{info: fresh}
			s.tracked[port] = t
			delete(s.gone, port)
		} else if int(t.info.Pid) != f.l.pid {
			// Restarted on the same port (a dev server reloading its config): same row, fresh look.
			fresh.Title = t.info.Title
			t.info = fresh
			t.probedAt = time.Time{}
			t.probes = 0
		}
		t.info.WorkerId = f.workerID
		s.maybeProbe(t, now)
	}
	s.mu.Unlock()
	s.publish()
}

func orQ(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

// maybeProbe probes new servers right away and again while they boot, and known web servers now
// and then for their title; s.mu is held.
func (s *Services) maybeProbe(t *tracked, now time.Time) {
	if t.probing {
		return
	}
	wait := 5 * time.Minute
	switch {
	case t.http:
		wait = time.Minute
	case t.probes < 8:
		wait = time.Duration(3000*math.Pow(2, math.Max(0, float64(t.probes-2)))) * time.Millisecond
	}
	if now.Sub(t.probedAt) < wait {
		return
	}
	t.probing, t.probedAt = true, now
	t.probes++
	host, port := t.info.Host, int(t.info.Port)
	go func() {
		ok, title := probe(host, port)
		s.mu.Lock()
		t.probing = false
		if s.tracked[port] != t {
			s.mu.Unlock()
			return
		}
		t.http = ok
		if ok {
			if title != "" {
				t.info.Title = &title
			} else {
				t.info.Title = nil
			}
		}
		s.mu.Unlock()
		s.publish()
	}()
}

func (s *Services) publish() {
	s.mu.Lock()
	items := s.list()
	b, _ := json.Marshal(items)
	if string(b) == s.published {
		s.mu.Unlock()
		return
	}
	s.published = string(b)
	s.mu.Unlock()
	s.onChange(items)
}
