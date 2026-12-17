package office

// The sky over the office and its holiday theme (src/server/sky.ts and theme.ts). With --city, where
// the office is and its weather follow that city's live forecast from open-meteo.com (free, no key
// needed). Without one, the office sits in the host's time zone and the weather wanders by itself,
// one spell after another, with snow only in winter. --weather pins it either way. ⚙️ Settings picks
// the sky's clock (sky.clock, in sky-clock.json) and the holiday theme (theme.set, in theme.json).

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

func init() {
	handle(map[string]handler{
		"sky.clock": skyClock,
		"theme.set": themeSet,
	})
}

const forecastEvery = 15 * time.Minute

// forecastRetry is after a forecast that didn't come: soon at first (a network still waking up),
// then every couple of minutes.
var forecastRetry = []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute}

type wmo struct {
	weather   protocol.Weather
	intensity float64
}

// wmoCodes is the WMO weather codes open-meteo reports, as our weather and how hard it's coming down.
var wmoCodes = map[int]wmo{
	0: {"clear", 0}, 1: {"clear", 0}, 2: {"cloudy", 0.4}, 3: {"cloudy", 1}, 45: {"fog", 0.8}, 48: {"fog", 1},
	51: {"rain", 0.2}, 53: {"rain", 0.3}, 55: {"rain", 0.4}, 56: {"rain", 0.3}, 57: {"rain", 0.45},
	61: {"rain", 0.45}, 63: {"rain", 0.7}, 65: {"rain", 1}, 66: {"rain", 0.5}, 67: {"rain", 0.9},
	71: {"snow", 0.35}, 73: {"snow", 0.65}, 75: {"snow", 1}, 77: {"snow", 0.3},
	80: {"rain", 0.5}, 81: {"rain", 0.75}, 82: {"rain", 1}, 85: {"snow", 0.6}, 86: {"snow", 1},
	95: {"storm", 0.8}, 96: {"storm", 1}, 99: {"storm", 1},
}

func fromWmo(code int) wmo {
	if w, ok := wmoCodes[code]; ok {
		return w
	}
	return wmo{"cloudy", 0.5}
}

var weathers = []protocol.Weather{"clear", "cloudy", "rain", "storm", "snow", "fog"}

// wander is the next spell of made-up weather: likelier to stay as it is, snow only in winter,
// storms in summer. month is 0 for January.
func wander(prev protocol.Weather, month int, south bool) wmo {
	if south {
		month += 6
	}
	season := (month%12 + 1) / 3 % 4 // 0 winter, 1 spring, 2 summer, 3 autumn
	odds := [][]float64{{30, 25, 10, 0, 25, 10}, {40, 25, 20, 5, 0, 10}, {55, 15, 15, 10, 0, 5}, {35, 25, 25, 3, 0, 12}}[season]
	w := append([]float64(nil), odds...)
	total := 0.0
	for i, v := range w {
		if weathers[i] == prev && v > 0 {
			w[i] += 25
		}
		total += w[i]
	}
	r := rand.Float64() * total
	weather := protocol.Weather("clear")
	for i, v := range w {
		weather = weathers[i]
		if r -= v; r < 0 {
			break
		}
	}
	if weather == "clear" {
		return wmo{weather, 0}
	}
	return wmo{weather, math.Round((0.35+rand.Float64()*0.65)*100) / 100}
}

// pinned is weather set with --weather, coming down fairly hard.
func pinned(weather string) wmo {
	if weather == "clear" {
		return wmo{"clear", 0}
	}
	return wmo{protocol.Weather(weather), 0.8}
}

// guessPlace is where the host's time zone puts the office: the hemisphere from when the clocks
// change, the longitude from the zone (src/shared/sun.ts).
func guessPlace(now time.Time) (lat, lon float64) {
	y := now.Year()
	_, jan := time.Date(y, 1, 1, 0, 0, 0, 0, time.Local).Zone()
	_, jul := time.Date(y, 7, 1, 0, 0, 0, 0, time.Local).Zone()
	lat = 40
	if jan > jul {
		lat = -34
	}
	return lat, float64(min(jan, jul)/60) / 60 * 15
}

func utcOffsetOf(now time.Time) float64 {
	_, off := now.Zone()
	return float64(off / 60)
}

type skyPlace struct {
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	Name      string  `json:"name"`
	City      string  `json:"city,omitzero"`
	UtcOffset float64 `json:"utcOffset"`
}

