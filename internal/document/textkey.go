// SPDX-License-Identifier: Apache-2.0

package document

import "github.com/google/uuid"

// TextKey is a document as a string that two texts share when they say the same: the ids of
// tasks are left out, which the server gives and a shared draft may not carry (spec 127).
func TextKey(n Node) (string, error) {
	raw, err := Marshal(n)
	if err != nil {
		return "", err
	}
	// Parsed again, so the ids are taken from a copy.
	copied, err := Parse(raw)
	if err != nil {
		return "", err
	}
	forgetTaskIDs(&copied)
	raw, err = Marshal(copied)
	return string(raw), err
}

func forgetTaskIDs(n *Node) {
	if n.Type == TypeTaskItem {
		delete(n.Attrs, "id")
	}
	for i := range n.Content {
		forgetTaskIDs(&n.Content[i])
	}
}

// CarryTaskIDs gives the tasks of to that have no id the id of the same task in from, so a task
// stays the same task from one automatic version to the next and nobody is told about it again.
// Tasks are matched by their words first, then by their order among those left.
func CarryTaskIDs(from Node, to *Node) {
	old := Tasks(from)
	used := map[uuid.UUID]bool{}
	var open []*Node
	collectTasks(to, func(c *Node) {
		if id, ok := taskID(*c); ok {
			used[id] = true
			return
		}
		open = append(open, c)
	})
	left := open[:0]
	for _, c := range open {
		words := Tasks(*c)[0].Text
		if id := firstUnused(old, used, func(t Task) bool { return t.Text == words }); id != uuid.Nil {
			setTaskID(c, id, used)
			continue
		}
		left = append(left, c)
	}
	for _, c := range left {
		if id := firstUnused(old, used, func(Task) bool { return true }); id != uuid.Nil {
			setTaskID(c, id, used)
		}
	}
}

func collectTasks(n *Node, visit func(*Node)) {
	if n.Type == TypeTaskItem {
		visit(n)
	}
	for i := range n.Content {
		collectTasks(&n.Content[i], visit)
	}
}

func firstUnused(old []Task, used map[uuid.UUID]bool, matches func(Task) bool) uuid.UUID {
	for _, t := range old {
		if t.ID != uuid.Nil && !used[t.ID] && matches(t) {
			return t.ID
		}
	}
	return uuid.Nil
}

func setTaskID(n *Node, id uuid.UUID, used map[uuid.UUID]bool) {
	if n.Attrs == nil {
		n.Attrs = map[string]any{}
	}
	n.Attrs["id"] = id.String()
	used[id] = true
}
