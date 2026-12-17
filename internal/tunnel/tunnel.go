// Package tunnel is `agent-office tunnel` (src/server/tunnel), run on your own computer: every web
// server a worker starts in an office somewhere else opens on the same port here, by itself, and
// closes when the worker stops it. It asks the office which servers there are every couple of
// seconds, and listens on each one's port (forwarder.go). Given an SSH address it opens the tunnel
// to the office too (ssh.go).
package tunnel

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kritnambutt/agent-office/internal/browser"
)

const defaultPort = 4600

// pollEvery is how often the office is asked which servers the workers run. It looks itself every 4 seconds.
const pollEvery = 2 * time.Second

var quiet = log.New(io.Discard, "", 0)

// Help is what --help says.
var Help = `agent-office tunnel — open every worker's web server on this computer, by itself

Usage:
  agent-office tunnel [where] [options] [-- <ssh options>]

Run it on your own computer and leave it running. Whenever a worker in the office
starts a web server (npm run dev, a preview build), the same port opens here:
http://localhost:5173 on this computer is the worker's localhost:5173. It closes
again when the worker stops the server. No command per server, nothing to restart.

Where the office is:
  office@203.0.113.7      An SSH address (the one 👥 Invite teammates shows, also
  ssh://office@host:2222  as ssh://, or a Host from your ssh config). Opens the
                          tunnel to the office as well, and the office in your
                          browser, and opens the tunnel again when it drops
  http://localhost:4600   An office you can already open in a browser: through a
  https://office.example  tunnel that's running, on a domain, or on your tailnet.
                          The default is http://localhost:4600

It signs in like a browser does. The first time it asks for the office password
(or your name and your own) and keeps the session for next time.

Options:
  -p, --port <n>          With an SSH address: the port the office gets on this
                          computer (default: the same as --office-port)
      --office-port <n>   With an SSH address: the office's port on its own
                          machine (default ` + strconv.Itoa(defaultPort) + `)
      --name <name>       Sign in with this account (env AGENT_OFFICE_NAME)
      --password <pw>     The password, instead of being asked for it
                          (env AGENT_OFFICE_PASSWORD)
      --no-open           With an SSH address: don't open the office in a browser
      --insecure          Accept a certificate nobody vouches for (--self-signed)
  -h, --help              Show this help

Everything after -- goes to ssh, e.g.  agent-office tunnel office@host -- -i ~/.ssh/office
`

// Options are the command line.
type Options struct {
	Where string
	// Port is the port the office gets on this computer, over SSH (0: OfficePort).
	Port        int
	OfficePort  int
	Credentials Credentials
	Open        bool
	Insecure    bool
	SSH         []string
}

func parsePort(v, flag string) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("%s needs a port number", flag)
	}
	return n, nil
}

// ParseArgs reads the command line: nil for --help, or what's wrong with it.
func ParseArgs(argv []string, getenv func(string) string) (*Options, error) {
	o := &Options{OfficePort: defaultPort, Open: getenv("AGENT_OFFICE_NO_OPEN") == "", SSH: []string{}}
	if v := getenv("AGENT_OFFICE_NAME"); v != "" {
		o.Credentials.Name = &v
	}
	if v := getenv("AGENT_OFFICE_PASSWORD"); v != "" {
		o.Credentials.Password = &v
	}
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		value := func() (string, error) {
			i++
			if i >= len(argv) {
				return "", fmt.Errorf("%s needs a value", a)
			}
			return argv[i], nil
		}
		var err error
		switch {
		case a == "-h" || a == "--help":
			return nil, nil
		case a == "--":
			o.SSH = argv[i+1:]
			return o, nil
		case a == "-p" || a == "--port" || a == "--office-port":
			var v string
			if v, err = value(); err == nil {
				var n int
				if n, err = parsePort(v, a); err == nil {
					if a == "--office-port" {
						o.OfficePort = n
					} else {
						o.Port = n
					}
				}
			}
		case a == "--name" || a == "--password":
			var v string
			if v, err = value(); err == nil {
				if a == "--name" {
					o.Credentials.Name = &v
				} else {
					o.Credentials.Password = &v
				}
			}
		case a == "--no-open":
			o.Open = false
		case a == "--insecure":
			o.Insecure = true
		case strings.HasPrefix(a, "-"):
			err = fmt.Errorf("unknown option %s", a)
		case o.Where != "":
			err = fmt.Errorf("one office at a time: %s or %s?", o.Where, a)
		default:
			o.Where = a
		}
		if err != nil {
			return nil, err
		}
	}
	return o, nil
}

var webAddress = regexp.MustCompile(`(?i)^https?://`)

// OfficeURL is the office's address, when where is one a browser could open (nil: an SSH address).
func OfficeURL(where string) (*url.URL, error) {
	if !webAddress.MatchString(where) {
		return nil, nil
	}
	u, err := url.Parse(where)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%s isn't an address", where)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	return u, nil
}

func say(line string) { fmt.Println(line) }

func describe(f Forward) string {
	what := f.Title
	if f.Title != f.Command {
		what = f.Title + " — " + f.Command
	}
	var who []string
	for _, s := range []string{f.Worker, f.Floor} {
		if s != "" {
			who = append(who, s)
		}
	}
	if len(who) > 0 {
		return what + " (" + strings.Join(who, " on ") + ")"
	}
	return what
}

