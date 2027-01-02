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
const keyBytes = 6
const recordBytes = keyBytes + 8

// Group titles by their first two, three and four runes (18, 5 and 5 bits).
// Four bits favor short suggestions. The final 16 bits check the entire title.
func titleKey(normalized string) [keyBytes]byte {
	var key [keyBytes]byte
	runes := []rune(normalized)
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(string(runes[:min(2, len(runes))])))
	prefix := hash.Sum32() & 0xffffc000
	if len(runes) >= 3 {
		prefix |= (uint32(runes[2]) & 31) << 9
	}
	if len(runes) >= 4 {
		prefix |= (uint32(runes[3]) & 31) << 4
	}
	binary.BigEndian.PutUint32(key[:4], prefix|uint32(min(len(runes), 15)))
	hash.Reset()
	_, _ = hash.Write([]byte(normalized))
	binary.BigEndian.PutUint16(key[4:], uint16(hash.Sum32()))
	return key
}
