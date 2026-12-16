// Package accounts is everyone's own sign-in, in .agent-office/accounts.json, as src/server/accounts.ts
// keeps it: named accounts made from single-use invite links, and whether the shared office password
// still works alongside them. The Node office, the Go one and `agent-office accounts` all read and
// write the same file, so it's read again whenever it changes.
package accounts

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/kritnambutt/agent-office/internal/config"
)

const (
	NameMax     = 24
	PasswordMin = 8
	passwordMax = 512
	inviteTTL   = 7 * 24 * time.Hour
	maxInvites  = 100
	RoleAdmin   = "admin"
	RoleMember  = "member"
)

// Account is one person's own sign-in.
type Account struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Role       string  `json:"role"`
	Hash       string  `json:"hash"` // scrypt(password, salt), hex
	Salt       string  `json:"salt"`
	CreatedAt  float64 `json:"createdAt"`
	CreatedBy  string  `json:"createdBy"`
	LastSeenAt float64 `json:"lastSeenAt,omitzero"`
}

// Invite is a single-use link that makes an account.
type Invite struct {
	ID        string  `json:"id"`
	Token     string  `json:"token"`
	Name      string  `json:"name,omitzero"`
	Role      string  `json:"role"`
	CreatedBy string  `json:"createdBy"`
	CreatedAt float64 `json:"createdAt"`
	ExpiresAt float64 `json:"expiresAt"`
}

type saved struct {
	Accounts []Account `json:"accounts"`
	Invites  []Invite  `json:"invites"`
	// Missing means on: offices from before accounts keep working with their password.
	SharedPassword *bool `json:"sharedPassword,omitempty"`
}

// Accounts is the accounts file of one office.
type Accounts struct {
	mu         sync.Mutex
	data       saved
	file       string
	stamp      string
	unreadable bool // the file is there but broken: never write over it
}

// New reads dataDir/accounts.json, if there is one.
func New(dataDir string) *Accounts {
	a := &Accounts{file: filepath.Join(dataDir, "accounts.json")}
	a.sync()
	return a
}

var (
	controlRe = regexp.MustCompile(`\p{C}`)
	spaceRe   = regexp.MustCompile(`\s+`)
)

// CleanName collapses whitespace and drops control characters, so "Ada" and " Ada\u200b" are one name.
func CleanName(v string) string {
	s := controlRe.ReplaceAllString(v, "")
	s = strings.TrimFunc(jsSpaces(s), unicode.IsSpace)
	return jsSlice(s, NameMax)
}

// jsSpaces is JavaScript's /\s+/g → " ", which also takes the Unicode spaces RE2's \s doesn't.
func jsSpaces(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		if unicode.IsSpace(r) || r == 0xFEFF {
			if !in {
				b.WriteByte(' ')
			}
			in = true
			continue
		}
		in = false
		b.WriteRune(r)
	}
	return spaceRe.ReplaceAllString(b.String(), " ")
}

// jsSlice is JavaScript's s.slice(0, n): n UTF-16 code units, not bytes or runes.
func jsSlice(s string, n int) string {
	units := 0
	for i, r := range s {
		w := len(utf16.Encode([]rune{r}))
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// sameName compares names as localeCompare with sensitivity "accent" does: case doesn't count.
func sameName(a, b string) bool { return strings.EqualFold(a, b) }

func hashPassword(pw string, salt []byte) []byte { return config.HashPassword(pw, salt) }

func digest(s string) []byte {
	d := sha256.Sum256([]byte(s))
	return d[:]
}

func now() float64 { return float64(time.Now().UnixMilli()) }

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// SharedPassword says whether the shared office password still lets people in.
func (a *Accounts) SharedPassword() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	return a.data.SharedPassword == nil || *a.data.SharedPassword
}

// Any says whether anyone has an account yet.
func (a *Accounts) Any() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	return len(a.data.Accounts) > 0
}

