//go:build ignore

// Run from this directory: go run build_index.go title.go catalog.json.gz
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strconv"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: go run build_index.go title.go catalog.json.gz")
	}
	file, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()
	archive, err := gzip.NewReader(file)
	if err != nil {
		log.Fatal(err)
	}
	defer archive.Close()
	decoder := json.NewDecoder(archive)
	if start, err := decoder.Token(); err != nil || start != json.Delim('[') {
		log.Fatal("expected a catalog array")
	}
	var rows [][recordBytes]byte
	skipped := 0
	for decoder.More() {
		var entry struct{ Title, ID string }
		if err := decoder.Decode(&entry); err != nil {
			log.Fatal(err)
		}
		title := normalizeTitle(entry.Title)
		id, err := strconv.ParseUint(entry.ID, 10, 64)
		if title == "" || err != nil || !validID(entry.ID) || entry.ID[0] == '0' {
			skipped++
			continue
		}
		key := titleKey(title)
		var row [recordBytes]byte
		copy(row[:], key[:])
		binary.BigEndian.PutUint64(row[keyBytes:], id)
		rows = append(rows, row)
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim(']') || len(rows) == 0 {
		log.Fatal("empty or incomplete catalog")
	}
	if _, err := decoder.Token(); err != io.EOF {
		log.Fatalf("unexpected catalog trailer: %v", err)
	}
	slices.SortFunc(rows, func(a, b [recordBytes]byte) int { return bytes.Compare(a[:], b[:]) })
	rows = slices.Compact(rows)
	var data bytes.Buffer
	data.Grow(len(rows) * recordBytes)
	for _, row := range rows {
		data.Write(row[:])
	}
	if err := os.WriteFile("titles.idx.tmp", data.Bytes(), 0644); err != nil {
		log.Fatal(err)
	}
	if err := os.Rename("titles.idx.tmp", "titles.idx"); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("indexed %d title/ID pairs (%d bytes), skipped %d invalid rows\n", len(rows), data.Len(), skipped)
}
