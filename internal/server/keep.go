package server

import (
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
)

// keepFor is how long waiting jobs outlast a stopped service. An update takes
// seconds. After a longer time nobody may want them any more.
const keepFor = 15 * time.Minute

// kept is waiting.json: the jobs that waited when the service stopped, with
// all it takes to run them.
type kept struct {
	At   time.Time `json:"at"`
	Jobs []keptJob `json:"jobs"`
}

type keptJob struct {
	*Job
	Request Submit `json:"request"`
}

// keep writes the waiting jobs down for the next service and takes them off the
// list. The lock must be held.
func (s *Server) keep() error {
	k := kept{At: time.Now()}
	for _, j := range s.leaving { // stopped twice
		k.Jobs = append(k.Jobs, keptJob{j, j.req})
	}
	for _, j := range s.sorted() {
		if j.State == Queued && j.Parent == 0 { // an agent ends with the service
			k.Jobs = append(k.Jobs, keptJob{j, j.req})
		}
	}
	if len(k.Jobs) == len(s.leaving) {
		return nil
	}
	if err := config.WriteJSON(config.Path("waiting.json"), k); err != nil {
		return err
	}
	for _, j := range k.Jobs[len(s.leaving):] {
		delete(s.jobs, j.ID)
		s.leaving = append(s.leaving, j.Job)
	}
	s.saveActive()
	return nil
}

// takeBack puts the jobs that keep wrote down back in the queue, except those
// that known says are newer elsewhere.
func (s *Server) takeBack(known map[int]bool) {
	var k kept
	for range 10 {
		b, err := os.ReadFile(config.Path("waiting.json"))
		if err == nil {
			json.Unmarshal(b, &k)
		}
		if err == nil || errors.Is(err, os.ErrNotExist) {
			break
		}
		time.Sleep(100 * time.Millisecond) // a virus scanner has it
	}
	now := time.Now()
	for _, o := range k.Jobs {
		j := o.Job
		if j == nil || j.ID <= 0 || j.State != Queued {
			continue
		}
		s.nextID = max(s.nextID, j.ID+1)
		if known[j.ID] {
			continue
		}
		j.Waiters, j.Why, j.Place = 0, "", 0
		if age := now.Sub(k.At); age < 0 || age > keepFor {
			j.State, j.Exit, j.Ended, j.Note = Lost, 75, now, "papercrane was stopped while this job waited"
			s.record(j)
			continue
		}
		j.req, j.lastSeen = o.Request, now
		s.jobs[j.ID] = j
	}
}

// Forget deletes the file of waiting jobs. It holds the environment of each
// command, so it goes as soon as it has been read.
func Forget() {
	for range 10 {
		if err := os.Remove(config.Path("waiting.json")); err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}
