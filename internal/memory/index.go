package memory

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/ericcao/kestrel/internal/db"
)

const (
	bm25K1 = 1.2
	bm25B  = 0.75

	workingLayerBoost = 0.05
	minRecallScore    = 0.08
)

type posting struct {
	docIdx int
	tf     int
}

// SearchHit represents a scored memory match from RecallIndex.Search.
type SearchHit struct {
	MemoryID string
	Score    float64
	Lexical  float64
	Semantic float64
}

// RecallIndex is a thread-safe in-memory Structure-of-Arrays (SoA) hybrid index
// supporting BM25 lexical search and cosine vector similarity.
type RecallIndex struct {
	mu sync.RWMutex

	ids      []string
	drawers  []string
	layers   []string
	statuses []string
	vectors  [][]float32
	models   []string
	docLens  []int
	content  []string

	idToIdx     map[string]int
	terms       map[string][]posting
	totalDocLen int
}

// NewRecallIndex creates an empty RecallIndex.
func NewRecallIndex() *RecallIndex {
	return &RecallIndex{
		idToIdx: make(map[string]int),
		terms:   make(map[string][]posting),
	}
}

// LoadFromStore clears the index and loads all active and replaced memories from store.
func (idx *RecallIndex) LoadFromStore(ctx context.Context, store *db.Store) error {
	activeMems, err := store.ListMemories(ctx, "", "", "active")
	if err != nil {
		return err
	}
	replacedMems, err := store.ListMemories(ctx, "", "", "replaced")
	if err != nil {
		return err
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()

	idx.ids = nil
	idx.drawers = nil
	idx.layers = nil
	idx.statuses = nil
	idx.vectors = nil
	idx.models = nil
	idx.docLens = nil
	idx.content = nil
	idx.idToIdx = make(map[string]int, len(activeMems)+len(replacedMems))
	idx.terms = make(map[string][]posting)
	idx.totalDocLen = 0

	for i := range activeMems {
		m := &activeMems[i]
		vec := DecodeVector(m.Embedding)
		idx.upsertLocked(m, vec)
	}
	for i := range replacedMems {
		m := &replacedMems[i]
		vec := DecodeVector(m.Embedding)
		idx.upsertLocked(m, vec)
	}
	return nil
}

// Upsert inserts or updates an active or replaced memory in the index.
// If mem.Status is neither "active" nor "replaced" (nor empty), it removes the memory from the index.
func (idx *RecallIndex) Upsert(mem *db.Memory, vec []float32) {
	if mem == nil {
		return
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()

	if mem.Status != "" && mem.Status != "active" && mem.Status != "replaced" {
		idx.removeLocked(mem.ID)
		return
	}
	if vec == nil && len(mem.Embedding) > 0 {
		vec = DecodeVector(mem.Embedding)
	}
	idx.upsertLocked(mem, vec)
}

// Remove deletes a memory from the index by ID.
func (idx *RecallIndex) Remove(id string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.removeLocked(id)
}

func (idx *RecallIndex) upsertLocked(mem *db.Memory, vec []float32) {
	if _, exists := idx.idToIdx[mem.ID]; exists {
		idx.removeLocked(mem.ID)
	}

	tokens := tokenize(mem.Content)
	docIdx := len(idx.ids)

	status := mem.Status
	if status == "" {
		status = "active"
	}

	idx.ids = append(idx.ids, mem.ID)
	idx.drawers = append(idx.drawers, drawerKey(mem.DrawerKind, mem.DrawerKey))
	idx.layers = append(idx.layers, mem.Layer)
	idx.statuses = append(idx.statuses, status)
	idx.vectors = append(idx.vectors, cloneVec(vec))
	idx.models = append(idx.models, mem.EmbeddingModel)
	idx.docLens = append(idx.docLens, len(tokens))
	idx.content = append(idx.content, mem.Content)
	idx.idToIdx[mem.ID] = docIdx
	idx.totalDocLen += len(tokens)

	tfMap := make(map[string]int, len(tokens))
	for _, t := range tokens {
		tfMap[t]++
	}
	for term, tf := range tfMap {
		idx.terms[term] = append(idx.terms[term], posting{docIdx: docIdx, tf: tf})
	}
}

func (idx *RecallIndex) removeLocked(id string) {
	pos, exists := idx.idToIdx[id]
	if !exists {
		return
	}

	last := len(idx.ids) - 1
	oldTokens := tokenize(idx.content[pos])
	oldTerms := make(map[string]struct{}, len(oldTokens))
	for _, t := range oldTokens {
		oldTerms[t] = struct{}{}
	}
	for term := range oldTerms {
		idx.removePostingLocked(term, pos)
	}

	idx.totalDocLen -= idx.docLens[pos]

	if pos != last {
		swappedID := idx.ids[last]
		idx.ids[pos] = swappedID
		idx.drawers[pos] = idx.drawers[last]
		idx.layers[pos] = idx.layers[last]
		idx.statuses[pos] = idx.statuses[last]
		idx.vectors[pos] = idx.vectors[last]
		idx.models[pos] = idx.models[last]
		idx.docLens[pos] = idx.docLens[last]
		idx.content[pos] = idx.content[last]
		idx.idToIdx[swappedID] = pos

		swappedTokens := tokenize(idx.content[pos])
		swappedTerms := make(map[string]struct{}, len(swappedTokens))
		for _, t := range swappedTokens {
			swappedTerms[t] = struct{}{}
		}
		for term := range swappedTerms {
			idx.repointPostingLocked(term, last, pos)
		}
	}

	idx.ids = idx.ids[:last]
	idx.drawers = idx.drawers[:last]
	idx.layers = idx.layers[:last]
	idx.statuses = idx.statuses[:last]
	idx.vectors = idx.vectors[:last]
	idx.models = idx.models[:last]
	idx.docLens = idx.docLens[:last]
	idx.content = idx.content[:last]
	delete(idx.idToIdx, id)
}

func (idx *RecallIndex) removePostingLocked(term string, docIdx int) {
	ps := idx.terms[term]
	for i := 0; i < len(ps); i++ {
		if ps[i].docIdx == docIdx {
			ps[i] = ps[len(ps)-1]
			ps = ps[:len(ps)-1]
			break
		}
	}
	if len(ps) == 0 {
		delete(idx.terms, term)
	} else {
		idx.terms[term] = ps
	}
}

func (idx *RecallIndex) repointPostingLocked(term string, oldIdx, newIdx int) {
	ps := idx.terms[term]
	for i := range ps {
		if ps[i].docIdx == oldIdx {
			ps[i].docIdx = newIdx
			return
		}
	}
}

// Search scores active memories in allowedDrawers using hybrid BM25 + cosine similarity.
func (idx *RecallIndex) Search(query string, queryVec []float32, queryModel string, allowedDrawers map[string]bool, limit int) []SearchHit {
	return idx.SearchWithReplaced(query, queryVec, queryModel, allowedDrawers, limit, false)
}

// SearchWithReplaced scores memories in allowedDrawers using hybrid BM25 + cosine similarity,
// optionally including replaced memories when includeReplaced is true.
func (idx *RecallIndex) SearchWithReplaced(query string, queryVec []float32, queryModel string, allowedDrawers map[string]bool, limit int, includeReplaced bool) []SearchHit {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	n := len(idx.ids)
	if n == 0 {
		return nil
	}

	avgDocLen := float64(idx.totalDocLen) / float64(n)
	if avgDocLen <= 0 {
		avgDocLen = 1.0
	}

	qTokens := tokenize(query)
	qTerms := make(map[string]struct{}, len(qTokens))
	for _, t := range qTokens {
		qTerms[t] = struct{}{}
	}

	// Compute raw BM25 per document.
	rawBM25 := make([]float64, n)
	maxBM25 := 0.0
	for term := range qTerms {
		postings := idx.terms[term]
		if len(postings) == 0 {
			continue
		}
		df := float64(len(postings))
		idf := math.Log(1.0 + (float64(n)-df+0.5)/(df+0.5))
		for _, p := range postings {
			if !isDrawerAllowed(idx.drawers[p.docIdx], allowedDrawers) {
				continue
			}
			if !includeReplaced && idx.statuses[p.docIdx] != "active" {
				continue
			}
			dl := float64(idx.docLens[p.docIdx])
			tf := float64(p.tf)
			tfNorm := (tf * (bm25K1 + 1.0)) / (tf + bm25K1*(1.0-bm25B+bm25B*(dl/avgDocLen)))
			rawBM25[p.docIdx] += idf * tfNorm
			if rawBM25[p.docIdx] > maxBM25 {
				maxBM25 = rawBM25[p.docIdx]
			}
		}
	}

	var hits []SearchHit
	isHashFallback := queryModel == HashEmbedModel || queryModel == ""

	for i := 0; i < n; i++ {
		if !isDrawerAllowed(idx.drawers[i], allowedDrawers) {
			continue
		}
		if !includeReplaced && idx.statuses[i] != "active" {
			continue
		}

		bm25 := 0.0
		if maxBM25 > 0 {
			bm25 = rawBM25[i] / maxBM25
		}

		cos := 0.0
		if queryModel != "" && idx.models[i] == queryModel && len(idx.vectors[i]) > 0 && len(idx.vectors[i]) == len(queryVec) {
			cos = cosineSimilarity(queryVec, idx.vectors[i])
		}

		var score, semantic float64
		if !isHashFallback {
			semantic = clamp((cos-0.30)/0.55, 0, 1)
			score = 0.75*semantic + 0.25*bm25*bm25
		} else {
			if cos > 0 {
				semantic = cos
			}
			score = 0.40*semantic + 0.60*bm25
		}

		if idx.layers[i] == "working" {
			score += workingLayerBoost
		}

		if score < minRecallScore {
			continue
		}

		hits = append(hits, SearchHit{
			MemoryID: idx.ids[i],
			Score:    score,
			Lexical:  bm25,
			Semantic: semantic,
		})
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].MemoryID < hits[j].MemoryID
	})

	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func drawerKey(kind, key string) string {
	return kind + ":" + key
}

func isDrawerAllowed(drawer string, allowed map[string]bool) bool {
	if allowed == nil {
		return true
	}
	if allowed[drawer] {
		return true
	}
	if colon := strings.IndexByte(drawer, ':'); colon >= 0 {
		wildcard := drawer[:colon+1] + "*"
		if allowed[wildcard] {
			return true
		}
	}
	return false
}

func cosineSimilarity(a, b []float32) float64 {
	var dot, normA, normB float64
	for i := range a {
		fa := float64(a[i])
		fb := float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
