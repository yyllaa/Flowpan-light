package p115

import (
	"bytes"
	"encoding/base64"
	"errors"
	"math/big"
	"slices"
)

var rsaKts = []byte{
	0xf0, 0xe5, 0x69, 0xae, 0xbf, 0xdc, 0xbf, 0x8a, 0x1a, 0x45, 0xe8, 0xbe, 0x7d, 0xa6, 0x73, 0xb8,
	0xde, 0x8f, 0xe7, 0xc4, 0x45, 0xda, 0x86, 0xc4, 0x9b, 0x64, 0x8b, 0x14, 0x6a, 0xb4, 0xf1, 0xaa,
	0x38, 0x01, 0x35, 0x9e, 0x26, 0x69, 0x2c, 0x86, 0x00, 0x6b, 0x4f, 0xa5, 0x36, 0x34, 0x62, 0xa6,
	0x2a, 0x96, 0x68, 0x18, 0xf2, 0x4a, 0xfd, 0xbd, 0x6b, 0x97, 0x8f, 0x4d, 0x8f, 0x89, 0x13, 0xb7,
	0x6c, 0x8e, 0x93, 0xed, 0x0e, 0x0d, 0x48, 0x3e, 0xd7, 0x2f, 0x88, 0xd8, 0xfe, 0xfe, 0x7e, 0x86,
	0x50, 0x95, 0x4f, 0xd1, 0xeb, 0x83, 0x26, 0x34, 0xdb, 0x66, 0x7b, 0x9c, 0x7e, 0x9d, 0x7a, 0x81,
	0x32, 0xea, 0xb6, 0x33, 0xde, 0x3a, 0xa9, 0x59, 0x34, 0x66, 0x3b, 0xaa, 0xba, 0x81, 0x60, 0x48,
	0xb9, 0xd5, 0x81, 0x9c, 0xf8, 0x6c, 0x84, 0x77, 0xff, 0x54, 0x78, 0x26, 0x5f, 0xbe, 0xe8, 0x1e,
	0x36, 0x9f, 0x34, 0x80, 0x5c, 0x45, 0x2c, 0x9b, 0x76, 0xd5, 0x1b, 0x8f, 0xcc, 0xc3, 0xb8, 0xf5,
}

var (
	rsaModulus, _ = new(big.Int).SetString("8686980c0f5a24c4b9d43020cd2c22703ff3f450756529058b1cf88f09b8602136477198a6e2683149659bd122c33592fdb5ad47944ad1ea4d36c6b172aad6338c3bb6ac6227502d010993ac967d1aef00f0c8e038de2e4d3bc2ec368af2e9f10a6f1eda4f7262f136420c07c331b871bf139f74f3010e3c4fe57df3afb71683", 16)
	rsaExponent   = big.NewInt(0x10001)
)

func rsaEncrypt115(data []byte) string {
	firstKey := []byte{0x8d, 0xa5, 0xa5, 0x8d}
	secondKey := []byte{0x78, 0x06, 0xad, 0x4c, 0x33, 0x86, 0x5d, 0x18, 0x4c, 0x01, 0x3f, 0x46}
	tmp := reverseBytes(xor115(data, firstKey))
	xorText := append(make([]byte, 16), xor115(tmp, secondKey)...)
	cipherData := make([]byte, 0, ((len(xorText)+116)/117)*128)
	for start := 0; start < len(xorText); start += 117 {
		end := start + 117
		if end > len(xorText) {
			end = len(xorText)
		}
		encrypted := new(big.Int).Exp(new(big.Int).SetBytes(padPKCS1V15(xorText[start:end])), rsaExponent, rsaModulus).Bytes()
		cipherData = append(cipherData, leftPad(encrypted, 128)...)
	}
	return base64.StdEncoding.EncodeToString(cipherData)
}

func rsaDecrypt115(cipherText string) ([]byte, error) {
	cipherData, err := base64.StdEncoding.DecodeString(cipherText)
	if err != nil {
		return nil, err
	}
	data := []byte{}
	for start := 0; start < len(cipherData); start += 128 {
		end := start + 128
		if end > len(cipherData) {
			return nil, errors.New("RSA 密文长度不正确")
		}
		decrypted := new(big.Int).Exp(new(big.Int).SetBytes(cipherData[start:end]), rsaExponent, rsaModulus).Bytes()
		zero := bytes.IndexByte(decrypted, 0)
		if zero < 0 || zero+1 >= len(decrypted) {
			return nil, errors.New("RSA 明文填充不正确")
		}
		data = append(data, decrypted[zero+1:]...)
	}
	if len(data) < 16 {
		return nil, errors.New("RSA 明文长度不正确")
	}
	key := genRSAKey(data[:16], 12)
	tmp := reverseBytes(xor115(data[16:], key))
	return xor115(tmp, []byte{0x8d, 0xa5, 0xa5, 0x8d}), nil
}

func genRSAKey(randKey []byte, length int) []byte {
	xorKey := make([]byte, length)
	ktsLength := length * (length - 1)
	index := 0
	for i := 0; i < length; i++ {
		x := (int(randKey[i]) + int(rsaKts[index])) & 0xff
		xorKey[i] = rsaKts[ktsLength] ^ byte(x)
		ktsLength -= length
		index += length
	}
	return xorKey
}

func padPKCS1V15(message []byte) []byte {
	padded := make([]byte, 0, 128)
	padded = append(padded, 0)
	padded = append(padded, bytes.Repeat([]byte{0x02}, 126-len(message))...)
	padded = append(padded, 0)
	padded = append(padded, message...)
	return padded
}

func xor115(src []byte, key []byte) []byte {
	secret := make([]byte, 0, len(src))
	start := len(src) & 3
	if start > 0 {
		secret = append(secret, xorBytes(src[:start], key[:start])...)
	}
	for index := start; index < len(src); index += len(key) {
		end := index + len(key)
		if end > len(src) {
			end = len(src)
		}
		secret = append(secret, xorBytes(src[index:end], key[:end-index])...)
	}
	return secret
}

func xorBytes(left []byte, right []byte) []byte {
	out := make([]byte, len(left))
	for index := range left {
		out[index] = left[index] ^ right[index]
	}
	return out
}

func reverseBytes(source []byte) []byte {
	out := slices.Clone(source)
	slices.Reverse(out)
	return out
}

func leftPad(source []byte, length int) []byte {
	if len(source) >= length {
		return source
	}
	out := make([]byte, length)
	copy(out[length-len(source):], source)
	return out
}