// Main runs until Ctrl-C; it returns an exit code only when it can't go on.
func Main(argv []string) int {
	o, err := ParseArgs(argv, os.Getenv)
	var u *url.URL
	if err == nil && o != nil {
		where := o.Where
		if where == "" {
			where = fmt.Sprintf("http://localhost:%d", defaultPort)
		}
		u, err = OfficeURL(where)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent-office tunnel: %s (see agent-office tunnel --help)\n", err)
		return 2
	}
	if o == nil {
		fmt.Println(Help)
		return 0
	}
	fail := func(why string) int {
		fmt.Fprintln(os.Stderr, "agent-office tunnel: "+why)
		return 1
	}

	overSSH := u == nil
	if overSSH {
		port := o.Port
		if port == 0 {
			port = o.OfficePort
		}
		u, _ = url.Parse(fmt.Sprintf("http://localhost:%d", port))
	}
	office := NewOffice(u, o.Insecure)
	var skip []int
	// The office's own port here is the office, whatever a worker runs on that port over there.
	if office.Local {
		skip = append(skip, office.Port)
	}
	fw := NewForwarder(office, Events{
		Opened: func(f Forward) { say(fmt.Sprintf("  + http://localhost:%d  %s", f.Port, describe(f))) },
		Closed: func(f Forward) {
			who := f.Worker
			if who == "" {
				who = "the worker"
			}
			say(fmt.Sprintf("  - localhost:%d closed: %s stopped the server", f.Port, who))
		},
		Busy: func(f Forward, denied bool) {
			if denied {
				say(fmt.Sprintf("  ! localhost:%d can't be opened on this computer without root: %s", f.Port, describe(f)))
			} else {
				say(fmt.Sprintf("  ! localhost:%d is already in use on this computer, so it isn't opened: %s\n    Stop what's running there and it opens by itself.", f.Port, describe(f)))
			}
		},
	}, skip...)

	var ssh *SSH
	closeAll := func() {
		if ssh != nil {
			ssh.Stop()
		}
		fw.Close()
		office.Close()
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		closeAll()
		say("\n  closed")
		os.Exit(0)
	}()
	defer closeAll()

	say("\n  🔌 agent-office tunnel\n")
	if overSSH {
		// A tunnel that's already open (this command running twice, or the one from 👥 Invite teammates) will do.
		if office.Up() {
			say("  the office is already open at " + office.Origin + ": using that tunnel")
		} else {
			say("  opening the tunnel to " + o.Where + "…")
			ssh = &SSH{args: SSHArgs(o.Where, office.Port, o.OfficePort, o.SSH), office: office,
				dropped: func() { say("  … the tunnel dropped: opening it again") },
				back:    func() { say("  ✓ the tunnel is open again") }}
			if err := ssh.Open(); err != "" {
				return fail(fmt.Sprintf("%s. Is localhost:%d free on this computer (--port picks another), and is your SSH key invited to the office?", err, office.Port))
			}
		}
	} else if !office.Up() {
		return fail(fmt.Sprintf("no office answers at %s. Open the tunnel to it first, or give its SSH address: agent-office tunnel office@<address>", office.Origin))
	}
	via := ""
	if overSSH {
		via = " (over SSH to " + o.Where + ")"
	}
	say("  the office: " + office.Origin + via)
	if ssh != nil && o.Open {
		browser.Open(office.Origin)
	}

	key := office.Origin
	if overSSH {
		key = fmt.Sprintf("ssh:%s:%d", o.Where, o.OfficePort)
	}
	if why, err := SignIn(office, key, o.Credentials, say); err != nil {
		return fail("couldn't sign in: " + err.Error())
	} else if why != "" {
		return fail(why)
	}

	say("\n  Every web server a worker starts opens on the same port here. Leave this running; Ctrl-C closes them all.\n")
	reachable, first := true, true
	for {
		list, err := office.Forwards()
		switch {
		case errors.Is(err, errOld):
			return fail("this office is a version from before it could list its workers' servers. Upgrade it (⬆️ Upgrade the office in its ☰ menu, or the deploy script's update), then run this again.")
		case errors.Is(err, errSignedOut):
			forget(office, key)
			say("  … signed out of the office (the password changed, or the session ran out)")
			why, err := SignIn(office, key, o.Credentials, say)
			if err != nil {
				why = err.Error()
			}
			if why != "" {
				return fail(why)
			}
			continue
		case err != nil:
			if reachable {
				say("  … the office isn't answering: still trying")
			}
			reachable = false
		default:
			if !reachable {
				say("  ✓ the office is answering again")
			}
			reachable = true
			fw.Sync(list, time.Now())
			if first && len(list) == 0 {
				say("  No worker is running a web server yet. Ask one to start its dev server and it shows up here.")
			} else if first && !overSSH && office.Local && len(fw.Ports()) == 0 {
				// Every port taken, at an office on localhost that this command didn't tunnel to itself.
				say("  If this office runs on this computer, there's nothing to tunnel: its workers' servers are on localhost already.")
			}
			first = false
		}
		time.Sleep(pollEvery)
	}
}
