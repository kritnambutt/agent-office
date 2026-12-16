// Package config reads the office's command line, environment and stored settings, as
// src/server/config.ts does, so the Go office and the Node one start the same way from the same
// data: the same flags, the same .agent-office/config.json, the same password and session secret.
package config

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"

	"github.com/kritnambutt/agent-office/internal/shared"
)

// IceServer is a STUN or TURN server for voice, as the browser's RTCIceServer takes it.
type IceServer struct {
	URLs       any    `json:"urls"` // a string or a list of them
	Username   string `json:"username,omitempty"`
	Credential string `json:"credential,omitempty"`
}

// TLS is a certificate and key, PEM.
type TLS struct {
	Cert, Key string
}

// Config is everything the office starts with. Fields follow src/server/config.ts.
type Config struct {
	// Dir is the office's own folder: its data lives in Dir/.agent-office.
	Dir     string
	DataDir string
	// ProjectsDir is where new floors are cloned by default, as <ProjectsDir>/<owner>/<repo>.
	ProjectsDir string
	// Projects is --projects / AGENT_OFFICE_PROJECTS, when given.
	Projects string
	// Project is set when started as `agent-office <dir>`: that checkout is a floor of its own.
	Project string
	Host    string
	Port    int
	// Open the office in a browser, signed in, when started in a terminal.
	Open bool
	// Password is the plaintext password, only when known: from --password, or generated and not yet claimed.
	Password          string
	PasswordGenerated bool
	// Verifier is scrypt(password, Salt): what logins are checked against and sessions are keyed on.
	Verifier []byte
	Salt     []byte
	Secret   string
	// ClaimToken lets the first visitor see the generated password, once.
	ClaimToken string
	Claimed    bool
	AgentCmd   string
	AgentArgs  []string
	DshProfile string
	// TLS is nil for plain HTTP. With --self-signed it is empty until EnsureSelfSigned fills it in.
	TLS          *TLS
	TrustProxy   bool
	IceServers   []IceServer
	DeployScript string
	PublicHost   string
	Tailnet      string
	// Budget is the daily budget for tracked Claude Code spend, in dollars; 0 when there's none.
	Budget      float64
	BudgetPause bool
	// MaxWorkers is the most workers the office runs at once; 0 when there's no limit.
	MaxWorkers int
	// Webhook is nil when not given, and "" when given empty (which turns it off).
	Webhook     *string
	City        string
	Weather     string
	RealTimeSky bool

	stored map[string]any
	path   string
}

// Exit is a reason to stop before the office starts: help (code 0) or a usage error (code 2).
type Exit struct {
	Code int
	// Out is what to print: on stdout for code 0, on stderr otherwise.
	Out string
}

func (e *Exit) Error() string { return e.Out }

func usage(format string, a ...any) error {
	return &Exit{Code: 2, Out: "agent-office: " + fmt.Sprintf(format, a...) + "\n"}
}

// Env looks a variable up in the environment: os.LookupEnv, or a map in tests.
type Env func(string) (string, bool)

// OSEnv is the process environment.
var OSEnv Env = os.LookupEnv

func (e Env) get(k string) string {
	v, _ := e(k)
	return v
}

// OfficeHome is where the office lives when it isn't started in a project: ~/agent-office, or $AGENT_OFFICE_HOME.
func OfficeHome(env Env) string {
	if h := env.get("AGENT_OFFICE_HOME"); h != "" {
		p, _ := filepath.Abs(h)
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "agent-office")
}

var argRe = regexp.MustCompile(`"([^"]*)"|'([^']*)'|(\S+)`)

// SplitArgs splits "--model opus 'two words'" as the office does: quotes group, nothing else is special.
func SplitArgs(s string) []string {
	out := []string{}
	for _, m := range argRe.FindAllStringSubmatch(s, -1) {
		switch {
		case m[1] != "" || strings.HasPrefix(m[0], `"`):
			out = append(out, m[1])
		case m[2] != "" || strings.HasPrefix(m[0], "'"):
			out = append(out, m[2])
		default:
			out = append(out, m[3])
		}
	}
	return out
}

var turnRe = regexp.MustCompile(`^(turns?):([^:@]+):([^@]+)@(.+)$`)

