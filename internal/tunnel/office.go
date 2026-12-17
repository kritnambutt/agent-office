package tunnel

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kritnambutt/agent-office/internal/auth"
	"github.com/kritnambutt/agent-office/internal/relay"
)

const timeout = 10 * time.Second

// Office is the office as `agent-office tunnel` reaches it: through an SSH tunnel on localhost,
// or at its own address.
type Office struct {
	Secure   bool
	Hostname string
	Port     int
	// Origin is its address as a browser has it, e.g. http://localhost:4600.
	Origin string
	// Host is the Host the office expects from someone who came to it by that address.
	Host string
	// Local says that's this computer's own address (an SSH tunnel, or an office running here).
	Local bool
	// Token is the session this client is signed in with ("" until it is).
	Token string

	client *http.Client
}

// NewOffice is the office at u; insecure takes a certificate nobody vouches for (--self-signed).
func NewOffice(u *url.URL, insecure bool) *Office {
	o := &Office{Secure: u.Scheme == "https", Hostname: strings.Trim(u.Hostname(), "[]"), Host: u.Host}
	o.Port, _ = strconv.Atoi(u.Port())
	if o.Port == 0 {
		o.Port = 80
		if o.Secure {
			o.Port = 443
		}
	}
	o.Origin = u.Scheme + "://" + u.Host
	name := u.Hostname()
	if strings.Contains(name, ":") {
		name = "[" + name + "]" // as a browser has it
	}
	o.Local = relay.LoopbackName.MatchString(name)
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: insecure}
	o.client = &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return o
}

// Address is where to connect: host:port.
func (o *Office) Address() string { return net.JoinHostPort(o.Hostname, strconv.Itoa(o.Port)) }

// Transport is the connections everything sent to the office goes over, kept open between requests.
func (o *Office) Transport() http.RoundTripper { return o.client.Transport }

// Cookie is the Cookie header that signs a request in, after whatever cookies theirs already has.
// The office names its cookie after its port when the Host has one, so both names go along.
func (o *Office) Cookie(theirs string) string {
	mine := fmt.Sprintf("%s=%s; %s_%d=%s", auth.CookieName, o.Token, auth.CookieName, o.Port, o.Token)
	if theirs != "" {
		return theirs + "; " + mine
	}
	return mine
}

// Close drops the connections it keeps open.
func (o *Office) Close() { o.client.CloseIdleConnections() }

type answer struct {
	status int
	header http.Header
	body   []byte
}

func (o *Office) call(method, path string, body any) (answer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, o.Origin+path, rd)
	if err != nil {
		return answer{}, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if o.Token != "" {
		req.Header.Set("Cookie", o.Cookie(""))
	}
	res, err := o.client.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	return answer{res.StatusCode, res.Header, b}, err
}

// Up says whether an office answers there.
func (o *Office) Up() bool {
	r, err := o.call("GET", "/api/health", nil)
	if err != nil || r.status != 200 {
		return false
	}
	var h struct{ OK any }
	return json.Unmarshal(r.body, &h) == nil && h.OK == true
}

// LoginOptions is which fields its sign-in asks for: a name when there are accounts, the shared
// password while it's on.
func (o *Office) LoginOptions() (accounts, shared bool, err error) {
	r, err := o.call("GET", "/api/login", nil)
	if err != nil {
		return false, false, err
	}
	var v map[string]any
	_ = json.Unmarshal(r.body, &v)
	return v["accounts"] == true, v["shared"] != false, nil
}

// SignIn signs in: why it didn't work, or "" when it did (and Token is set).
func (o *Office) SignIn(name, password string) (string, error) {
	r, err := o.call("POST", "/api/login", map[string]string{"name": name, "password": password})
	if err != nil {
		return "", err
	}
	if r.status != 200 {
		var v struct{ Error string }
		if json.Unmarshal(r.body, &v) == nil && v.Error != "" {
			return v.Error, nil
		}
		return fmt.Sprintf("Sign-in failed (%d)", r.status), nil
	}
	re := regexp.MustCompile("^" + auth.CookieName + `(?:_\d+)?=([^;]+)`)
	for _, c := range r.header.Values("Set-Cookie") {
		if m := re.FindStringSubmatch(c); m != nil {
			o.Token, _ = url.QueryUnescape(m[1])
			return "", nil
		}
	}
	return "The office didn't answer with a session", nil
}

// Forward is a worker's web server, as the client shows it in its terminal.
type Forward struct {
	Port    int    `json:"port"`
	Title   string `json:"title"`
	Command string `json:"command"`
	Worker  string `json:"worker,omitempty"`
	Floor   string `json:"floor,omitempty"`
}

var (
	errSignedOut = errors.New("signed out")
	errOld       = errors.New("old office")
)

// Forwards is the workers' web servers: errSignedOut when the session isn't good (any more),
// errOld when the office is a version from before it could say, another error when it can't be
// reached.
func (o *Office) Forwards() ([]Forward, error) {
	r, err := o.call("GET", relay.ForwardsPath, nil)
	if err != nil {
		return nil, err
	}
	if r.status == 401 || r.status == 302 {
		return nil, errSignedOut
	}
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if r.status != 200 || json.Unmarshal(r.body, &list) != nil || list.Items == nil {
		if r.status == 200 || r.status == 404 {
			return nil, errOld
		}
		return nil, fmt.Errorf("the office answered %d", r.status)
	}
	out := []Forward{}
	for _, raw := range list.Items {
		var f Forward
		if json.Unmarshal(raw, &f) == nil && f.Port > 0 && f.Port < 65536 {
			out = append(out, f)
		}
	}
	return out, nil
}
