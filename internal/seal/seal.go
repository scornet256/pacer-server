// Package seal does what seal.js does in the browser. The server has no key of anyone, so this is only for the demo, of
// which everybody has the key.
package seal

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
)

const (
	prefix   = "pacer/v1"
	version  = 1
	nonce    = 12
	tag      = 16
	step     = 1024 // sizes are rounded up to this
	alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

// Key is what follows from a recovery code.
type Key struct {
	aead cipher.AEAD

	Proof string // shows that someone has the code
}

// New reads a recovery code. It does not look at the check in it, as nobody typed it here.
func New(code string) (*Key, error) {
	digits := strings.ReplaceAll(code, "-", "")
	if len(digits) != 28 {
		return nil, errors.New("not a recovery code")
	}
	secret := make([]byte, 18)
	for i, letter := range digits {
		value := strings.IndexRune(alphabet, letter)
		if value < 0 {
			return nil, errors.New("not a recovery code")
		}
		for b := range 5 {
			if value>>(4-b)&1 == 1 {
				at := i*5 + b
				secret[at/8] |= 1 << (7 - at%8)
			}
		}
	}
	key, err := derive(secret[:16], "seal")
	if err != nil {
		return nil, err
	}
	login, err := derive(secret[:16], "login")
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	return &Key{aead, base64.StdEncoding.EncodeToString(login)}, err
}

func derive(secret []byte, purpose string) ([]byte, error) {
	return hkdf.Key(sha256.New, secret, nil, prefix+" "+purpose, 32)
}

func bound(kind, run string) []byte { return []byte(prefix + " " + kind + " " + run) }

// Seal compresses and seals one part of a run.
func (k *Key) Seal(kind, run string, content []byte) ([]byte, error) {
	packed := bytes.NewBuffer(make([]byte, 4)) // room for the size
	zip := gzip.NewWriter(packed)
	if _, err := zip.Write(content); err != nil {
		return nil, err
	}
	if err := zip.Close(); err != nil {
		return nil, err
	}
	plain := packed.Bytes()
	binary.BigEndian.PutUint32(plain, uint32(len(plain)-4)) //nolint:gosec // a run is not that large
	plain = append(plain, make([]byte, (step-len(plain)%step)%step)...)
	box := make([]byte, 1+nonce, 1+nonce+len(plain)+tag)
	box[0] = version
	_, _ = rand.Read(box[1:]) // never fails
	return k.aead.Seal(box, box[1:1+nonce], plain, bound(kind, run)), nil
}

// Valid tells whether this looks like something that was sealed.
func Valid(box []byte) bool {
	inside := len(box) - 1 - nonce - tag
	return inside > 0 && inside%step == 0 && box[0] == version
}
