package code

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// IdleAfter is how long a language server is kept running with nothing asked of it.
var IdleAfter = 10 * time.Minute

// Pool is the language servers running for the office: one per project root and language, started
// when a tool first needs it and stopped when it's been idle a while.
type Pool struct {
	mu       sync.Mutex
	servers  map[key]*Server
	starting map[key]*startCall
	stop     chan struct{}
	stopped  bool
}

type key struct{ root, lang string }

type startCall struct {
	done chan struct{}
	s    *Server
	err  error
}

// NewPool is a pool with nothing running, which checks for idle servers every minute.
func NewPool() *Pool {
	p := &Pool{servers: map[key]*Server{}, starting: map[key]*startCall{}, stop: make(chan struct{})}
	go p.reap(time.Minute)
	return p
}

// Server is l's server for root, started if it isn't running.
func (p *Pool) Server(ctx context.Context, l Lang, root string) (*Server, error) {
	k := key{root, l.ID}
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return nil, errClosed
	}
	if s := p.servers[k]; s != nil {
		select {
		case <-s.exited:
			delete(p.servers, k)
		default:
			p.mu.Unlock()
			return s, nil
		}
	}
	if c := p.starting[k]; c != nil {
		p.mu.Unlock()
		select {
		case <-c.done:
			return c.s, c.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	c := &startCall{done: make(chan struct{})}
	p.starting[k] = c
	p.mu.Unlock()

	// A slow start isn't cut short by the call that began it: the next one gets the server.
	start, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	c.s, c.err = Start(start, l, root)
	cancel()
	p.mu.Lock()
	delete(p.starting, k)
	if c.err == nil {
		if p.stopped {
			go c.s.Stop()
			c.s, c.err = nil, errClosed
		} else {
			p.servers[k] = c.s
		}
	}
	p.mu.Unlock()
	close(c.done)
	return c.s, c.err
}

// Running is how many servers are running.
func (p *Pool) Running() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.servers)
}

func (p *Pool) reap(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-t.C:
			p.StopIdle(IdleAfter)
		}
	}
}

// StopIdle stops every server idle for longer than d.
func (p *Pool) StopIdle(d time.Duration) {
	p.mu.Lock()
	var idle []*Server
	for k, s := range p.servers {
		if s.Idle() > d {
			idle = append(idle, s)
			delete(p.servers, k)
		}
	}
	p.mu.Unlock()
	for _, s := range idle {
		s.Stop()
	}
}

// Close stops every server, and the pool for good.
func (p *Pool) Close() {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return
	}
	p.stopped = true
	close(p.stop)
	all := p.servers
	p.servers = map[key]*Server{}
	p.mu.Unlock()
	var wg sync.WaitGroup
	for _, s := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Stop()
		}()
	}
	wg.Wait()
}

// ProjectLangs are the languages root's marker files say it uses.
func ProjectLangs(root string) []Lang {
	var out []Lang
	for _, l := range Langs {
		for _, m := range l.Markers {
			if _, err := os.Stat(filepath.Join(root, m)); err == nil {
				out = append(out, l)
				break
			}
		}
	}
	return out
}
