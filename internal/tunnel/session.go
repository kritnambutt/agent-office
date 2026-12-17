package tunnel

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/term"
)

// Signing `agent-office tunnel` in to the office: with the session it kept from last time, or by
// asking for the password in the terminal. The session is what a browser's cookie is, good for two
// weeks, and is kept in a file only this user can read, so the password is asked for once.

// SessionsFile is where the sessions are kept, one per office.
func SessionsFile() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "agent-office", "tunnel.json")
}

func saved() map[string]string {
	all := map[string]string{}
	if b, err := os.ReadFile(SessionsFile()); err == nil {
		if json.Unmarshal(b, &all) != nil {
			return map[string]string{}
		}
	}
	return all
}

// keep keeps the session for this office (or, without one, forgets it). Not kept: the password is
// asked for again next time.
func keep(office, token string) {
	all := saved()
	if token != "" {
		all[office] = token
	} else {
		delete(all, office)
	}
	file := SessionsFile()
	if os.MkdirAll(filepath.Dir(file), 0o700) != nil {
		return
	}
	b, _ := json.MarshalIndent(all, "", "  ")
	if os.WriteFile(file, append(b, '\n'), 0o600) == nil {
		os.Chmod(file, 0o600)
	}
}

func tildify(file string) string {
	home, _ := os.UserHomeDir()
	if home != "" && strings.HasPrefix(file, home+string(filepath.Separator)) {
		return "~" + file[len(home):]
	}
	return file
}

// interactive says someone's at a terminal to answer questions.
func interactive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

var stdin = bufio.NewReader(os.Stdin)

func ask(question string) string {
	fmt.Print(question)
	line, _ := stdin.ReadString('\n')
	return strings.TrimSpace(line)
}

// askHidden asks without showing what's typed.
func askHidden(question string) string {
	fmt.Print(question)
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return ""
	}
	return string(b)
}

// Credentials are an account's name (without one the password is the shared office password) and
// its password, when given.
type Credentials struct {
	Name     *string
	Password *string
}

var tooMany = regexp.MustCompile(`(?i)too many`)

// SignIn signs in to the office: with the session kept from last time (key names the office in the
// file), else the password given, else by asking. Why it couldn't, or "" when office.Token is good.
func SignIn(office *Office, key string, given Credentials, say func(string)) (string, error) {
	if kept := saved()[key]; kept != "" {
		office.Token = kept
		if _, err := office.Forwards(); !errors.Is(err, errSignedOut) {
			return "", nil
		}
		office.Token = ""
		keep(key, "")
	}
	name := ""
	if given.Name != nil {
		name = *given.Name
	}
	if given.Password != nil {
		why, err := office.SignIn(name, *given.Password)
		if err != nil {
			return "", err
		}
		if why == "" {
			keep(key, office.Token)
		}
		// AGENT_OFFICE_PASSWORD may be another office's (one that runs on this computer): ask instead.
		if why == "" || !interactive() {
			return why, nil
		}
		say("  " + why)
	}
	if !interactive() {
		return "Not signed in. Run it in a terminal to type the password, or set AGENT_OFFICE_PASSWORD (and --name for an account of your own).", nil
	}
	accounts, shared, err := office.LoginOptions()
	if err != nil {
		return "", err
	}
	askName := given.Name == nil && (accounts || !shared)
	say(fmt.Sprintf("  Sign in to the office at %s (asked once: the session is kept in %s)", office.Origin, tildify(SessionsFile())))
	for tries := 0; tries < 3; tries++ {
		n := name
		if askName {
			q := "  Your name: "
			if shared {
				q = "  Your name (Enter for the office password): "
			}
			n = ask(q)
		}
		q := "  Office password: "
		if n != "" {
			q = "  Password: "
		}
		why, err := office.SignIn(n, askHidden(q))
		if err != nil {
			return "", err
		}
		if why == "" {
			keep(key, office.Token)
			return "", nil
		}
		say("  " + why)
		if tooMany.MatchString(why) {
			return why, nil
		}
	}
	return "Sign-in failed", nil
}

// forget forgets a session that stopped working (the password changed, the account was revoked).
func forget(office *Office, key string) {
	office.Token = ""
	keep(key, "")
}
