package workers

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/kritnambutt/agent-office/internal/dsh"
	"github.com/kritnambutt/agent-office/internal/events"
	"github.com/kritnambutt/agent-office/internal/protocol"
)

// A worker that runs over ACP rather than in a terminal (DeepSeek Harness, see
// providers.Adapter.Transport): the office holds the connection and draws what it says on the
// worker's screen itself (src/server/workers/acp.ts).

// launchACP starts or resumes one; m.mu is held.
func (m *Manager) launchACP(w *worker, file string, args []string, cwd string, env map[string]string, prompt, resume string) {
	info := &w.info
	list := make([]string, 0, len(env))
	for k, v := range env {
		list = append(list, k+"="+v)
	}
	var session *dsh.Session
	// current: the session is still this worker's, and the worker still on the floor.
	current := func() bool { return w.acp == session && session != nil }
	session = dsh.New(dsh.Launch{
		File: file, Args: args, Cwd: cwd, Env: list,
		Model: deref(info.Model), Effort: string(deref(info.Effort)),
		Resume: resume, FirstPrompt: prompt,
	}, dsh.Events{
		Output: func(text string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if current() {
				m.write(w, text)
			}
		},
		Status: func(status protocol.WorkerStatus) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if current() {
				if info.Status != status {
					m.record(w, events.Event{Kind: events.Status, Session: deref(info.SessionId), Status: string(status)})
				}
				m.setStatus(w, status)
			}
		},
		Action: func(action string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if !current() || string(deref(info.Action)) == action {
				return
			}
			if action == "" {
				info.Action = nil
			} else {
				a := protocol.WorkerAction(action)
				info.Action = &a
			}
			m.update(w)
		},
		Usage: func(u *protocol.Usage) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if !current() {
				return
			}
			m.recordSpend(w, info.Usage, u)
			info.Usage = u
			m.keepUsage(w)
			m.update(w)
			m.persist()
		},
		Session: func(id string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if !current() || deref(info.SessionId) == id {
				return
			}
			info.SessionId = &id
			m.update(w)
			m.persist()
		},
		Prompted: func(text string) {
			// A line typed into the terminal: there are no hooks for it, so the card learns from here.
			m.mu.Lock()
			defer m.mu.Unlock()
			if current() {
				e := events.Event{Kind: events.Prompt, Session: deref(info.SessionId)}
				e.SetText(text)
				m.record(w, e)
				m.notePrompt(w, text)
				m.update(w)
			}
		},
		Exit: func(code int, err string, quiet bool) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.acpExited(w, session, code, err, quiet)
		},
	})
	w.acp = session
	session.Start()
}

// acpExited: its child ended. While the office is up, its desk says so and R resumes it; m.mu is
// held.
func (m *Manager) acpExited(w *worker, session *dsh.Session, code int, err string, quiet bool) {
	info := &w.info
	if w.acp != session || m.workers[info.Id] != w {
		return // sent home: it stays quiet
	}
	w.acp = nil
	// The office is going down: the next office resumes this worker, so its status stays as it was.
	if quiet || m.closing {
		return
	}
	if err != "" {
		m.write(w, "\r\n\x1b[31m[DeepSeek Harness: "+strings.ReplaceAll(dsh.TerminalSafe(truncate(err, 300)), "\n", " ")+"]\x1b[0m\r\n")
		// It never got as far as a session: most often dsh is missing, or the profile won't boot.
		if deref(info.SessionId) == "" {
			msg := fmt.Sprintf("Could not start %s: %s", m.command(info), truncate(err, 200))
			m.emit(func(e Events) { e.Toast(msg, "error") })
		}
	}
	c := float64(code)
	info.ExitCode = &c
	info.Status = "exited"
	hint := ""
	if deref(info.SessionId) != "" {
		hint = " — press R to resume"
	}
	m.write(w, fmt.Sprintf("\r\n\x1b[2m[%s exited with code %d%s]\x1b[0m\r\n", info.Name, code, hint))
	m.update(w)
	m.persist()
}

// keepUsage saves the usage a provider reports with its worker, for one whose usage nothing else
// keeps (providers.Adapter.PersistUsage); m.mu is held.
func (m *Manager) keepUsage(w *worker) {
	a := adapter(&w.info)
	if a == nil || !a.PersistUsage || w.info.Usage == nil {
		return
	}
	raw, err := json.Marshal(w.info.Usage)
	if err != nil {
		return
	}
	if w.extra == nil {
		w.extra = map[string]json.RawMessage{}
	}
	w.extra["usage"] = raw
}

// reportedUsage is saved usage, if it's sound: never invalid data turned into zero
// (src/server/reported-usage.ts).
func reportedUsage(raw json.RawMessage) *protocol.Usage {
	var v map[string]any
	if json.Unmarshal(raw, &v) != nil || v == nil {
		return nil
	}
	count := func(k string) (float64, bool) {
		n, ok := v[k].(float64)
		return n, ok && n >= 0 && n == math.Trunc(n) && n <= 1<<53-1
	}
	optCount := func(k string) (*float64, bool) {
		if _, there := v[k]; !there {
			return nil, true
		}
		n, ok := count(k)
		return &n, ok
	}
	optBool := func(k string) (*bool, bool) {
		if _, there := v[k]; !there {
			return nil, true
		}
		b, ok := v[k].(bool)
		return &b, ok
	}
	u := &protocol.Usage{}
	var ok bool
	for _, f := range []struct {
		k string
		p *float64
	}{{"input", &u.Input}, {"output", &u.Output}, {"cacheWrite", &u.CacheWrite}, {"cacheRead", &u.CacheRead}, {"calls", &u.Calls}} {
		if *f.p, ok = count(f.k); !ok {
			return nil
		}
	}
	cost, isNum := v["cost"].(float64)
	if !isNum || cost < 0 || math.IsInf(cost, 0) {
		return nil
	}
	u.Cost = cost
	if u.Reasoning, ok = optCount("reasoning"); !ok {
		return nil
	}
	if u.TotalTokens, ok = optCount("totalTokens"); !ok {
		return nil
	}
	if u.ContextSize, ok = optCount("contextSize"); !ok {
		return nil
	}
	if u.CallsKnown, ok = optBool("callsKnown"); !ok {
		return nil
	}
	if u.Incomplete, ok = optBool("incomplete"); !ok {
		return nil
	}
	if u.CostKnown, ok = optBool("costKnown"); !ok {
		return nil
	}
	return u
}