// skyKeeper keeps the sky; its own lock guards it. Changes from its timers go to onChange, which is
// called with nothing locked.
type skyKeeper struct {
	city, weather        string
	placeFile, clockFile string
	onChange             func(protocol.SkyState)

	mu       sync.Mutex
	state    protocol.SkyState
	realTime bool
	place    *skyPlace
	timer    *time.Timer
	warned   bool
	misses   int
	stopped  bool
}

func newSky(city, weather string, realTime bool, dataDir string, onChange func(protocol.SkyState)) *skyKeeper {
	s := &skyKeeper{city: city, weather: weather, placeFile: filepath.Join(dataDir, "sky-place.json"), clockFile: filepath.Join(dataDir, "sky-clock.json"), onChange: onChange, realTime: realTime}
	var clock struct{ RealTime *bool }
	if raw, err := os.ReadFile(s.clockFile); err == nil && json.Unmarshal(raw, &clock) == nil && clock.RealTime != nil {
		s.realTime = *clock.RealTime
	}
	now := time.Now()
	lat, lon := guessPlace(now)
	w := wander("", int(now.Month())-1, lat < 0)
	if weather != "" {
		w = pinned(weather)
	} else if city != "" {
		w = pinned("clear")
	}
	// The city where the last forecast put it, so a restart is already there before the next one comes.
	if known := s.knownPlace(); known != nil {
		s.place = known
		name := known.Name
		s.state = protocol.SkyState{Lat: known.Lat, Lon: known.Lon, UtcOffset: known.UtcOffset, Weather: w.weather, Intensity: w.intensity, City: &name}
	} else {
		s.state = protocol.SkyState{Lat: lat, Lon: lon, UtcOffset: utcOffsetOf(now), Weather: w.weather, Intensity: w.intensity}
	}
	s.state = s.withClock(s.state)
	return s
}

func (s *skyKeeper) knownPlace() *skyPlace {
	if s.city == "" {
		return nil
	}
	raw, err := os.ReadFile(s.placeFile)
	var p skyPlace
	if err != nil || json.Unmarshal(raw, &p) != nil || p.City != s.city || p.Name == "" {
		return nil
	}
	return &p
}

func (s *skyKeeper) withClock(st protocol.SkyState) protocol.SkyState {
	st.RealTime = nil
	if s.realTime {
		yes := true
		st.RealTime = &yes
	}
	return st
}

func (s *skyKeeper) get() protocol.SkyState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *skyKeeper) start() {
	if s.city != "" {
		go s.forecast()
	} else {
		s.mu.Lock()
		s.later(time.Duration(20+rand.Float64()*30)*time.Minute, s.drift)
		s.mu.Unlock()
	}
}

func (s *skyKeeper) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	if s.timer != nil {
		s.timer.Stop()
	}
}

