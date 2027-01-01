package server

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/report"
)

// A job has one log with what its command printed. When the command pipes a
// build into filters such as tail, a second log has everything the build
// itself printed.
func logPath(id int) string  { return config.Path("logs", fmt.Sprintf("%d.log", id)) }
func fullPath(id int) string { return config.Path("logs", fmt.Sprintf("%d.full.log", id)) }

func removeLogs(id int) {
	os.Remove(logPath(id))
	os.Remove(fullPath(id))
}

func logSize(id int) (n int64) {
	for _, p := range []string{logPath(id), fullPath(id)} {
		if st, err := os.Stat(p); err == nil {
			n += st.Size()
		}
	}
	return n
}

// readEnough is how much of a log's end is read to explain a failure.
const readEnough = 16 << 20

// Tail reads the last n bytes of what a job's command printed.
func Tail(id int, n int64) ([]byte, error) { return tail(logPath(id), n) }

func tail(path string, n int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > n {
		head := make([]byte, 2)
		f.ReadAt(head, 0)
		f.Seek(-(n &^ 1), io.SeekEnd)
		b, err := io.ReadAll(f)
		if utf16le(head) {
			b = decode(append(head, b...))
		}
		return b, err
	}
	b, err := io.ReadAll(f)
	return decode(b), err
}

func utf16le(b []byte) bool { return len(b) > 1 && b[0] == 0xff && b[1] == 0xfe }

// decode turns the UTF-16 that Windows PowerShell writes into UTF-8.
func decode(b []byte) []byte {
	if !utf16le(b) {
		return b
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 2; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
	}
	return []byte(string(utf16.Decode(u)))
}

// Everything reads the last n bytes of all that a job printed, before any
// filters.
func Everything(id int, n int64) ([]byte, error) {
	own, err := Tail(id, n)
	full, e := tail(fullPath(id), n)
	if e != nil {
		return own, err
	}
	return append(full, beside(own, full)...), nil
}

// cut reports whether Everything leaves something out at this size.
func cut(id int, n int64) bool {
	for _, p := range []string{logPath(id), fullPath(id)} {
		if st, err := os.Stat(p); err == nil && st.Size() > n {
			return true
		}
	}
	return false
}

// beside returns the lines that went around the pipe, such as errors. Lines that
// a filter only shortened or numbered are known already.
func beside(own, full []byte) []byte {
	var known []string
	for _, l := range bytes.Split(full, []byte("\n")) {
		known = append(known, string(bytes.TrimRight(l, "\r")))
	}
	slices.Sort(known)
	has := func(l string) bool {
		i, _ := slices.BinarySearch(known, l)
		return i < len(known) && strings.HasPrefix(known[i], l)
	}
	var out []byte
	for _, b := range bytes.Split(own, []byte("\n")) {
		if l := string(bytes.TrimRight(b, "\r")); !has(l) && !has(numbered.ReplaceAllString(l, "")) {
			out = append(append(out, l...), '\n')
		}
	}
	if len(out) > 0 && len(full) > 0 && full[len(full)-1] != '\n' {
		out = append([]byte("\n"), out...)
	}
	return out
}

var numbered = regexp.MustCompile(`^\s*\d+[:-]`) // by grep -n

// CopyLog writes a job's log to w: what its command printed, or with all set,
// everything from before any filters.
func CopyLog(w io.Writer, id int, all bool) error {
	path := logPath(id)
	if all {
		if _, err := os.Stat(fullPath(id)); err == nil {
			if logSize(id) <= 2*readEnough {
				b, err := Everything(id, 2*readEnough)
				if err == nil {
					_, err = w.Write(b)
				}
				return err
			}
			path = fullPath(id)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}

// Explain decides what the caller of a finished job gets to read: all of the
// command's own output, and text to add. seen means the output was already
// shown while the job ran. command prints the full log.
func Explain(j *Job, command string, seen bool) (whole bool, text string) {
	broken := j.State == Cancelled || j.State == Lost || j.Exit != 0 && !j.Filtered || j.Hidden != 0 || j.Suspect
	if !broken {
		return !seen, ""
	}
	b, _ := Tail(j.ID, readEnough)
	own, all := string(b), string(b)
	piped := false
	if _, err := os.Stat(fullPath(j.ID)); err == nil {
		b, _ = Everything(j.ID, readEnough)
		all, piped = string(b), true
		if j.Suspect {
			b, _ = tail(fullPath(j.ID), readEnough)
			all = string(b)
		}
	}
	if !piped && report.Short(own) {
		return !seen, ""
	}
	note := ""
	if logSize(j.ID) > readEnough {
		note = fmt.Sprintf("Only the last %d MB of this log were searched.\n\n", readEnough>>20)
	}
	if !piped || !seen && !report.Short(own) {
		text, ok := report.Render(all, command, !seen)
		if !ok {
			return !seen, ""
		}
		return false, note + text
	}
	// The caller asked for this part of the output. Add what it lacks.
	if text, ok := report.Render(all, command, false); ok && !report.Shows(own, all) {
		return !seen, note + text
	} else if !ok && !report.SameEnd(own, all) {
		return !seen, note + report.End(all, command)
	}
	return !seen, "Full log: " + command + "\n"
}

// failedTests names the tests that failed in a job, and says whether the names
// are more than a guess. copied limits it to output from before a pipe.
func failedTests(id int, copied bool) (names []string, sure bool) {
	b, err := Everything(id, readEnough)
	if copied {
		b, err = tail(fullPath(id), readEnough)
	}
	if err != nil {
		return nil, false
	}
	found := report.Parse(string(b))
	names = report.Tests(found)
	const most = 50
	names = names[:min(len(names), most)]
	for i, n := range names {
		names[i] = strings.ToValidUTF8(n[:min(len(n), 200)], "")
	}
	return names, report.Sure(found)
}
