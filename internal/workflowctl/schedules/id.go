package schedules

import (
	"crypto/rand"
	"time"
)

const (
	idPrefix      = "schedule-"
	suffixLetters = "abcdefghijklmnopqrstuvwxyz0123456789"
	suffixLength  = 6
	idTimeFormat  = "20060102T150405"
)

// NewID generates a unique schedule identifier.
func NewID() string {
	return idPrefix + time.Now().UTC().Format(idTimeFormat) + "-" + randomSuffix()
}

func randomSuffix() string {
	var b [suffixLength]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "000000"
	}
	letters := suffixLetters
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	return string(b[:])
}
