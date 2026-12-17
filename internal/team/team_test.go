package team

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeHelper keeps the team in a file, as deploy/provision.sh's helper keeps authorized_keys.
const fakeHelper = `#!/bin/sh
db="$(dirname "$0")/team.txt"
touch "$db"
case "$1" in
fingerprint) echo SHA256:abc ;;
list) cat "$db" ;;
add) keys=$(grep -c ssh-) ; [ "$keys" = 0 ] && exit 65 ; echo "$2 $keys" >> "$db" ; echo "$keys" ;;
remove) grep -q "^$2 " "$db" || exit 66 ; grep -v "^$2 " "$db" > "$db.new" ; mv "$db.new" "$db" ;;
esac
`

func TestTeam(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "helper")
	if err := os.WriteFile(helper, []byte(fakeHelper), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_OFFICE_TEAM_HELPER", helper)
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ada.keys":
			w.Write([]byte("ssh-ed25519 AAAA one\nssh-rsa BBBB two\n"))
		case "/empty.keys":
		case "/odd.keys":
			w.Write([]byte("ecdsa-sk weird\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()

	if s := New("", 4600, "").State(); s.Unavailable == nil || !strings.HasPrefix(*s.Unavailable, "Invites work on") {
		t.Fatalf("no public host: %+v", s)
	}
	if s := New("", 4600, "box.ts.net").State(); s.Unavailable != nil || *s.Tailnet != "box.ts.net" {
		t.Fatalf("tailnet: %+v", s)
	}
	if got := New("1.2.3.4:2222", 4600, "").SSH(); got != "ssh://office@1.2.3.4:2222" {
		t.Fatal(got)
	}
	if got := New("1.2.3.4:22", 4600, "").SSH(); got != "office@1.2.3.4" {
		t.Fatal(got)
	}

	tm := New("box.example", 4600, "")
	tm.KeysURL = func(u string) string { return gh.URL + "/" + u + ".keys" }
	if tm.SSH() != "office@box.example" {
		t.Fatal(tm.SSH())
	}
	for in, want := range map[string]string{
		"bad name!": `"bad name!" isn't a GitHub username`,
		"nobody":    "There's no GitHub user called nobody",
		"empty":     "empty has no SSH keys on GitHub — they can add one at github.com/settings/keys",
		"odd":       "None of odd's GitHub keys are a type SSH accepts here",
	} {
		if _, _, err := tm.Invite(in); err != want {
			t.Errorf("Invite(%q) = %q, want %q", in, err, want)
		}
	}
	if name, keys, err := tm.Invite("@ada"); err != "" || name != "ada" || keys != 2 {
		t.Fatalf("invite ada: %q %v %q", name, keys, err)
	}
	s := tm.State()
	if s.Error != nil || len(s.Members) != 1 || s.Members[0].Name != "ada" || s.Members[0].Keys != 2 || *s.Fingerprint != "SHA256:abc" || *s.Ssh != "office@box.example" {
		t.Fatalf("state: %+v", s)
	}
	if err := tm.Remove("bob"); err != "bob isn't invited" {
		t.Fatal(err)
	}
	if err := tm.Remove("../x"); err != `"../x" isn't a teammate name` {
		t.Fatal(err)
	}
	if err := tm.Remove("ada"); err != "" {
		t.Fatal(err)
	}
	if s := tm.State(); len(s.Members) != 0 {
		t.Fatalf("after remove: %+v", s)
	}
}
