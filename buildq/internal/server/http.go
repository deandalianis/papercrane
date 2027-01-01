package server

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/deandalianis/buildq/internal/config"
	"github.com/deandalianis/buildq/internal/proc"
)

//go:embed page.html
var page []byte

// Version is shown by the command line and the status page.
const Version = "1.4.0"

// Event is one line of a job's output stream.
type Event struct {
	Job      *Job   `json:"job,omitempty"`
	Position int    `json:"position,omitempty"`
	Out      []byte `json:"out,omitempty"`
}

// State is everything the status page shows.
type State struct {
	Version  string        `json:"version"`
	Config   config.Config `json:"config"`
	Error    string        `json:"error,omitempty"`
	Cores    int           `json:"cores"`
	TotalGB  float64       `json:"total_gb"`
	FreeGB   float64       `json:"free_gb"`
	CPUBusy  float64       `json:"cpu_busy"`
	Active   []Job         `json:"active"`
	History  []Job         `json:"history"`
	CapWorks bool          `json:"cap_works"`
	Budget   config.Budget `json:"budget"`
	VMGB     float64       `json:"vm_gb"`
	VMCores  float64       `json:"vm_cores"`
	Saved    savings       `json:"saved"`
	Seen     []string      `json:"seen"` // listed programs that run now
	Flaky    []Flaky       `json:"flaky"`
}

