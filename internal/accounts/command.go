package accounts

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Help is `agent-office accounts --help`.
const Help = `agent-office accounts — who can sign in to the office

Usage:
  agent-office accounts [list]                 Accounts, open invites, and the shared password
  agent-office accounts invite [name] [--admin]
                                               Make a single-use invite link (valid 7 days)
  agent-office accounts revoke <name>          Delete an account; it's signed out at once
  agent-office accounts role <name> admin|member
  agent-office accounts password on|off        Whether the shared office password still works

Options:
  -d, --dir <dir>   The office's directory: the project it was started in, or its
                    home (default: the current directory if an office ran there,
                    else ~/agent-office or $AGENT_OFFICE_HOME)
  -h, --help        Show this help

Works while the office runs: it picks up the changes within seconds.
`

func day(ms float64) string {
	return time.UnixMilli(int64(ms)).UTC().Format("2006-01-02 15:04")
}

// pad is s padded to n UTF-16 units, as JavaScript's padEnd.
func pad(s string, n int) string {
	if u := units(s); u < n {
		return s + strings.Repeat(" ", n-u)
	}
	return s
}

// Command is `agent-office accounts`, with home where an office lives when it isn't started in a
// project. It answers the exit code: 0 done, 1 couldn't, 2 a usage error.
func Command(argv []string, home string, stdout, stderr io.Writer) int {
	usage := func(msg string) int {
		fmt.Fprintf(stderr, "agent-office accounts: %s\n\n", msg)
		fmt.Fprint(stderr, Help)
		return 2
	}
	fail := func(msg string) int {
		fmt.Fprintf(stderr, "agent-office accounts: %s\n", msg)
		return 1
	}
	// An office started in this project keeps its accounts here; one started anywhere else, in its home.
	dir := home
	if cwd, err := os.Getwd(); err == nil {
		if _, err := os.Stat(filepath.Join(cwd, ".agent-office", "config.json")); err == nil {
			dir = cwd
		}
	}
	admin := false
	var args []string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "-h" || a == "--help":
			fmt.Fprint(stdout, Help)
			return 0
		case a == "-d" || a == "--dir":
			if i+1 >= len(argv) || argv[i+1] == "" {
				return usage("--dir needs a value")
			}
			i++
			abs, err := filepath.Abs(argv[i])
			if err != nil {
				return usage("--dir needs a value")
			}
			dir = abs
		case a == "--admin":
			admin = true
		case strings.HasPrefix(a, "-"):
			return usage("unknown option " + a)
		default:
			args = append(args, a)
		}
	}
	dataDir := filepath.Join(dir, ".agent-office")
	if _, err := os.Stat(dataDir); err != nil {
		return fail("no office has run in " + dir + " yet — start it once with `agent-office` there")
	}
	acc := New(dataDir)
	if f := acc.UnreadableFile(); f != "" {
		return fail(f + " couldn't be read (see above) — fix or move it first")
	}
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	cmd := arg(0)
	if cmd == "" {
		cmd = "list"
	}
	switch cmd {
	case "list":
		s := acc.State(nil)
		onOff := map[bool]string{true: "on", false: "off"}
		fmt.Fprintf(stdout, "Shared office password: %s\n", onOff[s.SharedPassword])
		fmt.Fprintf(stdout, "\nAccounts (%d):\n", len(s.Accounts))
		for _, a := range s.Accounts {
			seen := "never signed in"
			if a.LastSeenAt > 0 {
				seen = "last seen " + day(a.LastSeenAt)
			}
			fmt.Fprintf(stdout, "  %s  %s  since %s  %s\n", pad(a.Name, NameMax), pad(a.Role, 6), day(a.CreatedAt), seen)
		}
		if len(s.Accounts) == 0 {
			fmt.Fprintln(stdout, "  none yet: `agent-office accounts invite <name> --admin` makes you one")
		}
		if len(s.Invites) > 0 {
			fmt.Fprintf(stdout, "\nOpen invites (%d):\n", len(s.Invites))
			for _, v := range s.Invites {
				name := v.Name
				if name == "" {
					name = "(they pick)"
				}
				fmt.Fprintf(stdout, "  %s  %s  by %s, until %s  /join#%s\n", pad(name, NameMax), pad(v.Role, 6), v.CreatedBy, day(v.ExpiresAt), v.Token)
			}
		}
		return 0
	case "invite":
		role := RoleMember
		if admin {
			role = RoleAdmin
		}
		v, wrong := acc.MakeInvite("the terminal", role, arg(1))
		if wrong != "" {
			return fail(wrong)
		}
		for_ := ""
		if v.Name != "" {
			for_ = "for " + v.Name + " "
		}
		fmt.Fprintf(stdout, "Invite %s(%s), single use, valid for 7 days:\n\n  /join#%s\n\n", for_, v.Role, v.Token)
		fmt.Fprintf(stdout, "Open it on the office's own address, e.g. http://localhost:4600/join#%s\n", v.Token)
		return 0
	case "revoke", "role":
		if arg(1) == "" {
			return usage(cmd + " needs a name")
		}
		a := acc.ByName(arg(1))
		if a == nil {
			return fail("there's no account called " + arg(1))
		}
		if cmd == "revoke" {
			acc.Revoke(a.ID)
			fmt.Fprintf(stdout, "Revoked %s's account. They're signed out of the office within seconds.\n", a.Name)
			return 0
		}
		role := arg(2)
		if role != RoleAdmin && role != RoleMember {
			return usage("role takes admin or member")
		}
		acc.SetRole(a.ID, role)
		what := "a member"
		if role == RoleAdmin {
			what = "an admin"
		}
		fmt.Fprintf(stdout, "%s is %s now.\n", a.Name, what)
		return 0
	case "password":
		on := arg(1)
		if on != "on" && on != "off" {
			return usage("password takes on or off")
		}
		if on == "off" {
			anyAdmin := false
			for _, a := range acc.State(nil).Accounts {
				anyAdmin = anyAdmin || a.Role == RoleAdmin
			}
			if !anyAdmin {
				return fail("make an admin account first (`agent-office accounts invite <name> --admin`), or nobody could manage the office")
			}
		}
		acc.SetSharedPassword(on == "on")
		if on == "on" {
			fmt.Fprintln(stdout, "The shared office password works again.")
		} else {
			fmt.Fprintln(stdout, "The shared office password no longer signs anyone in; people who used it are signed out within seconds.")
		}
		return 0
	}
	return usage("unknown command " + cmd)
}
