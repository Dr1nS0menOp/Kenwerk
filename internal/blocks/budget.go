// SPDX-License-Identifier: Apache-2.0

package blocks

// budget is what the blocks of one request may still cost. Without one, nothing is counted.
type budget struct {
	// cost counts the blocks, the people looked up by name and the included pages.
	cost int
	// bytes is the JSON of the answers.
	bytes int
	// memory is what the texts of included pages may take while they are read, put together and written.
	memory int
}

// memoryPerByte is the most memory a byte of a stored document takes: the bytes themselves, the tree
// they are parsed into, the copy of it with the pages inside, and the JSON of the answer. Small blocks
// with attributes take the most.
const memoryPerByte = 20

// takePage takes one included page off, and says whether it may still be read.
func (b *budget) takePage() bool {
	if b == nil {
		return true
	}
	if b.cost <= 0 {
		return false
	}
	b.cost--
	return true
}

// longestDocument is how many bytes a document may have to be read now, or nil for no limit.
func (b *budget) longestDocument() *int {
	if b == nil {
		return nil
	}
	longest := b.memory / memoryPerByte
	return &longest
}

// takeDocument takes off what a document of this many bytes costs.
func (b *budget) takeDocument(size int) {
	if b != nil {
		b.memory -= size * memoryPerByte
	}
}
