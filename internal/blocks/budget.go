// SPDX-License-Identifier: Apache-2.0

package blocks

import (
	"errors"

	"github.com/kenwerk/kenwerk/internal/document"
)

// budget is what the blocks of one request may still cost.
type budget struct {
	// cost counts the blocks, the people looked up by name and the included pages.
	cost int
	// bytes is the JSON of the answers.
	bytes int
	// memory is what the texts of included pages may take while they are read, put together and written.
	memory int
	// whole says that a block is given whole or not at all: it ends at the first page that does not fit.
	whole bool
}

// errPastBudget ends a block that is given whole or not at all.
var errPastBudget = errors.New("the block shows more of other pages than one request reads")

// requestMemory is the memory of one request, about 2 MB of stored text of included pages.
const requestMemory = 40 << 20

// blockPages is how many pages one block asked for by itself may show inside each other.
const blockPages = 200

// memoryPerByte is the most memory a byte of a stored document takes: the bytes themselves, the tree
// they are parsed into, the copies of it with the pages inside and with the blanks filled, and the
// JSON of the answer. Small blocks with attributes take the most.
const memoryPerByte = 20

// takePage takes one included page off, and says whether it may still be read.
func (b *budget) takePage() bool {
	if b.cost <= 0 {
		return false
	}
	b.cost--
	return true
}

// leaveOut gives the words that stand in the place of a page that does not fit.
func (b *budget) leaveOut(why string) ([]document.Node, error) {
	if b.whole {
		return nil, errPastBudget
	}
	return messageBlock(why), nil
}

// longestDocument is how many bytes a document may have to be read now.
func (b *budget) longestDocument() int { return b.memory / memoryPerByte }

// takeDocument takes off what a document of this many bytes costs.
func (b *budget) takeDocument(size int) { b.memory -= size * memoryPerByte }
