package office

// The machine the office runs on (src/server/machine.ts): how busy its CPU and memory are, for the
// monitor on the wall and a warning before hiring while it's under pressure, and the most workers
// the office runs at once, across every floor. That limit comes from --max-workers, or from ⚙️
// Settings (machine.limit, kept in machine.json), which can lower it but never raise it past
// --max-workers.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func init() {
	handle(map[string]handler{"machine.limit": machineLimit})
}

const (
	sampleEvery = 5 * time.Second
	// machineHistory is how many readings the wall monitor graphs: the last five minutes.
	machineHistory = 60
	// Memory this full, or the CPU this busy over the last cpuWindow readings (30 s), is a machine
	// under pressure.
	memPressure, cpuPressure, cpuWindow = 90, 90, 6
	// maxWorkerLimit is the highest worker limit there is: past this it isn't a limit.
	maxWorkerLimit = 500
)

// machine is the office's machine; its own lock guards it, since hiring asks it from the workers' side.
type machine struct {
	file string
	// ceiling is --max-workers, 0 for none.
	ceiling int
	// workers is how many workers the office has now, on every floor (countWorkers keeps it).
	workers atomic.Int64

	mu       sync.Mutex
	saved    *protocol.MachineStateSet
	cpu      float64
	memUsed  float64
	memTotal float64
	history  [][]float64
	last     cpuTimes
}

func openMachine(dataDir string, ceiling int) *machine {
	m := &machine{file: filepath.Join(dataDir, "machine.json"), ceiling: ceiling, history: [][]float64{}}
	var s map[string]any
	if raw, err := os.ReadFile(m.file); err == nil && json.Unmarshal(raw, &s) == nil {
		if limit, ok := parseWorkerLimit(s["limit"]); ok {
			m.saved = &protocol.MachineStateSet{Limit: float64(limit), By: "someone"}
			if by, ok := s["by"].(string); ok {
				m.saved.By = by
			}
			if at, ok := s["at"].(float64); ok {
				m.saved.At = at
			}
		}
	}
	if runtime.GOOS == "linux" {
		m.last = readCPU()
	}
	m.memTotal, m.memUsed = readMemory()
	return m
}

// parseWorkerLimit is a worker limit as given: a whole number from 1 to maxWorkerLimit.
func parseWorkerLimit(v any) (int, bool) {
	n, ok := v.(float64)
	if s, isStr := v.(string); isStr {
		var err error
		n, err = strconv.ParseFloat(jsTrim(s), 64)
		ok = err == nil
	}
	if !ok || n != math.Trunc(n) || n < 1 || n > maxWorkerLimit {
		return 0, false
	}
	return int(n), true
}

// limit is the most workers the office takes, 0 for no limit; m.mu is held.
func (m *machine) limit() int {
	if m.saved == nil {
		return m.ceiling
	}
	set := int(m.saved.Limit)
	if m.ceiling == 0 {
		return set
	}
	return min(set, m.ceiling)
}

// Full says why the office can't take another worker (it's at its worker limit), if it can't.
func (m *machine) Full() string {
	m.mu.Lock()
	limit := m.limit()
	m.mu.Unlock()
	if limit == 0 || int(m.workers.Load()) < limit {
		return ""
	}
	s := "s"
	if limit == 1 {
		s = ""
	}
	return fmt.Sprintf("The office is at its limit of %d worker%s on this machine — send one home before hiring another", limit, s)
}

// Room is how many more workers it has room for: math.MaxInt with no limit, below 0 once it's over.
func (m *machine) Room() int {
	m.mu.Lock()
	limit := m.limit()
	m.mu.Unlock()
	if limit == 0 {
		return math.MaxInt
	}
	return limit - int(m.workers.Load())
}

