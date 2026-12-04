package glance

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"slices"
)

// The complete captured source graph is already bounded to 4 MiB. Limit
// the changed subset independently so journal size and descriptor use stay bounded.
const configEditMaxFiles = 8

type configEditChange struct {
	source configEditSource
	post   []byte
}

type configEditSplice struct {
	token   configEditToken
	text    string
	changed bool
}

// Compile physical splices without changing the ordering of logical syntax
// operations. Stable sorting preserves the order of inserts at one offset.
func (d *configEditDocument) spliceChanges(splices []configEditSplice) ([]configEditChange, error) {
	slices.SortStableFunc(splices, func(a, b configEditSplice) int {
		if n := cmp.Compare(a.token.occurrence, b.token.occurrence); n != 0 {
			return n
		}
		if n := cmp.Compare(a.token.start, b.token.start); n != 0 {
			return n
		}
		return cmp.Compare(a.token.end, b.token.end)
	})
	var changes []configEditChange
	beforeBytes, afterBytes := 0, 0
	for len(splices) != 0 {
		occurrence := splices[0].token.occurrence
		source, ok := d.parsed.inspector.editFiles[occurrence]
		if !ok || !d.singlyOwned(occurrence) {
			return nil, errConfigEditSource
		}
		post := make([]byte, 0, len(source.contents))
		cursor, count := 0, 0
		for count < len(splices) && splices[count].token.occurrence == occurrence {
			edit := splices[count]
			if edit.token.start < cursor || edit.token.end < edit.token.start || edit.token.end > len(source.contents) {
				return nil, errConfigEditOperations
			}
			post = append(post, source.contents[cursor:edit.token.start]...)
			if edit.changed {
				post = append(post, edit.text...)
			} else {
				post = append(post, source.contents[edit.token.start:edit.token.end]...)
			}
			cursor = edit.token.end
			count++
		}
		post = append(post, source.contents[cursor:]...)
		if !bytes.Equal(post, source.contents) {
			beforeBytes += len(source.contents)
			afterBytes += len(post)
			changes = append(changes, configEditChange{source, post})
			if len(changes) > configEditMaxFiles || beforeBytes > configInspectorMaxSourceBytes || afterBytes > configInspectorMaxSourceBytes {
				return nil, errConfigEditOperations
			}
		}
		splices = splices[count:]
	}
	return changes, nil
}

func newConfigEditCandidate(inputs *frozenConfigEditInputs, compiled *compiledConfigEdit, changes []configEditChange, digest [sha256.Size]byte) *configEditCandidate {
	candidate := &configEditCandidate{inputs: inputs, compiled: compiled, baseline: digest}
	if len(changes) == 1 {
		candidate.target, candidate.post = changes[0].source, changes[0].post
	} else {
		candidate.changes = changes
	}
	return candidate
}

func (candidate *configEditCandidate) hasChanges() bool {
	return candidate.post != nil || len(candidate.changes) != 0
}