func randomHex() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Token returns the secret that lets local commands talk to the service.
func Token() (string, error) {
	path := config.Path("token")
	b, err := os.ReadFile(path)
	if err == nil && len(b) >= 32 {
		return strings.TrimSpace(string(b)), nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	t := randomHex()
	return t, config.WriteFile(path, []byte(t))
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// guard admits the command line (token) and the status page (cookie). The page
// can view and control jobs but can't submit commands.
func (s *Server) guard(tokenOnly bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if equal(r.Header.Get("Authorization"), "Bearer "+s.token) {
			next(w, r)
			return
		}
		c, err := r.Cookie("buildq")
		ok := !tokenOnly && err == nil && equal(c.Value, s.session)
		if r.Method != http.MethodGet && r.Header.Get("Origin") != "http://"+r.Host {
			ok = false
		}
		if !ok {
			http.Error(w, "Open this page with: buildq ui", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		v = map[string]string{"error": err.Error()}
	}
	json.NewEncoder(w).Encode(v)
}

func body(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(v)
}

// Handler builds the HTTP interface.
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "buildq "+Version) })
	m.HandleFunc("GET /login", s.login)
	m.HandleFunc("GET /{$}", s.guard(false, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(page)
	}))
	m.HandleFunc("POST /api/login-code", s.guard(true, func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		c := randomHex()
		s.codes[c] = time.Now().Add(time.Minute)
		reply(w, map[string]string{"code": c}, nil)
	}))
	m.HandleFunc("POST /api/submit", s.guard(true, func(w http.ResponseWriter, r *http.Request) {
		var q Submit
		if err := body(r, &q); err != nil {
			reply(w, nil, err)
			return
		}
		id, joined, err := s.Add(q)
		reply(w, map[string]any{"id": id, "joined": joined}, err)
	}))
	m.HandleFunc("POST /api/repeat", s.guard(true, func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Key string }
		if err := body(r, &q); err != nil {
			reply(w, nil, err)
			return
		}
		p, ok := s.Repeat(q.Key)
		reply(w, map[string]any{"found": ok, "job": p.Job, "minutes": int(time.Since(p.At).Minutes())}, nil)
	}))
	m.HandleFunc("GET /api/programs", s.guard(false, func(w http.ResponseWriter, r *http.Request) { reply(w, openPrograms(), nil) }))
	m.HandleFunc("GET /api/jobs/{id}/stream", s.guard(true, s.stream))
	m.HandleFunc("GET /api/jobs/{id}/log", s.guard(false, s.log))
	m.HandleFunc("POST /api/jobs/{id}/{action}", s.guard(false, s.action))
	m.HandleFunc("GET /api/state", s.guard(false, func(w http.ResponseWriter, r *http.Request) { reply(w, s.State(), nil) }))
	m.HandleFunc("POST /api/settings", s.guard(false, s.settings))
	m.HandleFunc("POST /api/shutdown", s.guard(true, func(w http.ResponseWriter, r *http.Request) {
		err := s.Stop(r.URL.Query().Get("force") == "1")
		reply(w, map[string]bool{"ok": true}, err)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Refuse other host names, so a web page can't reach us through DNS tricks.
		if h, _, _ := net.SplitHostPort(r.Host); h != "127.0.0.1" && h != "localhost" {
			http.Error(w, "unknown host", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		m.ServeHTTP(w, r)
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	s.mu.Lock()
	until, ok := s.codes[code]
	delete(s.codes, code)
	s.mu.Unlock()
	if !ok || time.Now().After(until) {
		http.Error(w, "This link was already used. Run again: buildq ui", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "buildq", Value: s.session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 30 * 86400})
	// A page that moves on by itself keeps the SameSite=Strict cookie working.
	w.Header().Set("Content-Type", "text/html")
	fmt.Fprint(w, `<!doctype html><meta http-equiv="refresh" content="0;url=/"><title>buildq</title>`)
}

// State returns a snapshot for the page and `buildq status`.
func (s *Server) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := State{Version: Version, Config: s.cfg, Error: s.cfgError, Cores: runtime.NumCPU(),
		TotalGB: float64(s.sys.TotalRAM) / proc.GB, FreeGB: float64(s.sys.FreeRAM) / proc.GB, CPUBusy: s.busy,
		Active: []Job{}, History: []Job{}, CapWorks: runtime.GOOS == "windows" && s.warning == "",
		Budget: s.budget, VMGB: float64(s.vm.RAM) / proc.GB, VMCores: s.vmRate, Saved: s.saved, Seen: []string{}, Flaky: s.current()}
	for _, p := range s.cfg.Programs {
		if s.seen[strings.TrimSuffix(strings.ToLower(p.Name), ".exe")] {
			st.Seen = append(st.Seen, p.Name)
		}
	}
	if st.Error == "" {
		st.Error = s.warning
	}
	for _, j := range s.sorted() {
		st.Active = append(st.Active, *j)
	}
	for i := len(s.history) - 1; i >= 0 && len(st.History) < 100; i-- {
		st.History = append(st.History, *s.history[i])
	}
	return st
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	var q struct {
		CPU          *float64        `json:"cpu"`
		RAMGB        *float64        `json:"ram_gb"`
		MinFreeRAMGB *float64        `json:"min_free_ram_gb"`
		Paused       *bool           `json:"paused"`
		AllProjects  *bool           `json:"all_projects"`
		Mode         *string         `json:"mode"`
		Away         *config.Amount  `json:"away"`
		AwayMinutes  *int            `json:"away_minutes"`
		Program      *config.Program `json:"program"`
		DropProgram  string          `json:"drop_program"`
		DetectGames  *bool           `json:"detect_games"`
		NotGame      string          `json:"not_game"`
		IsGame       string          `json:"is_game"`
		Normal       *config.Amount  `json:"normal"`
		Gaming       *config.Amount  `json:"gaming"`
		ReuseMinutes *int            `json:"reuse_minutes"`
		Enable       string          `json:"enable"`
		Disable      string          `json:"disable"`
	}
	if err := body(r, &q); err != nil {
		reply(w, nil, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfgError != "" {
		reply(w, nil, errors.New("fix this first, so your edits aren't lost: "+s.cfgError))
		return
	}
	old := s.cfg
	s.cfg.Programs = append([]config.Program{}, old.Programs...)
	// CPU and RAM change whichever budget is in force right now.
	cpu, ram, free := &s.cfg.CPU, &s.cfg.RAMGB, &s.cfg.MinFreeRAMGB
	switch s.budget.Kind {
	case "gaming":
		cpu, ram, free = &s.cfg.Gaming.CPU, &s.cfg.Gaming.RAMGB, &s.cfg.Gaming.MinFreeRAMGB
	case "away":
		cpu, ram, free = &s.cfg.Away.CPU, &s.cfg.Away.RAMGB, &s.cfg.Away.MinFreeRAMGB
	case "manual":
		cpu, ram, free = &s.cfg.Manual.CPU, &s.cfg.Manual.RAMGB, &s.cfg.Manual.MinFreeRAMGB
	case "program":
		for i := range s.cfg.Programs {
			if config.SameProgram(s.cfg.Programs[i].Name, s.budget.Name) {
				cpu, ram = &s.cfg.Programs[i].CPU, &s.cfg.Programs[i].RAMGB
			}
		}
	}
	if q.CPU != nil {
		*cpu = min(*q.CPU, float64(runtime.NumCPU()))
	}
	if q.RAMGB != nil {
		*ram = *q.RAMGB
	}
	if q.Mode != nil {
		s.cfg.Mode = strings.ToLower(strings.TrimSpace(*q.Mode))
	}
	if q.Away != nil {
		s.cfg.Away = *q.Away
		s.cfg.Away.CPU = min(s.cfg.Away.CPU, float64(runtime.NumCPU()))
	}
	if q.Gaming != nil {
		s.cfg.Gaming = *q.Gaming
		s.cfg.Gaming.CPU = min(s.cfg.Gaming.CPU, float64(runtime.NumCPU()))
	}
	if q.Normal != nil {
		s.cfg.CPU, s.cfg.RAMGB, s.cfg.MinFreeRAMGB = min(q.Normal.CPU, float64(runtime.NumCPU())), q.Normal.RAMGB, q.Normal.MinFreeRAMGB
	}
	if n := strings.TrimSpace(q.NotGame); n != "" {
		s.cfg.NotGames = append(slices.Clone(s.cfg.NotGames), n)
	}
	if n := strings.TrimSpace(q.IsGame); n != "" {
		s.cfg.NotGames = slices.DeleteFunc(slices.Clone(s.cfg.NotGames), func(g string) bool { return config.SameProgram(g, n) })
	}
	if q.AwayMinutes != nil {
		s.cfg.AwayMinutes = *q.AwayMinutes
	}
	if q.DetectGames != nil {
		s.cfg.DetectGames = *q.DetectGames
	}
	if q.ReuseMinutes != nil {
		s.cfg.ReuseMinutes = *q.ReuseMinutes
	}
	if q.Program != nil || q.DropProgram != "" {
		name := q.DropProgram
		if q.Program != nil {
			name = strings.TrimSpace(q.Program.Name)
		}
		keep, at := []config.Program{}, -1
		for _, p := range s.cfg.Programs {
			if config.SameProgram(p.Name, name) {
				at = len(keep)
				continue
			}
			keep = append(keep, p)
		}
		if q.Program != nil {
			p := *q.Program
			p.Name = name
			if p.RAMGB == 0 {
				p.RAMGB = s.cfg.Gaming.RAMGB
			}
			if at < 0 {
				at = len(keep)
			}
			keep = slices.Insert(keep, at, p)
		} else if at < 0 {
			reply(w, nil, fmt.Errorf("%s isn't on the list", name))
			return
		}
		s.cfg.Programs = keep
	}
	if q.MinFreeRAMGB != nil {
		*free = *q.MinFreeRAMGB
	}
	if q.Paused != nil {
		s.cfg.Paused = *q.Paused
	}
	if q.AllProjects != nil {
		s.cfg.AllProjects = *q.AllProjects
	}
	for _, p := range []string{q.Enable, q.Disable} {
		if p == "" {
			continue
		}
		list := []string{}
		for _, e := range s.cfg.Projects {
			if !config.Same(e, p) {
				list = append(list, e)
			}
		}
		if p == q.Enable {
			list = append(list, p)
		}
		s.cfg.Projects = list
	}
	if err := s.save(); err != nil {
		s.cfg = old
		reply(w, nil, err)
		return
	}
	s.applyCaps()
	s.poke()
	reply(w, s.cfg, nil)
}

func (s *Server) action(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	if j == nil {
		reply(w, nil, fmt.Errorf("job %d isn't active", id))
		return
	}
	switch a := r.PathValue("action"); a {
	case "cancel":
		s.cancel(j, "cancelled by the user")
	case "bump", "hold", "release":
		if j.State != Queued {
			reply(w, nil, fmt.Errorf("job %d has already started", id))
			return
		}
		switch a {
		case "bump":
			top := 0
			for _, o := range s.jobs {
				top = max(top, o.Priority)
			}
			j.Priority, j.Held = top+1, false
		case "hold":
			j.Held = true
		case "release":
			j.Held = false
		}
	default:
		reply(w, nil, fmt.Errorf("unknown action %q", a))
		return
	}
	s.poke()
	reply(w, map[string]bool{"ok": true}, nil)
}

func (s *Server) log(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	b, err := Everything(id, 512<<10)
	if err != nil {
		http.Error(w, "This job has no log.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(b)
}

// stream follows a job until it ends. With output=0 it only reports states.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	s.mu.Lock()
	j := s.find(id)
	if j == nil {
		s.mu.Unlock()
		http.Error(w, fmt.Sprintf("There is no job %d.", id), http.StatusNotFound)
		return
	}
	j.Waiters++
	j.lastSeen = time.Now()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		j.Waiters--
		j.lastSeen = time.Now()
		s.mu.Unlock()
	}()
	enc := json.NewEncoder(w)
	send := func(e Event) bool {
		if enc.Encode(e) != nil {
			return false
		}
		return http.NewResponseController(w).Flush() == nil
	}
	output := r.URL.Query().Get("output") != "0"
	var f *os.File
	defer func() {
		if f != nil {
			f.Close()
		}
	}()
	seen := ""
	buf := make([]byte, 64<<10)
	for {
		s.mu.Lock()
		snap, pos := *j, s.position(j)
		s.mu.Unlock()
		if output && snap.State != Queued {
			if f == nil {
				f, _ = os.Open(logPath(id))
			}
			for f != nil {
				n, _ := f.Read(buf)
				if n == 0 {
					break
				}
				if !send(Event{Out: buf[:n]}) {
					return
				}
			}
		}
		if k := fmt.Sprint(snap.State, pos, snap.Why); k != seen || snap.done() {
			seen = k
			if !send(Event{Job: &snap, Position: pos}) || snap.done() {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (s *Server) position(j *Job) int {
	if j.State != Queued {
		return 0
	}
	pos := 1
	for _, o := range s.jobs {
		if o.State == Queued && !o.Held && (o.Priority > j.Priority || o.Priority == j.Priority && o.ID < j.ID) {
			pos++
		}
	}
	return pos
}

// Serve listens on localhost until Stop is called.
func Serve(exe string) error {
	token, err := Token()
	if err != nil {
		return err
	}
	cfg, _ := config.Load(config.Default(float64(proc.ReadSystem().TotalRAM) / proc.GB))
	// Take the port first: it also guarantees a single service.
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.Port))
	if err != nil {
		return err
	}
	s, err := New(exe, token)
	if err != nil {
		return err
	}
	h := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		s.Loop()
		// Let running jobs end and waiting agents hear about it.
		for i := 0; i < 50; i++ {
			s.mu.Lock()
			n := len(s.jobs)
			s.mu.Unlock()
			if n == 0 {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		time.Sleep(500 * time.Millisecond)
		h.Close()
	}()
	if err := h.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

type openProgram struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

// openPrograms lists programs with a window, for the picker on the page.
func openPrograms() []openProgram {
	names := map[int]string{}
	for _, p := range proc.Processes() {
		names[p.PID] = p.Name
	}
	hide := map[string]bool{"": true, "explorer.exe": true, "applicationframehost.exe": true, "textinputhost.exe": true, "systemsettings.exe": true, "shellexperiencehost.exe": true, "searchhost.exe": true}
	got, out := map[string]bool{}, []openProgram{}
	for _, w := range proc.Windows() {
		n := names[w.PID]
		if k := strings.ToLower(n); !hide[k] && !got[k] {
			got[k] = true
			out = append(out, openProgram{n, w.Title})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}
