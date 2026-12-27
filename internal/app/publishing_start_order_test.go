// SPDX-License-Identifier: Apache-2.0

package app_test

import (
	"net/http"
	"testing"
)

// A start of a draft space takes the space before its pages, and a link takes both spaces before anything
// else, so neither waits in a circle with whoever changes a file or the tree.

// team is the administrator of the world at work on the guide.
func (s startWorld) team() collabTeam {
	return collabTeam{e: s.e, editor: s.admin, space: s.space, page: s.guide}
}

// worksOffQueue runs the jobs in the queue, in the background.
func (e *env) worksOffQueue() <-chan int {
	return inBackground(func() int {
		for {
			ran, err := e.app.Jobs().RunOnce(e.t.Context())
			if err != nil {
				return http.StatusInternalServerError
			}
			if !ran {
				return http.StatusOK
			}
		}
	})
}

// asksToStart queues a start, with nothing else left in the queue, and gives its job.
func (s startWorld) asksToStart() string {
	s.e.t.Helper()
	s.e.runJobs()
	return s.admin.ok("POST", "/api/v1/spaces/"+s.space+"/publishing/start", s.startBody())["job_id"].(string)
}

func (s startWorld) wantStarted(job string) {
	s.e.t.Helper()
	if got := s.admin.ok("GET", "/api/v1/jobs/"+job, nil); got["status"] != "done" {
		s.e.t.Fatalf("the start did not finish: %v", got)
	}
	s.e.wantRows(1, "SELECT count(*) FROM spaces WHERE id = $1 AND pair_role = 'published'", s.space)
}

// A write that comes while a start holds the pages waits, and then meets the rule of a published space.
func TestAStartAndAWriteInItsSpaceBothEnd(t *testing.T) {
	type write struct {
		name  string
		limit int
		send  func(s startWorld, file string) <-chan int
	}
	writes := []write{
		{"new file", 0, func(s startWorld, _ string) <-chan int { return s.team().uploads("other.txt", "words") }},
		{"new file in a space with a limit", 100, func(s startWorld, _ string) <-chan int { return s.team().uploads("other.txt", "words") }},
		{"page deleted", 0, func(s startWorld, _ string) <-chan int {
			return s.team().posts("DELETE", "/api/v1/pages/"+s.chapter, "")
		}},
	}
	for _, change := range fileChanges {
		writes = append(writes, write{change.name, 0, func(s startWorld, file string) <-chan int { return change.send(s.team(), file) }})
	}
	for _, write := range writes {
		t.Run(write.name, func(t *testing.T) {
			s := newStartWorld(newEnv(t), "SORD")
			file := s.team().twoVersions()
			s.e.sql("UPDATE spaces SET storage_limit_mib = $2 WHERE id = $1", s.space, write.limit)
			job := s.asksToStart()
			// The start holds the pages, and stops before it makes the draft space.
			tx, pid := s.e.holding("LOCK TABLE spaces IN SHARE MODE")
			started := s.e.worksOffQueue()
			starter := s.e.blockedBy(pid)
			written := write.send(s, file)
			s.e.waitsFor(starter, "")
			s.e.letGo(tx)
			awaitStatus(t, started, "the start", http.StatusOK)
			awaitStatus(t, written, "the write", http.StatusConflict)
			s.wantStarted(job)
			s.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND current_version = 2 AND filename = 'part.txt'", file)
			s.e.wantRows(0, "SELECT count(*) FROM attachments WHERE space_id = $1 AND filename = 'other.txt'", s.space)
		})
	}
}

func TestAStartWaitsForAChangeOfAFileThatCameFirst(t *testing.T) {
	for _, change := range fileChanges {
		t.Run(change.name, func(t *testing.T) {
			s := newStartWorld(newEnv(t), "SORD")
			file := s.team().twoVersions()
			job := s.asksToStart()
			tx, pid := s.e.holding(change.stop)
			changed := change.send(s.team(), file)
			changer := s.e.blockedBy(pid)
			started := s.e.worksOffQueue()
			s.e.waitsFor(changer, "")
			s.e.letGo(tx)
			awaitStatus(t, changed, "the change", wentWell...)
			awaitStatus(t, started, "the start", http.StatusOK)
			s.wantStarted(job)
			s.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND (current_version = 3 OR filename = 'new.txt')", file)
		})
	}
}

// The link holds the first space and wants the second, where the file goes. The file moves after the link
// asked for the first space.
func TestALinkOfTwoSpacesAndAFileMoveBetweenThemBothEnd(t *testing.T) {
	s := newStartWorld(newEnv(t), "SORD")
	published, home := s.admin.space("DST")
	s.e.sql("UPDATE spaces SET storage_limit_mib = 100 WHERE id = $1", published)
	tx, pid := s.e.holding("SELECT 1 FROM spaces WHERE id = $1 FOR UPDATE", s.space)
	linked := s.team().posts("POST", "/api/v1/spaces/"+s.space+"/publishing/link", mustJSON(t, map[string]any{"published_space_id": published}))
	s.e.blockedBy(pid)
	moved := s.team().movesFile(s.file, home)
	s.e.awaitWaiting(2)
	s.e.letGo(tx)
	awaitStatus(t, linked, "the link", http.StatusOK, http.StatusCreated)
	awaitStatus(t, moved, "the move", http.StatusConflict)
	s.e.wantRows(1, "SELECT count(*) FROM attachments WHERE id = $1 AND space_id = $2", s.file, s.space)
}
