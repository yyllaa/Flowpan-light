package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"sort"
	"strconv"
)

//go:embed titles.idx
var titleIndex []byte

// Search the sorted records in place. Multiple IDs for one key are ambiguous,
// including the rare case of different normalized names sharing the same key.
func indexedTitles(name string) []catalogEntry {
	key := titleKey(normalizeTitle(name))
	count := len(titleIndex) / recordBytes
	first := sort.Search(count, func(i int) bool {
		start := i * recordBytes
		return bytes.Compare(titleIndex[start:start+keyBytes], key[:]) >= 0
	})
	var entries []catalogEntry
	for i := first; i < count; i++ {
		row := titleIndex[i*recordBytes : (i+1)*recordBytes]
		if !bytes.Equal(row[:keyBytes], key[:]) {
			break
		}
		id := binary.BigEndian.Uint64(row[keyBytes:])
		entries = append(entries, catalogEntry{Title: name, ID: strconv.FormatUint(id, 10)})
	}
	return entries
}
