// SPDX-License-Identifier: Apache-2.0

package db_test

import (
	"strings"
	"testing"

	"github.com/kenwerk/kenwerk/internal/db"
)

// A module that keeps something for each class of work asks Classes for the list, so a class added
// later is never left out. The names say which values are classes: any other value reads class(n).
func TestClassesListsEveryClassOfWorkOnce(t *testing.T) {
	listed := db.Classes()
	for i := 0; ; i++ {
		class := db.Class(i)
		named := !strings.HasPrefix(class.String(), "class(")
		if i < len(listed) {
			if listed[i] != class || !named {
				t.Fatalf("place %d holds %s, want the class %s", i, listed[i], class)
			}
			continue
		}
		if named {
			t.Fatalf("the class %s is not in the list", class)
		}
		return
	}
}
