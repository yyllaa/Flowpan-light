package main

import (
	"encoding/binary"
	"hash/fnv"
	"strconv"
	"strings"
	"unicode"

	"flowpan/app/mediatitle"
	"golang.org/x/text/unicode/norm"
)

func normalizeTitle(value string) string {
	if base, season, ok := mediatitle.SplitChineseSeason(value); ok {
		value = base + "第" + strconv.Itoa(season) + "季"
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || strings.ContainsRune("，。！？、·:：,.!?—–-《》「」『』()", r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKC.String(value))
}

func validID(id string) bool {
	return len(id) >= 10 && len(id) <= 24 &&
		strings.IndexFunc(id, func(r rune) bool { return r < '0' || r > '9' }) < 0
}

// A compact lookup hint only. The official detail must confirm the full title and ID.
const keyBytes = 5
const recordBytes = keyBytes + 8

func titleKey(normalized string) [keyBytes]byte {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(normalized))
	var key [8]byte
	binary.BigEndian.PutUint64(key[:], hash.Sum64())
	return [keyBytes]byte(key[:keyBytes])
}