func (m *machine) state() protocol.MachineState {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := protocol.MachineState{Cpu: m.cpu, Cores: float64(runtime.NumCPU()), MemUsed: m.memUsed, MemTotal: m.memTotal,
		History: append([][]float64{}, m.history...), Workers: float64(m.workers.Load())}
	var why []string
	if m.memTotal > 0 {
		if mem := math.Round(m.memUsed / m.memTotal * 100); mem >= memPressure {
			why = append(why, fmt.Sprintf("memory is %v%% used", mem))
		}
	}
	// Busy for a while, not a single build step.
	if len(m.history) >= cpuWindow {
		sum := 0.0
		for _, h := range m.history[len(m.history)-cpuWindow:] {
			sum += h[0]
		}
		if cpu := math.Round(sum / cpuWindow); cpu >= cpuPressure {
			why = append(why, fmt.Sprintf("the CPU has been %v%% busy for the last %d seconds", cpu, int(cpuWindow*sampleEvery/time.Second)))
		}
	}
	if len(why) > 0 {
		p := strings.Join(why, " and ")
		s.Pressure = &p
	}
	if l := m.limit(); l != 0 {
		f := float64(l)
		s.Limit = &f
	}
	if m.ceiling != 0 {
		f := float64(m.ceiling)
		s.Ceiling = &f
	}
	if m.saved != nil {
		set := *m.saved
		s.Set = &set
	}
	return s
}

// setLimit sets the limit from ⚙️ Settings (0 takes it off). It says why it can't, if it can't.
func (m *machine) setLimit(limit int, by string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit != 0 && m.ceiling != 0 && limit > m.ceiling {
		return fmt.Sprintf("The office was started with --max-workers %d, so the limit can't go above %d", m.ceiling, m.ceiling)
	}
	m.saved = nil
	if limit != 0 {
		m.saved = &protocol.MachineStateSet{Limit: float64(limit), By: by, At: nowMs()}
	}
	var save any = struct{}{}
	if m.saved != nil {
		save = m.saved
	}
	// Disk issues shouldn't take the office down.
	_ = writeJSON(m.file, save)
	return ""
}

// sample reads the CPU and memory again.
func (m *machine) sample() {
	total, mem := readMemory()
	m.mu.Lock()
	defer m.mu.Unlock()
	if cpu, ok := cpuBusy(&m.last); ok {
		m.cpu = cpu
	}
	m.memTotal, m.memUsed = total, mem
	memPct := 0.0
	if total > 0 {
		memPct = math.Round(mem / total * 100)
	}
	m.history = append(m.history, []float64{m.cpu, memPct})
	if len(m.history) > machineHistory {
		m.history = m.history[1:]
	}
}

type machineMsg struct {
	T     string                `json:"t"`
	State protocol.MachineState `json:"state"`
}

// machineLoop reads the machine every few seconds and tells everyone; o.mu is not held.
func (o *Office) machineLoop(done <-chan struct{}) {
	tick := time.NewTicker(sampleEvery)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-tick.C:
		}
		o.machine.sample()
		o.mu.Lock()
		o.broadcast(machineMsg{"machine", o.machine.state()}, "", true)
		o.mu.Unlock()
	}
}

// countWorkers counts the office's workers again, on every floor; when that moved the count,
// everyone hears it. o.mu is held.
func (o *Office) countWorkers() {
	n := 0
	for _, f := range o.floors {
		n += len(f.workers.List())
	}
	if int64(n) == o.machine.workers.Swap(int64(n)) {
		return
	}
	o.broadcast(machineMsg{"machine", o.machine.state()}, "", false)
	// Queues everywhere may be waiting for room under the worker limit.
	o.pumpQueues(nil)
}

// pumpQueues has every floor's queue but except's look again for room under the worker limit; o.mu is held.
func (o *Office) pumpQueues(except *Floor) {
	if o.machine.Room() == math.MaxInt {
		return
	}
	floors := append([]*Floor(nil), o.floors...)
	// Not right now: whoever freed the seat (a queue making room for its next task) takes it first.
	go func() {
		for _, f := range floors {
			if f != except {
				f.queue.Pump()
			}
		}
	}()
}

