package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"slices"
	"sort"
	"strconv"
	"unicode/utf8"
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

// Prefix keys are only hints for interactive searches. They cannot name a
// result until the public detail confirms its ID and actual title.
func prefixIDs(query string, limit int) []string {
	length := utf8.RuneCountInString(query)
	if length < 2 {
		return nil
	}
	key := titleKey(query)
	mask := ^uint32(0) << (4 + 5*max(0, 4-length))
	prefix := binary.BigEndian.Uint32(key[:4]) & mask
	count := len(titleIndex) / recordBytes
	first := sort.Search(count, func(i int) bool {
		return binary.BigEndian.Uint32(titleIndex[i*recordBytes:]) >= prefix
	})
	var rows [][]byte
	for i := first; i < count; i++ {
		row := titleIndex[i*recordBytes : (i+1)*recordBytes]
		if binary.BigEndian.Uint32(row)&mask != prefix {
			break
		}
		if int(row[3]&15) >= min(length, 15) {
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a, b []byte) int {
		if diff := int(a[3]&15) - int(b[3]&15); diff != 0 {
			return diff
		}
		return bytes.Compare(b[keyBytes:], a[keyBytes:])
	})
	var ids []string
	for _, row := range rows[:min(limit, len(rows))] {
		ids = append(ids, strconv.FormatUint(binary.BigEndian.Uint64(row[keyBytes:]), 10))
	}
	return ids
}
