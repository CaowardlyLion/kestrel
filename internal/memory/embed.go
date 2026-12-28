package memory

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"hash/fnv"
	"math"
	"strings"
	"sync"
	"unicode"

	"github.com/ericcao/kestrel/internal/llm"
)

const (
	// HashEmbedModel identifies the deterministic FNV-1a fallback embedding model.
	HashEmbedModel = "hash-v2"
	// HashEmbedDims is the dimensionality of HashEmbed vectors.
	HashEmbedDims = 256

	embedCacheCapacity = 2000
)

// tokenize splits text into lowercased alphanumeric tokens.
func tokenize(text string) []string {
	var tokens []string
	var cur strings.Builder
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(unicode.ToLower(r))
		} else if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

// HashEmbed computes a deterministic 256-dimensional FNV-1a token-hashed unit vector.
func HashEmbed(text string) []float32 {
	vec := make([]float32, HashEmbedDims)
	tokens := tokenize(text)
	if len(tokens) == 0 {
		return vec
	}

	for _, tok := range tokens {
		h := fnv.New64a()
		_, _ = h.Write([]byte(tok))
		sum := h.Sum64()
		idx := int(sum % HashEmbedDims)
		if (sum>>63)&1 == 0 {
			vec[idx] += 1.0
		} else {
			vec[idx] -= 1.0
		}
	}

	var normSq float64
	for _, v := range vec {
		normSq += float64(v) * float64(v)
	}
	if normSq == 0 {
		return vec
	}
	invNorm := float32(1.0 / math.Sqrt(normSq))
	for i := range vec {
		vec[i] *= invNorm
	}
	return vec
}

type embedCacheEntry struct {
	key   [32]byte
	vec   []float32
	model string
}

// EmbedService wraps an optional llm.Embedder with a 2,000-entry thread-safe LRU cache
// and automatic fallback to HashEmbed ("hash-v2").
type EmbedService struct {
	embedder llm.Embedder

	mu    sync.Mutex
	ll    *list.List
	items map[[32]byte]*list.Element
}

// NewEmbedService creates an EmbedService using the given optional embedder.
func NewEmbedService(embedder llm.Embedder) *EmbedService {
	return &EmbedService{
		embedder: embedder,
		ll:       list.New(),
		items:    make(map[[32]byte]*list.Element),
	}
}

// ActiveModel returns the model name that will be attempted for embeddings.
func (s *EmbedService) ActiveModel() string {
	if s.embedder != nil && s.embedder.Model() != "" {
		return s.embedder.Model()
	}
	return HashEmbedModel
}

// Embed returns an embedding vector and the model name used to produce it.
// If the configured embedder is nil or fails, it falls back to HashEmbed ("hash-v2").
func (s *EmbedService) Embed(ctx context.Context, text string) ([]float32, string) {
	targetModel := s.ActiveModel()
	key := cacheKey(targetModel, text)

	if vec, model, ok := s.getCached(key); ok {
		return vec, model
	}

	if s.embedder != nil {
		vecs, err := s.embedder.Embed(ctx, []string{text})
		if err == nil && len(vecs) == 1 && len(vecs[0]) > 0 {
			vec := cloneVec(vecs[0])
			s.putCached(key, vec, targetModel)
			return cloneVec(vec), targetModel
		}
	}

	// Fallback to hash-v2
	hashKey := cacheKey(HashEmbedModel, text)
	if vec, model, ok := s.getCached(hashKey); ok {
		return vec, model
	}
	vec := HashEmbed(text)
	s.putCached(hashKey, vec, HashEmbedModel)
	return cloneVec(vec), HashEmbedModel
}

func cacheKey(model, text string) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(model))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(text))
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func (s *EmbedService) getCached(key [32]byte) ([]float32, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if elem, ok := s.items[key]; ok {
		s.ll.MoveToFront(elem)
		entry := elem.Value.(*embedCacheEntry)
		return cloneVec(entry.vec), entry.model, true
	}
	return nil, "", false
}

func (s *EmbedService) putCached(key [32]byte, vec []float32, model string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if elem, ok := s.items[key]; ok {
		s.ll.MoveToFront(elem)
		entry := elem.Value.(*embedCacheEntry)
		entry.vec = cloneVec(vec)
		entry.model = model
		return
	}
	if s.ll.Len() >= embedCacheCapacity {
		oldest := s.ll.Back()
		if oldest != nil {
			s.ll.Remove(oldest)
			delete(s.items, oldest.Value.(*embedCacheEntry).key)
		}
	}
	entry := &embedCacheEntry{
		key:   key,
		vec:   cloneVec(vec),
		model: model,
	}
	elem := s.ll.PushFront(entry)
	s.items[key] = elem
}

func cloneVec(v []float32) []float32 {
	if v == nil {
		return nil
	}
	cp := make([]float32, len(v))
	copy(cp, v)
	return cp
}

// EncodeVector encodes a float32 slice into little-endian bytes.
func EncodeVector(vec []float32) []byte {
	if len(vec) == 0 {
		return nil
	}
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf
}

// DecodeVector decodes little-endian bytes into a float32 slice.
func DecodeVector(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	n := len(b) / 4
	vec := make([]float32, n)
	for i := 0; i < n; i++ {
		vec[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return vec
}