// Get is the account with this id.
func (a *Accounts) Get(id string) *Account {
	if id == "" {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	for i := range a.data.Accounts {
		if a.data.Accounts[i].ID == id {
			acc := a.data.Accounts[i]
			return &acc
		}
	}
	return nil
}

func (a *Accounts) byName(name string) *Account {
	n := CleanName(name)
	if n == "" {
		return nil
	}
	for i := range a.data.Accounts {
		if sameName(a.data.Accounts[i].Name, n) {
			acc := a.data.Accounts[i]
			return &acc
		}
	}
	return nil
}

// Check is the account for a name and password, or nil. It takes as long either way.
func (a *Accounts) Check(name, password string) *Account {
	a.mu.Lock()
	a.sync()
	acc := a.byName(name)
	a.mu.Unlock()
	salt := make([]byte, 16)
	rand.Read(salt)
	if acc != nil {
		salt, _ = hex.DecodeString(acc.Salt)
	}
	derived := hashPassword(jsSlice(password, passwordMax), salt)
	if acc == nil {
		return nil
	}
	want, _ := hex.DecodeString(acc.Hash)
	if subtle.ConstantTimeCompare(derived, want) != 1 {
		return nil
	}
	return acc
}

// MakeInvite makes a single-use invite link, or says why it can't.
func (a *Accounts) MakeInvite(by, role, name string) (*Invite, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	a.dropExpired()
	n := CleanName(name)
	if name != "" && n == "" {
		return nil, "That name has no letters in it"
	}
	if n != "" {
		if taken := a.nameTaken(n, ""); taken != "" {
			return nil, taken
		}
	}
	if len(a.data.Invites) >= maxInvites {
		return nil, "Too many open invites — cancel some first"
	}
	tok := make([]byte, 24)
	rand.Read(tok)
	t := now()
	if role != RoleAdmin {
		role = RoleMember
	}
	inv := Invite{ID: randomHex(5), Token: base64.RawURLEncoding.EncodeToString(tok), Name: n, Role: role, CreatedBy: by, CreatedAt: t, ExpiresAt: t + float64(inviteTTL.Milliseconds())}
	a.data.Invites = append(a.data.Invites, inv)
	a.save()
	return &inv, ""
}

// FindInvite is the open invite for a link's token.
func (a *Accounts) FindInvite(token string) *Invite {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.findInvite(token)
}

func (a *Accounts) findInvite(token string) *Invite {
	a.sync()
	a.dropExpired()
	if token == "" {
		return nil
	}
	want := digest(token)
	for i := range a.data.Invites {
		if subtle.ConstantTimeCompare(digest(a.data.Invites[i].Token), want) == 1 {
			inv := a.data.Invites[i]
			return &inv
		}
	}
	return nil
}

// Join uses up an invite: makes the account and returns it, or says what's wrong.
func (a *Accounts) Join(token, name, password string) (*Account, string) {
	inv := a.FindInvite(token)
	if inv == nil {
		return nil, "This invite link has expired or was already used. Ask for a new one."
	}
	n := inv.Name
	if n == "" {
		n = CleanName(name)
	}
	if n == "" {
		return nil, "Pick a name"
	}
	if units(password) < PasswordMin {
		return nil, fmt.Sprintf("Pick a password of at least %d characters", PasswordMin)
	}
	if units(password) > passwordMax {
		return nil, "That password is too long"
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	derived := hashPassword(password, salt)
	// Hashing took a moment: someone else may have used the link or taken the name meanwhile.
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	i := -1
	for j := range a.data.Invites {
		if a.data.Invites[j].ID == inv.ID {
			i = j
		}
	}
	if i < 0 {
		return nil, "This invite link was just used. Ask for a new one."
	}
	if taken := a.nameTaken(n, inv.ID); taken != "" {
		return nil, taken
	}
	acc := Account{ID: randomHex(8), Name: n, Role: inv.Role, Hash: hex.EncodeToString(derived), Salt: hex.EncodeToString(salt), CreatedAt: now(), CreatedBy: inv.CreatedBy}
	a.data.Invites = append(a.data.Invites[:i], a.data.Invites[i+1:]...)
	a.data.Accounts = append(a.data.Accounts, acc)
	a.save()
	return &acc, ""
}

func units(s string) int { return len(utf16.Encode([]rune(s))) }

func (a *Accounts) nameTaken(n, exceptInvite string) string {
	for _, acc := range a.data.Accounts {
		if sameName(acc.Name, n) {
			return "There's already an account called " + n
		}
	}
	for _, v := range a.data.Invites {
		if v.ID != exceptInvite && v.Name != "" && sameName(v.Name, n) {
			return n + " already has an open invite"
		}
	}
	return ""
}

func (a *Accounts) dropExpired() {
	t := now()
	keep := a.data.Invites[:0:0]
	for _, v := range a.data.Invites {
		if v.ExpiresAt > t {
			keep = append(keep, v)
		}
	}
	if len(keep) == len(a.data.Invites) {
		return
	}
	a.data.Invites = keep
	a.save()
}

func stampOf(file string) string {
	st, err := os.Stat(file)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", st.ModTime().UnixNano(), st.Size())
}

// sync reads the file again when something else (the other office, `accounts`) changed it.
func (a *Accounts) sync() {
	stamp := stampOf(a.file)
	if stamp == a.stamp {
		return
	}
	a.stamp = stamp
	if stamp == "" {
		a.data = saved{Accounts: []Account{}, Invites: []Invite{}}
		a.unreadable = false
		return
	}
	b, err := os.ReadFile(a.file)
	var s struct {
		Accounts       []json.RawMessage `json:"accounts"`
		Invites        []json.RawMessage `json:"invites"`
		SharedPassword *bool             `json:"sharedPassword"`
	}
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		a.unreadable = true
		log.Printf("agent-office: couldn't read %s: %v", a.file, err)
		return
	}
	data := saved{Accounts: []Account{}, Invites: []Invite{}}
	for _, raw := range s.Accounts {
		var acc Account
		var probe struct{ ID, Hash any }
		if json.Unmarshal(raw, &probe) == nil && isString(probe.ID) && isString(probe.Hash) && json.Unmarshal(raw, &acc) == nil {
			data.Accounts = append(data.Accounts, acc)
		}
	}
	for _, raw := range s.Invites {
		var inv Invite
		var probe struct{ Token any }
		if json.Unmarshal(raw, &probe) == nil && isString(probe.Token) && json.Unmarshal(raw, &inv) == nil {
			data.Invites = append(data.Invites, inv)
		}
	}
	if s.SharedPassword != nil && !*s.SharedPassword {
		off := false
		data.SharedPassword = &off
	}
	a.data = data
	a.unreadable = false
}

func isString(v any) bool {
	_, ok := v.(string)
	return ok
}

func (a *Accounts) save() {
	if a.unreadable {
		log.Printf("agent-office: not saving accounts over %s, which couldn't be read — fix or move it", a.file)
		return
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(a.data)
	// Written whole and renamed into place, so nobody reads half a file.
	tmp := fmt.Sprintf("%s.%d.tmp", a.file, os.Getpid())
	if err := os.WriteFile(tmp, []byte(strings.TrimSuffix(b.String(), "\n")), 0o600); err != nil {
		log.Printf("agent-office: couldn't save %s: %v", a.file, err)
		return
	}
	if err := os.Rename(tmp, a.file); err != nil {
		log.Printf("agent-office: couldn't save %s: %v", a.file, err)
		return
	}
	a.stamp = stampOf(a.file)
}

// Seen notes that the account just came into the office.
func (a *Accounts) Seen(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	for i := range a.data.Accounts {
		if a.data.Accounts[i].ID == id {
			a.data.Accounts[i].LastSeenAt = now()
			a.save()
			return
		}
	}
}

// Info is an account as admins see it: everything but its password, and whether it's in the office now.
type Info struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Role       string  `json:"role"`
	CreatedAt  float64 `json:"createdAt"`
	CreatedBy  string  `json:"createdBy"`
	LastSeenAt float64 `json:"lastSeenAt,omitzero"`
	Online     bool    `json:"online"`
}

// State is every account and open invite, for admins; online says who's in the office.
type State struct {
	Accounts       []Info   `json:"accounts"`
	Invites        []Invite `json:"invites"`
	SharedPassword bool     `json:"sharedPassword"`
}

// State is what admins see of the accounts, with the ones in online marked as in the office.
func (a *Accounts) State(online map[string]bool) State {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sync()
	a.dropExpired()
	s := State{Accounts: []Info{}, Invites: append([]Invite{}, a.data.Invites...), SharedPassword: a.data.SharedPassword == nil || *a.data.SharedPassword}
	for _, acc := range a.data.Accounts {
		s.Accounts = append(s.Accounts, Info{ID: acc.ID, Name: acc.Name, Role: acc.Role, CreatedAt: acc.CreatedAt, CreatedBy: acc.CreatedBy, LastSeenAt: acc.LastSeenAt, Online: online[acc.ID]})
	}
	return s
}
