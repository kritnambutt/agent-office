package schedule

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// MaxJobs is how many scheduled jobs the office keeps.
const MaxJobs = 50

// Job is one scheduled job: when Cron matches, the office hires a worker on Floor with Prompt.
type Job struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Cron string `json:"cron"`
	// Floor is the floor's id; "" is the office's first floor.
	Floor    string  `json:"floor,omitempty"`
	Prompt   string  `json:"prompt"`
	Provider string  `json:"provider,omitempty"`
	Model    *string `json:"model,omitempty"`
	Effort   string  `json:"effort,omitempty"`
	Worktree *bool   `json:"worktree,omitempty"`
	Enabled  bool    `json:"enabled"`
	By       string  `json:"by,omitempty"`
	// When it last ran, the worker it hired or why it couldn't, and when it runs next (ms).
	LastRun    int64  `json:"lastRun,omitempty"`
	LastWorker string `json:"lastWorker,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	NextRun    int64  `json:"nextRun,omitempty"`
}

// Hire hires a worker for a job that's due: the worker's name, or why it couldn't.
type Hire func(Job) (worker string, why string)

// Store is the office's scheduled jobs, kept in schedules.json in its data folder.
type Store struct {
	mu   sync.Mutex
	path string
	jobs []Job
	hire Hire
	now  func() time.Time
}

// Open reads the jobs in dir. A run that was missed while the office was off isn't made up: each
// job's next run is worked out again from now.
func Open(dir string, hire Hire, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	s := &Store{path: filepath.Join(dir, "schedules.json"), hire: hire, now: now}
	if b, err := os.ReadFile(s.path); err == nil {
		var jobs []Job
		if err := json.Unmarshal(b, &jobs); err != nil {
			log.Printf("agent-office: %s: %v", s.path, err)
		}
		at := now()
		for _, j := range jobs {
			spec, err := Parse(j.Cron)
			if err != nil || j.ID == "" || strings.TrimSpace(j.Prompt) == "" {
				continue
			}
			j.NextRun = ms(spec.Next(at))
			s.jobs = append(s.jobs, j)
		}
	}
	return s
}

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// List is the jobs, oldest first.
func (s *Store) List() []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.jobs)
}

// Add keeps a new job, enabled, and is it with its id and next run.
func (s *Store) Add(j Job) (Job, error) {
	spec, err := Parse(j.Cron)
	if err != nil {
		return Job{}, err
	}
	j.Prompt = strings.TrimSpace(j.Prompt)
	if j.Prompt == "" {
		return Job{}, errors.New("give the job its task: prompt")
	}
	next := spec.Next(s.now())
	if next.IsZero() {
		return Job{}, errors.New("that schedule never comes round")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.jobs) >= MaxJobs {
		return Job{}, errors.New("the office keeps 50 scheduled jobs: delete one first")
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	j.ID = hex.EncodeToString(b)
	j.Enabled = true
	j.NextRun = next.UnixMilli()
	j.LastRun, j.LastWorker, j.LastError = 0, "", ""
	s.jobs = append(s.jobs, j)
	s.save()
	return j, nil
}

// Remove deletes job id; false when there's none.
func (s *Store) Remove(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.jobs, func(j Job) bool { return j.ID == id })
	if i < 0 {
		return false
	}
	s.jobs = slices.Delete(s.jobs, i, i+1)
	s.save()
	return true
}

// SetEnabled pauses or resumes job id; false when there's none.
func (s *Store) SetEnabled(id string, on bool) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			s.jobs[i].Enabled = on
			if on {
				if spec, err := Parse(s.jobs[i].Cron); err == nil {
					s.jobs[i].NextRun = ms(spec.Next(s.now()))
				}
			}
			s.save()
			return s.jobs[i], true
		}
	}
	return Job{}, false
}

// Tick runs every enabled job that's due at now, once each however many runs it missed, and is
// what ran.
func (s *Store) Tick(now time.Time) []Job {
	s.mu.Lock()
	var due []Job
	for _, j := range s.jobs {
		if j.Enabled && j.NextRun != 0 && j.NextRun <= now.UnixMilli() {
			due = append(due, j)
		}
	}
	s.mu.Unlock()
	// Hiring takes the office's lock, so it's done without this one.
	var ran []Job
	for _, j := range due {
		worker, why := s.hire(j)
		s.mu.Lock()
		for i := range s.jobs {
			if s.jobs[i].ID != j.ID {
				continue
			}
			k := &s.jobs[i]
			k.LastRun, k.LastWorker, k.LastError = now.UnixMilli(), worker, why
			if spec, err := Parse(k.Cron); err == nil {
				k.NextRun = ms(spec.Next(now))
			}
			ran = append(ran, *k)
		}
		s.mu.Unlock()
	}
	if len(ran) > 0 {
		s.mu.Lock()
		s.save()
		s.mu.Unlock()
	}
	return ran
}

// Run ticks every so often until ctx ends.
func (s *Store) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick(s.now())
		}
	}
}

// save writes the jobs; s.mu is held.
func (s *Store) save() {
	jobs := s.jobs
	if jobs == nil {
		jobs = []Job{}
	}
	b, _ := json.MarshalIndent(jobs, "", "  ")
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("agent-office: %s: %v", s.path, err)
		return
	}
	if err := os.Rename(tmp, s.path); err != nil {
		log.Printf("agent-office: %s: %v", s.path, err)
	}
}