// later runs fn after d; s.mu is held.
func (s *skyKeeper) later(d time.Duration, fn func()) {
	if s.stopped {
		return
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(d, fn)
}

// set changes the sky; s.mu is held. It says whether it changed.
func (s *skyKeeper) set(next protocol.SkyState) bool {
	next = s.withClock(next)
	if reflect.DeepEqual(next, s.state) {
		return false
	}
	s.state = next
	return true
}

// setClock picks the sky's clock: the real time of day, or a whole day and night every hour. It
// says whether that changed anything.
func (s *skyKeeper) setClock(real bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.realTime = real
	// It still changes for now if it can't be kept.
	_ = os.WriteFile(s.clockFile, fmt.Appendf(nil, `{"realTime":%t}`, real), 0o600)
	return s.set(s.state)
}

func (s *skyKeeper) changed(ok bool) {
	if ok && s.onChange != nil {
		s.onChange(s.get())
	}
}

// drift is made-up weather: a new spell every 20–50 minutes, in the host's time zone.
func (s *skyKeeper) drift() {
	s.mu.Lock()
	now := time.Now()
	lat, lon := guessPlace(now)
	w := wander(s.state.Weather, int(now.Month())-1, lat < 0)
	if s.weather != "" {
		w = pinned(s.weather)
	}
	ok := s.set(protocol.SkyState{Lat: lat, Lon: lon, UtcOffset: utcOffsetOf(now), Weather: w.weather, Intensity: w.intensity})
	s.later(time.Duration(20+rand.Float64()*30)*time.Minute, s.drift)
	s.mu.Unlock()
	s.changed(ok)
}

var coordsRe = regexp.MustCompile(`^\s*(-?\d+(?:\.\d+)?)\s*,\s*(-?\d+(?:\.\d+)?)\s*$`)

var skyClient = &http.Client{Timeout: 10 * time.Second}

func getJSON(u string, v any) error {
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	req.Header.Set("User-Agent", "agent-office")
	res, err := skyClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(v)
}

// locate finds "Berlin", "Paris, France", "Portland, Oregon" or "52.52,13.41": nil when there's no such place.
func locate(city string) (*skyPlace, error) {
	if m := coordsRe.FindStringSubmatch(city); m != nil {
		lat, _ := strconv.ParseFloat(m[1], 64)
		lon, _ := strconv.ParseFloat(m[2], 64)
		return &skyPlace{Lat: lat, Lon: lon, Name: strings.TrimSpace(city)}, nil
	}
	parts := strings.Split(city, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	where := strings.ToLower(strings.Join(parts[1:], " "))
	var data struct {
		Results []map[string]any `json:"results"`
	}
	if err := getJSON("https://geocoding-api.open-meteo.com/v1/search?name="+url.QueryEscape(parts[0])+"&count=10&language=en&format=json", &data); err != nil {
		return nil, err
	}
	var hit map[string]any
	if where != "" {
		for _, h := range data.Results {
			for _, k := range []string{"country", "country_code", "admin1"} {
				if s, ok := h[k].(string); ok && strings.Contains(where, strings.ToLower(s)) && hit == nil {
					hit = h
				}
			}
		}
	}
	if hit == nil && len(data.Results) > 0 {
		hit = data.Results[0]
	}
	lat, ok1 := hit["latitude"].(float64)
	lon, ok2 := hit["longitude"].(float64)
	if !ok1 || !ok2 {
		return nil, nil
	}
	var name []string
	for _, k := range []string{"name", "country"} {
		if s, _ := hit[k].(string); s != "" {
			name = append(name, s)
		}
	}
	return &skyPlace{Lat: lat, Lon: lon, Name: strings.Join(name, ", ")}, nil
}

func (s *skyKeeper) forecast() {
	ok, err := s.tryForecast()
	s.mu.Lock()
	if err != nil {
		if !s.warned {
			log.Printf("agent-office: no weather for %s yet (%v); trying again shortly", s.city, err)
		}
		s.warned = true
		s.later(forecastRetry[min(s.misses, len(forecastRetry)-1)], s.forecast)
		s.misses++
	}
	s.mu.Unlock()
	s.changed(ok)
}

func (s *skyKeeper) tryForecast() (bool, error) {
	s.mu.Lock()
	place := s.place
	s.mu.Unlock()
	if place == nil {
		p, err := locate(s.city)
		if err != nil {
			return false, err
		}
		if p == nil {
			log.Printf(`agent-office: couldn't find the city "%s"; the weather is made up instead`, s.city)
			s.city = ""
			s.drift()
			return false, nil
		}
		place = p
	}
	var f struct {
		Current struct {
			Temp *float64 `json:"temperature_2m"`
			Code *float64 `json:"weather_code"`
		} `json:"current"`
		UtcOffsetSeconds *float64 `json:"utc_offset_seconds"`
	}
	u := fmt.Sprintf("https://api.open-meteo.com/v1/forecast?latitude=%v&longitude=%v&current=temperature_2m,weather_code&timezone=auto", place.Lat, place.Lon)
	if err := getJSON(u, &f); err != nil {
		return false, err
	}
	if f.Current.Code == nil {
		return false, fmt.Errorf("no current weather in the forecast")
	}
	w := fromWmo(int(*f.Current.Code))
	if s.weather != "" {
		w = pinned(s.weather)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.place = place
	utcOffset := s.state.UtcOffset
	if f.UtcOffsetSeconds != nil {
		utcOffset = math.Round(*f.UtcOffsetSeconds / 60)
	}
	name := place.Name
	next := protocol.SkyState{Lat: place.Lat, Lon: place.Lon, UtcOffset: utcOffset, Weather: w.weather, Intensity: w.intensity, City: &name}
	if f.Current.Temp != nil {
		t := math.Round(*f.Current.Temp)
		next.Temp = &t
	}
	ok := s.set(next)
	if s.warned {
		log.Printf("agent-office: the weather for %s came through", name)
	}
	s.warned, s.misses = false, 0
	// Only a head start for the next restart.
	_ = writeJSON(s.placeFile, skyPlace{Lat: place.Lat, Lon: place.Lon, Name: name, City: s.city, UtcOffset: utcOffset})
	s.later(forecastEvery, s.forecast)
	return ok, nil
}

func skyClock(o *Office, c *Client, msg Msg) {
	real := msg["real"] == true
	if st := o.sky.get(); real == (st.RealTime != nil && *st.RealTime) {
		return
	}
	if o.sky.setClock(real) {
		o.broadcast(skyMsg{"sky", o.sky.get()}, "", false)
	}
	if real {
		o.toastAll("🕰️ "+c.peer.Name+" put the sky on the real time of day", "info")
	} else {
		o.toastAll("⏩ "+c.peer.Name+" set the sky to a whole day every hour", "info")
	}
}

type skyMsg struct {
	T     string            `json:"t"`
	State protocol.SkyState `json:"state"`
}

type savedTheme struct {
	Pick protocol.ThemePick `json:"pick"`
	By   string             `json:"by"`
	At   float64            `json:"at"`
}

// themes keeps the building's holiday theme, picked in ⚙️ Settings by anyone (theme.json); o.mu guards it.
type themes struct {
	file  string
	saved *savedTheme
	told  string
}

var themePicks = []protocol.ThemePick{"auto", "halloween", "christmas", "off"}

func openThemes(dataDir string) *themes {
	t := &themes{file: filepath.Join(dataDir, "theme.json")}
	var s map[string]any
	if raw, err := os.ReadFile(t.file); err == nil && json.Unmarshal(raw, &s) == nil {
		if pick, ok := s["pick"].(string); ok && containsPick(pick) {
			t.saved = &savedTheme{protocol.ThemePick(pick), "someone", 0}
			if by, ok := s["by"].(string); ok {
				t.saved.By = by
			}
			if at, ok := s["at"].(float64); ok {
				t.saved.At = at
			}
		}
	}
	return t
}

func containsPick(p string) bool {
	for _, q := range themePicks {
		if string(q) == p {
			return true
		}
	}
	return false
}

func (t *themes) state(utcOffset float64) protocol.ThemeState {
	s := protocol.ThemeState{Pick: "auto"}
	if t.saved != nil {
		s.Pick, s.By, s.At = t.saved.Pick, &t.saved.By, &t.saved.At
	}
	switch s.Pick {
	case "auto":
		s.Active = calendarTheme(time.Now(), utcOffset)
	case "off":
	default:
		active := protocol.Theme(s.Pick)
		s.Active = &active
	}
	return s
}

func (o *Office) themeState() protocol.ThemeState { return o.themes.state(o.sky.get().UtcOffset) }

// themeNews tells everyone the theme, when something changed: the pick, or the calendar under
// "auto" (or the office's clock moved it).
func (o *Office) themeNews() {
	state := o.themeState()
	key := string(encode(state))
	if key == o.themes.told {
		return
	}
	o.themes.told = key
	o.broadcast(themeMsg{"theme", state}, "", false)
}

type themeMsg struct {
	T     string              `json:"t"`
	State protocol.ThemeState `json:"state"`
}

func themeSet(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	pick, _ := msg["pick"].(string)
	if !containsPick(pick) || protocol.ThemePick(pick) == o.themeState().Pick {
		return
	}
	o.themes.saved = &savedTheme{protocol.ThemePick(pick), who, nowMs()}
	_ = writeJSON(o.themes.file, o.themes.saved)
	o.themeNews()
	switch pick {
	case "halloween":
		o.toastAll("🎃 "+who+" dressed the office up for Halloween", "info")
	case "christmas":
		o.toastAll("🎄 "+who+" dressed the office up for Christmas", "info")
	case "off":
		o.toastAll(who+" took the holiday decorations down", "info")
	default:
		season := ""
		switch a := o.themeState().Active; {
		case a != nil && *a == "halloween":
			season = " (it's Halloween 🎃 season)"
		case a != nil:
			season = " (it's Christmas 🎄 season)"
		}
		o.toastAll("📅 "+who+" set the decorations to follow the calendar"+season, "info")
	}
}
