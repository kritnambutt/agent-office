// Package team is who may open the SSH tunnel to an office set up with deploy/provision.sh (or
// deploy/aws.sh), as src/server/team.ts has it. On an office on a Tailscale network, Tailscale
// decides who gets in instead: the panel then says how to share the machine there.
//
// The helper deploy/provision.sh installs edits the `office` user's authorized_keys (root-owned),
// so it re-runs itself with sudo; the office only ever passes it a validated name and key text.
package team

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

const user = "office"

var (
	githubUser = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	// deploy/aws.sh and deploy/azure.sh also accept other names, for keys invited from a file.
	member  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,38}$`)
	hostEnd = regexp.MustCompile(`^([^:]+):(\d+)$`)
)

const notHere = "Invites work on offices set up with deploy/provision.sh or deploy/aws.sh"

// Helper is the path of the helper (AGENT_OFFICE_TEAM_HELPER, or where provision.sh puts it).
func Helper() string {
	if h := os.Getenv("AGENT_OFFICE_TEAM_HELPER"); h != "" {
		return h
	}
	return "/usr/local/bin/agent-office-team"
}

// Team is one office's SSH team.
type Team struct {
	publicHost, tailnet string
	port                int
	helper              string
	// KeysURL is where a GitHub user's keys are; tests point it elsewhere.
	KeysURL func(user string) string

	mu          sync.Mutex
	fingerprint string
}

// New is the team of an office on port, reached at publicHost (empty: unknown) or on tailnet.
func New(publicHost string, port int, tailnet string) *Team {
	return &Team{publicHost: publicHost, port: port, tailnet: tailnet, helper: Helper(),
		KeysURL: func(u string) string { return "https://github.com/" + u + ".keys" }}
}

// Available says invites work: the office knows its public address and the helper is installed.
func (t *Team) Available() bool {
	if t.publicHost == "" {
		return false
	}
	_, err := os.Stat(t.helper)
	return err == nil
}

// SSH is where teammates tunnel to, when invites work: user@host, or ssh://user@host:port when the
// public address has a port of its own (Railway's TCP proxy in front of port 22, a Fly.io app's IP
// address, or the port a Dokploy or Coolify server publishes it on).
func (t *Team) SSH() string {
	if !t.Available() {
		return ""
	}
	if m := hostEnd.FindStringSubmatch(t.publicHost); m != nil {
		if m[2] != "22" {
			return "ssh://" + user + "@" + m[1] + ":" + m[2]
		}
		return user + "@" + m[1]
	}
	return user + "@" + t.publicHost
}

type run struct {
	code     int
	out, err string
}

func (t *Team) run(input string, args ...string) run {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.helper, args...)
	cmd.Stdin = strings.NewReader(input)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	r := run{out: out.String(), err: strings.TrimSpace(errOut.String())}
	if err != nil {
		r.code = 1
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() > 0 {
			r.code = ee.ExitCode()
		}
		if r.err == "" {
			r.err = err.Error()
		}
	}
	return r
}

func ptr[T any](v T) *T { return &v }

// State is the team, for the panel. It runs the helper: not with the office locked.
func (t *Team) State() protocol.TeamState {
	s := protocol.TeamState{Port: float64(t.port), Members: []protocol.TeamMember{}}
	if t.tailnet != "" {
		s.Tailnet = ptr(t.tailnet)
	}
	if !t.Available() {
		if t.tailnet == "" {
			s.Unavailable = ptr(notHere + " (run it again on one made before invites).")
		}
		return s
	}
	s.Ssh = ptr(t.SSH())
	t.mu.Lock()
	if t.fingerprint == "" {
		t.fingerprint = strings.TrimSpace(t.run("", "fingerprint").out)
	}
	if t.fingerprint != "" {
		s.Fingerprint = ptr(t.fingerprint)
	}
	t.mu.Unlock()
	list := t.run("", "list")
	if list.code != 0 {
		s.Error = ptr("Couldn't list the team: " + list.err)
		return s
	}
	for _, l := range strings.Split(list.out, "\n") {
		p := strings.Fields(l)
		if len(p) != 2 {
			continue
		}
		n, _ := strconv.ParseFloat(p[1], 64)
		s.Members = append(s.Members, protocol.TeamMember{Name: p[0], Keys: n})
	}
	return s
}

// Invite installs the SSH keys on github.com/<user>.keys, each limited to opening the tunnel. It
// answers the name invited and how many keys, or why not.
func (t *Team) Invite(github string) (name string, keys float64, err string) {
	if !t.Available() {
		return "", 0, notHere
	}
	u := strings.TrimPrefix(strings.TrimSpace(github), "@")
	if !githubUser.MatchString(u) {
		return "", 0, fmt.Sprintf("%q isn't a GitHub username", github)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", t.KeysURL(u), nil)
	res, e := http.DefaultClient.Do(req)
	if e != nil {
		return "", 0, "Couldn't reach GitHub: " + e.Error()
	}
	defer res.Body.Close()
	if res.StatusCode == 404 {
		return "", 0, "There's no GitHub user called " + u
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return "", 0, fmt.Sprintf("GitHub answered %d for %s's keys — try again", res.StatusCode, u)
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64*1024))
	text := string(body)
	if strings.TrimSpace(text) == "" {
		return "", 0, u + " has no SSH keys on GitHub — they can add one at github.com/settings/keys"
	}
	r := t.run(text, "add", u)
	if r.code == 65 {
		return "", 0, "None of " + u + "'s GitHub keys are a type SSH accepts here"
	}
	if r.code != 0 {
		return "", 0, "Couldn't add " + u + "'s keys: " + r.err
	}
	n, _ := strconv.ParseFloat(strings.TrimSpace(r.out), 64)
	return u, n, ""
}

// Remove takes their keys away. Open tunnels drop for everyone (they just re-run the command).
func (t *Team) Remove(name string) string {
	if !t.Available() {
		return notHere
	}
	if !member.MatchString(name) {
		return fmt.Sprintf("%q isn't a teammate name", name)
	}
	r := t.run("", "remove", name)
	if r.code == 66 {
		return name + " isn't invited"
	}
	if r.code != 0 {
		return "Couldn't remove " + name + ": " + r.err
	}
	return ""
}