// ParseTurn reads turn:user:pass@host:port into a TURN server with its credentials.
func ParseTurn(u string) IceServer {
	if m := turnRe.FindStringSubmatch(u); m != nil {
		user, err1 := url.PathUnescape(m[2])
		pass, err2 := url.PathUnescape(m[3])
		if err1 == nil && err2 == nil {
			return IceServer{URLs: m[1] + ":" + m[4], Username: user, Credential: pass}
		}
	}
	return IceServer{URLs: u}
}

// ExcludeFromGit keeps the office's own data out of git without touching the project's .gitignore.
func ExcludeFromGit(dir, entry string) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--git-common-dir").Output()
	if err != nil {
		return // not a git repo; nothing to exclude
	}
	gitDir := strings.TrimSpace(string(out))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(dir, gitDir)
	}
	exclude := filepath.Join(gitDir, "info", "exclude")
	cur, _ := os.ReadFile(exclude)
	for _, l := range strings.Split(string(cur), "\n") {
		if t := strings.TrimSpace(l); t == entry || t == strings.TrimSuffix(entry, "/") {
			return
		}
	}
	os.MkdirAll(filepath.Dir(exclude), 0o755)
	sep := ""
	if len(cur) > 0 && !strings.HasSuffix(string(cur), "\n") {
		sep = "\n"
	}
	f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		f.WriteString(sep + entry + "\n")
		f.Close()
	}
}

// HashPassword is scrypt with Node's defaults (N=16384, r=8, p=1), 32 bytes, as the Node office makes it.
func HashPassword(pw string, salt []byte) []byte {
	k, err := scrypt.Key([]byte(pw), salt, 16384, 8, 1, 32)
	if err != nil {
		panic(err) // only for impossible parameters
	}
	return k
}

func isInt(s string) (int, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || strings.TrimSpace(s) == "" || f != math.Trunc(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return int(f), true
}

// jsNumber reads a number the way JavaScript's Number() does for the strings people type: "" is 0.
func jsNumber(s string) (float64, bool) {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0, true
	}
	f, err := strconv.ParseFloat(t, 64)
	return f, err == nil
}

