package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
)

// object is a JSON object that keeps its key order, so editing settings.json
// leaves the rest of the file as the user wrote it.
type object struct {
	keys []string
	vals map[string]json.RawMessage
}

func parse(b []byte) (*object, error) {
	o := &object{vals: map[string]json.RawMessage{}}
	d := json.NewDecoder(bytes.NewReader(b))
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('{') {
		return nil, errors.New("expected a JSON object")
	}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		o.set(k.(string), v)
	}
	_, err = d.Token()
	return o, err
}

func (o *object) set(k string, v json.RawMessage) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *object) del(k string) {
	delete(o.vals, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			return
		}
	}
}

func (o *object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(raw(k))
		b.WriteByte(':')
		b.Write(o.vals[k])
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func raw(v any) json.RawMessage {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v)
	return bytes.TrimSpace(b.Bytes())
}

func ours(entry json.RawMessage) bool {
	var e struct {
		Hooks []struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"hooks"`
	}
	if json.Unmarshal(entry, &e) != nil || len(e.Hooks) != 1 {
		return false
	}
	h := e.Hooks[0]
	return strings.Contains(strings.ToLower(h.Command), "papercrane") && len(h.Args) == 1 && h.Args[0] == "hook"
}

// Installed returns the program that the hook in a settings file starts, or "",
// and whether all hooks are turned off there.
func Installed(path string) (exe string, off bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	var s struct {
		Off   bool `json:"disableAllHooks"`
		Hooks struct {
			PreToolUse []json.RawMessage
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(b), "\ufeff")), &s); err != nil {
		return "", false, err
	}
	for _, e := range s.Hooks.PreToolUse {
		if ours(e) {
			var h struct{ Hooks []struct{ Command string } }
			json.Unmarshal(e, &h)
			exe = h.Hooks[0].Command
		}
	}
	return exe, s.Off, nil
}

// Edit adds the hook to a Claude Code settings file, or removes it when exe is
// empty. It keeps a backup next to the file and returns its path.
func Edit(path, exe string) (backup string, err error) {
	b, err := os.ReadFile(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return "", err
	}
	if missing {
		if exe == "" {
			return "", nil
		}
		b = []byte("{}")
	}
	fail := func(err error) (string, error) {
		return "", fmt.Errorf("%s wasn't changed: %w", path, err)
	}
	top, err := parse([]byte(strings.TrimPrefix(string(b), "\ufeff")))
	if err != nil {
		return fail(err)
	}
	hooks := &object{vals: map[string]json.RawMessage{}}
	if v, ok := top.vals["hooks"]; ok {
		if hooks, err = parse(v); err != nil {
			return fail(err)
		}
	}
	var list, keep []json.RawMessage
	if v, ok := hooks.vals["PreToolUse"]; ok {
		if err := json.Unmarshal(v, &list); err != nil {
			return fail(err)
		}
	}
	for _, e := range list {
		if !ours(e) {
			keep = append(keep, e)
		}
	}
	if exe != "" {
		keep = append(keep, raw(map[string]any{
			"matcher": "Bash|PowerShell",
			"hooks":   []any{map[string]any{"type": "command", "command": exe, "args": []string{"hook"}, "timeout": 20}},
		}))
	}
	if len(keep) > 0 {
		hooks.set("PreToolUse", raw(keep))
	} else {
		hooks.del("PreToolUse")
	}
	if len(hooks.keys) > 0 {
		top.set("hooks", raw(hooks))
	} else {
		top.del("hooks")
	}
	var text bytes.Buffer
	if err := json.Indent(&text, raw(top), "", "  "); err != nil {
		return fail(err)
	}
	if !missing {
		backup = path + ".papercrane-backup-" + time.Now().Format("20060102-150405")
		if err := config.WriteFile(backup, b); err != nil {
			return "", err
		}
	}
	return backup, config.WriteFile(path, append(text.Bytes(), '\n'))
}
