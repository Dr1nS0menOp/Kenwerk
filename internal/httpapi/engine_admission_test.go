// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"testing"
	"time"
)

// A file of the office engine may take minutes to come in. However many do, people find every place to
// save and to read free.
func TestTheFilesOfTheEngineTakeNoPlaceOfThePeopleWhoSave(t *testing.T) {
	const contents = "/wopi/files/x/contents"
	a := quickAdmission(8)
	a.transfers.patience = 50 * time.Millisecond
	files, people := newHold(), newHold()
	engine, main := a.engineMiddleware(files), a.middleware(people)
	if n := a.transfers.size(); n != 2 {
		t.Fatalf("%d files at once, want a quarter of 8", n)
	}
	saving := fill(t, engine, http.MethodPost, contents, 1, files.in)
	reading := fill(t, engine, http.MethodGet, contents, 1, files.in)
	if !refusedWithin(engine, http.MethodPost, contents, 5*time.Second) {
		// Not an error to go on from: a file in a place of the people would leave fill waiting for it.
		t.Fatal("the engine sends more files at once than its places")
	}
	if a.overloaded() || a.peopleWait() {
		t.Error("the files of the engine count as people who wait")
	}
	saves := fill(t, main, http.MethodPost, "/api/v1/pages", a.gates[classSave].size(), people.in)
	reads := fill(t, main, http.MethodGet, "/api/v1/pages/x", a.gates[classRead].size(), people.in)
	// What holds no file takes the places every call takes.
	if !refusedWithin(engine, http.MethodPost, "/wopi/files/x", 5*time.Second) {
		t.Error("a lock was let in while no place to save was free")
	}
	close(files.release)
	close(people.release)
	saving.Wait()
	reading.Wait()
	saves.Wait()
	reads.Wait()
}
