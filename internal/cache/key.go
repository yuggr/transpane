package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strconv"

	"github.com/yuggr/transpane/internal/config"
)

// Key returns the v2 SHA-256 cache key over the 8 canonical length-prefixed
// translation contract fields.
func Key(baseURL, model, targetLang, form, protectedSegment string) string {
	hasher := sha256.New()
	var lenBuf [32]byte
	nul := [1]byte{0}
	fields := [8]string{
		strconv.Itoa(config.CacheSchemaVersion),
		strconv.Itoa(config.TranslationPolicyVersion),
		baseURL,
		model,
		config.SourceLang,
		targetLang,
		config.EffectiveForm(targetLang, form),
		protectedSegment,
	}
	for _, field := range fields {
		prefix := strconv.AppendInt(lenBuf[:0], int64(len(field)), 10)
		prefix = append(prefix, ':')
		_, _ = hasher.Write(prefix)
		_, _ = io.WriteString(hasher, field)
		_, _ = hasher.Write(nul[:])
	}
	var sum [sha256.Size]byte
	return hex.EncodeToString(hasher.Sum(sum[:0]))
}