// Load reads the command line (without the program name) and the environment, then the stored
// settings in the office's data folder, making the folder, the session secret and a password if
// they aren't there yet. cwd is where the office was started.
func Load(argv []string, env Env, cwd string) (*Config, error) {
	project := ""
	home := OfficeHome(env)
	homeGiven := env.get("AGENT_OFFICE_HOME") != ""
	projects := ""
	if p := env.get("AGENT_OFFICE_PROJECTS"); p != "" {
		projects, _ = filepath.Abs(p)
	}
	port := 4600
	if n, ok := isInt(env.get("PORT")); ok && n != 0 {
		port = n
	}
	portGiven := ""
	host := "127.0.0.1" // loopback unless asked: an office lets whoever signs in run commands on this machine
	open := env.get("AGENT_OFFICE_NO_OPEN") == "" || env.get("AGENT_OFFICE_NO_OPEN") == "0"
	password := env.get("AGENT_OFFICE_PASSWORD")
	agentCmd := env.get("AGENT_OFFICE_AGENT")
	if agentCmd == "" {
		agentCmd = "claude"
	}
	agentArgs := SplitArgs(env.get("AGENT_OFFICE_AGENT_ARGS"))
	dshProfile := env.get("AGENT_OFFICE_DSH_PROFILE")
	if dshProfile == "" {
		dshProfile = "acp"
	}
	tlsCert, tlsKey := "", ""
	selfSigned, trustProxy, resetPassword := false, false, false
	claimToken := env.get("AGENT_OFFICE_CLAIM_TOKEN")
	budget := env.get("AGENT_OFFICE_BUDGET")
	budgetPause := env.get("AGENT_OFFICE_BUDGET_PAUSE") != "" && env.get("AGENT_OFFICE_BUDGET_PAUSE") != "0"
	maxWorkers := env.get("AGENT_OFFICE_MAX_WORKERS")
	var webhook *string
	if w, ok := env("AGENT_OFFICE_WEBHOOK"); ok {
		webhook = &w // even empty: that turns the webhook off
	}
	city := env.get("AGENT_OFFICE_CITY")
	weather := env.get("AGENT_OFFICE_WEATHER")
	realTimeSky := env.get("AGENT_OFFICE_SKY_CLOCK") == "real"
	ice := []IceServer{{URLs: []string{"stun:stun.l.google.com:19302", "stun:stun1.l.google.com:19302"}}}
	// A container can't take --turn, so the TURN servers come from the environment too.
	for _, u := range strings.Fields(env.get("AGENT_OFFICE_TURN")) {
		ice = append(ice, ParseTurn(u))
	}

	for i := 0; i < len(argv); i++ {
		a := argv[i]
		value := func() (string, error) {
			if i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "--") {
				return "", usage("%s needs a value", a)
			}
			i++
			return argv[i], nil
		}
		var v string
		var err error
		switch a {
		case "-h", "--help":
			return nil, &Exit{Code: 0, Out: shared.Help}
		case "-p", "--port":
			portGiven, err = value()
		case "-H", "--host":
			host, err = value()
		case "--password":
			password, err = value()
		case "--agent":
			agentCmd, err = value()
		case "--agent-args":
			// Its value is flags itself ("--model opus"), so a leading -- doesn't mean the value is missing.
			if i+1 >= len(argv) {
				return nil, usage("%s needs a value", a)
			}
			i++
			agentArgs = SplitArgs(argv[i])
		case "--dsh-profile":
			dshProfile, err = value()
		case "--tls-cert":
			tlsCert, err = value()
		case "--tls-key":
			tlsKey, err = value()
		case "--self-signed":
			selfSigned = true
		case "--trust-proxy":
			trustProxy = true
		case "--claim-token":
			claimToken, err = value()
		case "--reset-password":
			resetPassword = true
		case "--no-open":
			open = false
		case "--turn":
			if v, err = value(); err == nil {
				ice = append(ice, ParseTurn(v))
			}
		case "--budget":
			budget, err = value()
		case "--budget-pause":
			budgetPause = true
		case "--max-workers":
			maxWorkers, err = value()
		case "--webhook":
			if v, err = value(); err == nil {
				webhook = &v
			}
		case "--home":
			if v, err = value(); err == nil {
				home, _ = filepath.Abs(v)
				homeGiven = true
			}
		case "--projects":
			if v, err = value(); err == nil {
				projects, _ = filepath.Abs(v)
			}
		case "--city":
			city, err = value()
		case "--weather":
			weather, err = value()
		case "--real-time-sky":
			realTimeSky = true
		default:
			if strings.HasPrefix(a, "-") {
				return nil, &Exit{Code: 2, Out: "agent-office: unknown option " + a + "\n\n" + shared.Help}
			}
			project = absFrom(cwd, a)
		}
		if err != nil {
			return nil, err
		}
	}
	if portGiven != "" {
		f, ok := jsNumber(portGiven)
		if !ok || f != math.Trunc(f) {
			return nil, usage("invalid --port")
		}
		port = int(f)
	}

	// An office already runs in this project (started here before there were floors): carry on with it.
	if project == "" && !homeGiven && cwd != home && exists(filepath.Join(cwd, ".agent-office", "config.json")) {
		project = cwd
	}
	if project != "" && !exists(project) {
		return nil, usage("directory not found: %s", project)
	}
	dir := home
	projectsDir := home
	if project != "" {
		dir = project
		userHome, _ := os.UserHomeDir()
		projectsDir = filepath.Join(userHome, "agent-office") // new floors never go into a project
	}
	if port <= 0 || port > 65535 {
		return nil, usage("invalid --port")
	}
	budgetUSD := 0.0
	if budget != "" {
		f, ok := jsNumber(strings.TrimPrefix(budget, "$"))
		if !ok || !(f > 0) {
			return nil, usage("--budget needs an amount in dollars, e.g. --budget 20")
		}
		budgetUSD = f
	}
	workerLimit := 0
	if maxWorkers != "" {
		n, ok := isInt(maxWorkers)
		if !ok || n < 1 || n > shared.MaxWorkerLimit {
			return nil, usage("--max-workers needs a whole number from 1 to %d, e.g. --max-workers 6", shared.MaxWorkerLimit)
		}
		workerLimit = n
	}
	weather = strings.ToLower(strings.TrimSpace(weather))
	if weather != "" && !slices.Contains(shared.Weathers, weather) {
		return nil, usage("--weather is one of %s", strings.Join(shared.Weathers, ", "))
	}

	dataDir := filepath.Join(dir, ".agent-office")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	if project != "" {
		ExcludeFromGit(dir, ".agent-office/")
	}

	c := &Config{path: filepath.Join(dataDir, "config.json"), stored: map[string]any{}}
	if b, err := os.ReadFile(c.path); err == nil {
		json.Unmarshal(b, &c.stored) // a broken file counts as a first run, as in the Node office
		if c.stored == nil {
			c.stored = map[string]any{}
		}
	}
	if s, _ := c.stored["secret"].(string); s == "" {
		c.stored["secret"] = randomHex(32)
	}
	if s, _ := c.stored["salt"].(string); s == "" {
		c.stored["salt"] = randomHex(16)
	}
	salt, _ := hex.DecodeString(c.stored["salt"].(string))

	if resetPassword {
		delete(c.stored, "password")
		delete(c.stored, "verifier")
		delete(c.stored, "claimedAt")
		if err := c.save(); err != nil {
			return nil, err
		}
		return nil, &Exit{Code: 0, Out: "agent-office: password forgotten — a new one is generated on the next start\n"}
	}

	var verifier []byte
	generated := false
	if password != "" {
		verifier = HashPassword(password, salt)
	} else {
		generated = true
		if v, _ := c.stored["verifier"].(string); v != "" {
			verifier, _ = hex.DecodeString(v)
			password, _ = c.stored["password"].(string)
		} else {
			// New password (or a legacy plaintext one): keep the plaintext only until it's been shown.
			password, _ = c.stored["password"].(string)
			if password == "" {
				b := make([]byte, 9)
				rand.Read(b)
				password = base64.RawURLEncoding.EncodeToString(b)
			}
			c.stored["password"] = password
			verifier = HashPassword(password, salt)
			c.stored["verifier"] = hex.EncodeToString(verifier)
			delete(c.stored, "claimedAt")
		}
	}
	if err := c.save(); err != nil {
		return nil, err
	}

	var tls *TLS
	if tlsCert != "" || tlsKey != "" {
		if tlsCert == "" || tlsKey == "" {
			return nil, usage("--tls-cert and --tls-key go together")
		}
		cert, err := os.ReadFile(tlsCert)
		if err != nil {
			return nil, err
		}
		key, err := os.ReadFile(tlsKey)
		if err != nil {
			return nil, err
		}
		tls = &TLS{Cert: string(cert), Key: string(key)}
	} else if selfSigned {
		tls = &TLS{} // filled in by EnsureSelfSigned
	}

	c.Dir, c.DataDir, c.ProjectsDir, c.Projects, c.Project = dir, dataDir, projectsDir, projects, project
	c.Host, c.Port, c.Open = host, port, open
	c.Password, c.PasswordGenerated, c.Verifier, c.Salt = password, generated, verifier, salt
	c.Secret = c.stored["secret"].(string)
	c.ClaimToken = claimToken
	_, c.Claimed = c.stored["claimedAt"].(float64)
	c.AgentCmd, c.AgentArgs = agentCmd, agentArgs
	c.DshProfile = strings.TrimSpace(dshProfile)
	if c.DshProfile == "" {
		c.DshProfile = "acp"
	}
	c.TLS, c.TrustProxy, c.IceServers = tls, trustProxy, ice
	c.DeployScript = env.get("AGENT_OFFICE_DEPLOY_SCRIPT")
	c.PublicHost = env.get("AGENT_OFFICE_PUBLIC_HOST")
	c.Tailnet = strings.TrimSuffix(strings.ToLower(env.get("AGENT_OFFICE_TAILSCALE_HOST")), ".")
	c.Budget, c.BudgetPause, c.MaxWorkers, c.Webhook = budgetUSD, budgetPause, workerLimit, webhook
	c.City, c.Weather, c.RealTimeSky = strings.TrimSpace(city), weather, realTimeSky
	return c, nil
}

// MarkClaimed forgets the plaintext password for good once it has been shown.
func (c *Config) MarkClaimed() error {
	c.stored["claimedAt"] = float64(time.Now().UnixMilli())
	delete(c.stored, "password")
	c.Claimed = true
	c.Password = ""
	return c.save()
}

func (c *Config) save() error {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(c.stored); err != nil {
		return err
	}
	return os.WriteFile(c.path, []byte(strings.TrimSuffix(b.String(), "\n")), 0o600)
}

func absFrom(cwd, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(cwd, p)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