func machineLimit(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	if !o.meOf(c.accountID).Admin {
		o.warn(c, "Only admins can change the worker limit")
		return
	}
	limit := 0
	if msg["limit"] != nil {
		n, ok := parseWorkerLimit(msg["limit"])
		if !ok {
			o.warn(c, fmt.Sprintf("The worker limit is a whole number from 1 to %d", maxWorkerLimit))
			return
		}
		limit = n
	}
	if why := o.machine.setLimit(limit, who); why != "" {
		o.warn(c, why)
		return
	}
	state := o.machine.state()
	o.broadcast(machineMsg{"machine", state}, "", false)
	switch {
	case limit != 0:
		o.toastAll(fmt.Sprintf("⚙️ %s set the worker limit to %v", who, *state.Limit), "info")
	case state.Limit == nil:
		o.toastAll("⚙️ "+who+" took the worker limit off", "info")
	default:
		o.toastAll(fmt.Sprintf("⚙️ %s put the worker limit back to %v (--max-workers)", who, *state.Limit), "info")
	}
	o.pumpQueues(nil)
}

type cpuTimes struct{ idle, total float64 }

// cpuBusy is how busy every core was since last, in percent, and whether it could tell. On Linux
// it's every core's busy and idle time from /proc/stat, two readings a few seconds apart; elsewhere
// (macOS) how busy every process says it is, out of every core's 100%.
func cpuBusy(last *cpuTimes) (float64, bool) {
	if runtime.GOOS != "linux" {
		out, err := exec.Command("ps", "-A", "-o", "%cpu=").Output()
		if err != nil {
			return 0, false
		}
		busy := 0.0
		sc := bufio.NewScanner(bytes.NewReader(out))
		for sc.Scan() {
			n, _ := strconv.ParseFloat(strings.TrimSpace(strings.ReplaceAll(sc.Text(), ",", ".")), 64)
			busy += n
		}
		return math.Round(math.Min(100, busy/float64(runtime.NumCPU()))), true
	}
	now := readCPU()
	d := now.total - last.total
	idle := now.idle - last.idle
	*last = now
	if d <= 0 {
		return 0, false
	}
	return math.Max(0, math.Min(100, math.Round((1-idle/d)*100))), true
}

// readCPU is every core's busy and idle time so far, from /proc/stat.
func readCPU() cpuTimes {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}
	}
	line, _, _ := bytes.Cut(raw, []byte("\n"))
	f := strings.Fields(string(line))
	var t cpuTimes
	for i, v := range f[1:] {
		n, _ := strconv.ParseFloat(v, 64)
		// user nice system idle iowait irq softirq steal…
		if i == 3 || i == 4 {
			t.idle += n
		}
		if i < 8 {
			t.total += n
		}
	}
	return t
}

// readMemory is the memory in all and in use, in bytes: on Linux what MemAvailable leaves, on macOS
// what the kernel's own "memory free" level (what `memory_pressure` prints) leaves.
func readMemory() (total, used float64) {
	if runtime.GOOS == "linux" {
		raw, err := os.ReadFile("/proc/meminfo")
		if err != nil {
			return 0, 0
		}
		var avail float64
		for _, line := range strings.Split(string(raw), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			n, _ := strconv.ParseFloat(f[1], 64)
			switch f[0] {
			case "MemTotal:":
				total = n * 1024
			case "MemAvailable:":
				avail = n * 1024
			}
		}
		return total, math.Max(0, total-avail)
	}
	size, err1 := exec.Command("sysctl", "-n", "hw.memsize").Output()
	level, err2 := exec.Command("sysctl", "-n", "kern.memorystatus_level").Output()
	if err1 != nil {
		return 0, 0
	}
	total, _ = strconv.ParseFloat(strings.TrimSpace(string(size)), 64)
	free, err := strconv.ParseFloat(strings.TrimSpace(string(level)), 64)
	if err2 != nil || err != nil || free < 0 || free > 100 {
		return total, 0
	}
	return total, total * (100 - free) / 100
}
